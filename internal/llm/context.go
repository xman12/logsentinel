package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"logsentinel/internal/model"
)

const (
	minContextWindow     = 2048
	defaultLocalContext  = 16384
	defaultCloudContext  = 128000
	minOutputTokensClamp = 256
)

// InferContextWindow estimates a safe context window (in tokens) when the user left
// profile.ContextWindow == 0 (auto). For local inference engines (Ollama/vLLM/LM Studio)
// a conservative default is returned because servers often run smaller num_ctx / max_model_len
// than the model's theoretical maximum; ContextGuard still reacts if the server reports less.
func InferContextWindow(modelName string, providerType model.LLMProviderType, isLocal bool) int {
	if isLocal {
		return defaultLocalContext
	}
	m := strings.ToLower(strings.TrimSpace(modelName))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}

	switch {
	case strings.Contains(m, "gemini-2.5"), strings.Contains(m, "gemini-2.0"), strings.Contains(m, "gemini-1.5"):
		return 1000000
	case strings.Contains(m, "gpt-4.1"):
		return 1000000
	case strings.Contains(m, "gpt-5"), strings.Contains(m, "codex"),
		strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
		return 200000
	case strings.Contains(m, "claude") || providerType == model.LLMProviderAnthropic:
		return 200000
	case strings.Contains(m, "grok-4"), strings.Contains(m, "grok-3"), strings.Contains(m, "grok-2"):
		return 131072
	case strings.Contains(m, "gpt-4o"), strings.Contains(m, "gpt-4-turbo"),
		strings.HasPrefix(m, "o1"):
		return 128000
	case strings.Contains(m, "deepseek"):
		return 64000
	case strings.Contains(m, "qwen3"), strings.Contains(m, "qwen2.5"), strings.Contains(m, "qwen-2.5"):
		return 128000
	case strings.Contains(m, "llama-3.3"), strings.Contains(m, "llama-3.2"), strings.Contains(m, "llama-3.1"),
		strings.Contains(m, "llama3.3"), strings.Contains(m, "llama3.2"), strings.Contains(m, "llama3.1"):
		return 128000
	case strings.Contains(m, "mistral-large"), strings.Contains(m, "codestral"):
		return 128000
	case strings.HasPrefix(m, "gpt-4"):
		return 8192
	case strings.Contains(m, "gpt-3.5"):
		return 16385
	default:
		return defaultCloudContext
	}
}

// EffectiveContextWindow returns the context window budget in tokens to enforce for a profile.
func EffectiveContextWindow(p model.LLMProfile) int {
	if p.ContextWindow >= minContextWindow {
		return p.ContextWindow
	}
	return InferContextWindow(p.Model, p.ProviderType, p.IsLocal)
}

// ToolOutputCharLimit returns a safe per-tool-call output character cap scaled to contextWindow.
func ToolOutputCharLimit(contextWindow int) int {
	switch {
	case contextWindow <= 8192:
		return 2500
	case contextWindow <= 16384:
		return 4500
	case contextWindow <= 32768:
		return 6500
	case contextWindow <= 65536:
		return 10000
	default:
		return 15000
	}
}

// IncidentPromptBudgets returns scaled character caps for incident analysis prompts.
func IncidentPromptBudgets(contextWindow int) (rawLogChars, contextLineChars, totalContextChars, snippetChars, grepChars int) {
	switch {
	case contextWindow <= 8192:
		return 2000, 260, 2400, 1800, 1200
	case contextWindow <= 16384:
		return 3500, 350, 4500, 2800, 2000
	case contextWindow <= 32768:
		return 4500, 400, 7000, 3800, 2800
	default:
		return 6000, 500, 12000, 5500, 4000
	}
}

// EstimateTextTokens conservatively estimates token count using UTF-8 byte length (~3 bytes/token),
// which avoids undercounting Cyrillic text and punctuation-heavy code/JSON.
func EstimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	return (len(s) + 2) / 3
}

// EstimateMessageTokens estimates tokens contributed by one chat message including framing overhead.
func EstimateMessageTokens(m Message) int {
	tokens := 6 + EstimateTextTokens(m.Content) + EstimateTextTokens(m.ToolName) + EstimateTextTokens(m.ToolCallID)
	for _, tc := range m.ToolCalls {
		tokens += 8 + EstimateTextTokens(tc.ID) + EstimateTextTokens(tc.Name) + EstimateTextTokens(string(tc.Arguments))
	}
	return tokens
}

// EstimateToolsTokens estimates tokens consumed by JSON tool definitions sent in the request.
func EstimateToolsTokens(tools []ToolDefinition) int {
	if len(tools) == 0 {
		return 0
	}
	total := 16
	for _, t := range tools {
		paramsBytes, _ := json.Marshal(t.Parameters)
		total += 16 + EstimateTextTokens(t.Name) + EstimateTextTokens(t.Description) + EstimateTextTokens(string(paramsBytes))
	}
	return total
}

// EstimateRequestTokens estimates total prompt/input tokens for a ChatRequest.
func EstimateRequestTokens(req ChatRequest) int {
	total := 12 + EstimateToolsTokens(req.Tools)
	for _, m := range req.Messages {
		total += EstimateMessageTokens(m)
	}
	return total
}

// FitStats describes what FitRequest did to keep a request within the model's context window.
type FitStats struct {
	ContextWindow        int
	InputBudget          int
	InitialInputTokens   int
	EstimatedInputTokens int
	Compacted            bool
	ShrunkTools          int
	DroppedTurns         int
	TrimmedPrompt        bool
	ClampedMaxTokens     bool
}

type turnUnit struct {
	msgs       []Message
	isToolTurn bool
}

func (u turnUnit) firstRole() Role {
	if len(u.msgs) == 0 {
		return ""
	}
	return u.msgs[0].Role
}

func (u turnUnit) summaryLabel() string {
	if u.isToolTurn && len(u.msgs) > 0 && len(u.msgs[0].ToolCalls) > 0 {
		names := make([]string, 0, len(u.msgs[0].ToolCalls))
		for _, tc := range u.msgs[0].ToolCalls {
			names = append(names, tc.Name)
		}
		return strings.Join(names, "+")
	}
	if len(u.msgs) == 0 {
		return ""
	}
	return string(u.msgs[0].Role)
}

func cloneMessages(in []Message) []Message {
	out := make([]Message, len(in))
	for i, m := range in {
		cp := m
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]ToolCall(nil), m.ToolCalls...)
		}
		out[i] = cp
	}
	return out
}

// CalibrateTokenScale updates a multiplicative calibration factor comparing our heuristic
// EstimateRequestTokens count against the server's actual Usage.PromptTokens.
// Keeping the factor in [1.0, 2.5] ensures we quickly adapt upward if a model's tokenizer
// produces more tokens than our byte heuristic (e.g. JSON, Cyrillic, or chat template tools).
func CalibrateTokenScale(prevScale float64, estimatedRawTokens, actualPromptTokens int) float64 {
	if prevScale < 1.0 {
		prevScale = 1.0
	}
	if estimatedRawTokens < 100 || actualPromptTokens <= 0 {
		return prevScale
	}
	measured := float64(actualPromptTokens) / float64(estimatedRawTokens)
	if measured < 1.0 {
		measured = 1.0
	}
	if measured > 2.5 {
		measured = 2.5
	}
	if measured > prevScale {
		return measured
	}
	blended := prevScale*0.7 + measured*0.3
	if blended < 1.0 {
		return 1.0
	}
	return blended
}

func scaleTokens(raw int, tokenScale float64) int {
	if tokenScale <= 1.0 {
		return raw
	}
	return int(float64(raw)*tokenScale + 0.999)
}

// FitRequest compacts messages and clamps MaxTokens so the request safely fits within contextWindow.
// It preserves tool_call / tool_result pairing and role ordering for OpenAI, Responses API, and Anthropic.
func FitRequest(req ChatRequest, contextWindow int) (ChatRequest, FitStats) {
	return FitRequestWithScale(req, contextWindow, 1.0)
}

// FitRequestWithScale behaves like FitRequest while scaling token estimates by tokenScale
// (calibrated from prior server-reported Usage.PromptTokens). When compaction triggers, it
// compacts down to ~70% of inputBudget (hysteresis) so local servers like llama.cpp/vLLM
// don't suffer KV-cache invalidation on every subsequent turn.
func FitRequestWithScale(req ChatRequest, contextWindow int, tokenScale float64) (ChatRequest, FitStats) {
	if contextWindow < minContextWindow {
		contextWindow = minContextWindow
	}
	if tokenScale < 1.0 {
		tokenScale = 1.0
	}
	out := req
	out.Messages = cloneMessages(req.Messages)

	safetyMargin := contextWindow / 16
	if safetyMargin < 256 {
		safetyMargin = 256
	}
	if safetyMargin > 4096 {
		safetyMargin = 4096
	}

	desiredOutput := out.MaxTokens
	if desiredOutput <= 0 {
		desiredOutput = min(2048, contextWindow/4)
	}
	maxOutputShare := contextWindow * 45 / 100
	if desiredOutput > maxOutputShare {
		desiredOutput = max(minOutputTokensClamp, maxOutputShare)
	}

	inputBudget := contextWindow - desiredOutput - safetyMargin
	if inputBudget < 512 {
		inputBudget = max(256, contextWindow-minOutputTokensClamp-safetyMargin/2)
	}

	stats := FitStats{
		ContextWindow:      contextWindow,
		InputBudget:        inputBudget,
		InitialInputTokens: scaleTokens(EstimateRequestTokens(out), tokenScale),
	}

	if stats.InitialInputTokens > inputBudget && len(out.Messages) > 0 {
		// Compact with hysteresis: leave ~30% headroom so subsequent turns reuse KV cache
		// instead of re-triggering compaction (and cache invalidation) on every single step.
		targetBudget := inputBudget * 70 / 100
		if targetBudget < 512 {
			targetBudget = inputBudget
		}
		compactMessages(&out, targetBudget, inputBudget, contextWindow, tokenScale, &stats)
	}

	estInput := scaleTokens(EstimateRequestTokens(out), tokenScale)
	stats.EstimatedInputTokens = estInput

	// Clamp MaxTokens so estimatedInput + MaxTokens stays inside contextWindow.
	if out.MaxTokens > 0 {
		avail := contextWindow - estInput - safetyMargin/2
		if avail < minOutputTokensClamp {
			avail = minOutputTokensClamp
		}
		if out.MaxTokens > avail {
			out.MaxTokens = avail
			stats.ClampedMaxTokens = true
		}
	}

	return out, stats
}

func compactMessages(req *ChatRequest, targetBudget, hardBudget, contextWindow int, tokenScale float64, stats *FitStats) {
	// Separate leading system messages from conversation body.
	sysEnd := 0
	for sysEnd < len(req.Messages) && req.Messages[sysEnd].Role == RoleSystem {
		sysEnd++
	}
	sysMsgs := req.Messages[:sysEnd]
	body := req.Messages[sysEnd:]

	units := groupTurnUnits(body)
	if len(units) == 0 {
		return
	}

	// Detect task-anchor loop (e.g. analyzer / fixagent: first user prompt followed by tool turns)
	// vs multi-turn conversation (e.g. investigator chat history).
	pinFirst := len(units) >= 2 && units[0].firstRole() == RoleUser && units[1].isToolTurn

	keepRecent := 2
	if contextWindow <= 16384 {
		keepRecent = 1
	}

	rebuild := func() []Message {
		total := len(sysMsgs)
		for _, u := range units {
			total += len(u.msgs)
		}
		merged := make([]Message, 0, total)
		merged = append(merged, sysMsgs...)
		for _, u := range units {
			merged = append(merged, u.msgs...)
		}
		return merged
	}

	currentTokens := func() int {
		req.Messages = rebuild()
		return scaleTokens(EstimateRequestTokens(*req), tokenScale)
	}

	// Stage 1a: Shrink bulky tool outputs in older turns to compact head+tail snippets.
	shrinkCutoff := len(units) - keepRecent
	if shrinkCutoff < 0 {
		shrinkCutoff = 0
	}
	for i := 0; i < shrinkCutoff; i++ {
		if shrinkUnitToolOutputs(&units[i], 360) {
			stats.ShrunkTools++
			stats.Compacted = true
		}
	}
	if currentTokens() <= targetBudget {
		return
	}

	// Stage 1b: Collapse older tool outputs to single-line stubs.
	for i := 0; i < shrinkCutoff; i++ {
		if stubUnitToolOutputs(&units[i]) {
			stats.ShrunkTools++
			stats.Compacted = true
		}
	}
	if currentTokens() <= targetBudget {
		return
	}

	// Stage 2: Drop oldest droppable turn units while preserving protocol invariants.
	var droppedLabels []string
	if pinFirst {
		// Keep units[0] (task anchor) and at least the newest 1 unit (plus any trailing user prompt).
		keepTail := 1
		if len(units) >= 3 && units[len(units)-1].firstRole() == RoleUser && units[len(units)-2].isToolTurn {
			keepTail = 2
		}
		for currentTokens() > targetBudget && len(units) > 1+keepTail {
			dropped := units[1]
			if lbl := dropped.summaryLabel(); lbl != "" {
				droppedLabels = append(droppedLabels, lbl)
			}
			units = append(units[:1], units[2:]...)
			stats.DroppedTurns++
			stats.Compacted = true
		}
	} else {
		// Conversational history: drop from the front while keeping the last user message and its tool turns.
		lastUserIdx := -1
		for i := len(units) - 1; i >= 0; i-- {
			if units[i].firstRole() == RoleUser {
				lastUserIdx = i
				break
			}
		}
		for currentTokens() > targetBudget && len(units) > 1 && lastUserIdx > 0 {
			dropped := units[0]
			if lbl := dropped.summaryLabel(); lbl != "" {
				droppedLabels = append(droppedLabels, lbl)
			}
			units = units[1:]
			lastUserIdx--
			stats.DroppedTurns++
			stats.Compacted = true
			// Keep conversation starting on a user message when possible.
			for len(units) > 1 && lastUserIdx > 0 && units[0].firstRole() != RoleUser {
				if lbl := units[0].summaryLabel(); lbl != "" {
					droppedLabels = append(droppedLabels, lbl)
				}
				units = units[1:]
				lastUserIdx--
				stats.DroppedTurns++
			}
		}
	}

	if len(droppedLabels) > 0 {
		attachDropSummary(units, droppedLabels)
	}
	if currentTokens() <= hardBudget {
		return
	}

	// Stage 3: Shrink tool outputs in the remaining (recent) units proportionally to fit hardBudget.
	for _, capChars := range []int{2500, 1200, 500, 220} {
		changed := false
		for i := range units {
			if shrinkUnitToolOutputs(&units[i], capChars) {
				changed = true
				stats.ShrunkTools++
				stats.Compacted = true
			}
		}
		if changed && currentTokens() <= hardBudget {
			return
		}
	}

	// Stage 4: Trim bulky user message(s) (keeping head + tail) if still above hardBudget.
	if excess := currentTokens() - hardBudget; excess > 0 {
		trimLargestUserMessage(units, int(float64(excess)/tokenScale)+1)
		stats.TrimmedPrompt = true
		stats.Compacted = true
		req.Messages = rebuild()
	}

	// Final safety: if system prompt itself is still pushing us over budget, trim system message.
	if excess := currentTokens() - hardBudget; excess > 0 && len(sysMsgs) > 0 {
		excessChars := int(float64(excess)/tokenScale)*3 + 120
		for i := len(sysMsgs) - 1; i >= 0 && excessChars > 0; i-- {
			curLen := len(sysMsgs[i].Content)
			if curLen <= 400 {
				continue
			}
			target := max(400, curLen-excessChars)
			sysMsgs[i].Content = trimMiddleUTF8(sysMsgs[i].Content, target)
			excessChars -= curLen - len(sysMsgs[i].Content)
			stats.TrimmedPrompt = true
			stats.Compacted = true
		}
		req.Messages = rebuild()
	}
}

func groupTurnUnits(body []Message) []turnUnit {
	units := make([]turnUnit, 0, len(body))
	for i := 0; i < len(body); {
		m := body[i]
		if m.Role == RoleAssistant && len(m.ToolCalls) > 0 {
			u := turnUnit{msgs: []Message{m}, isToolTurn: true}
			j := i + 1
			for j < len(body) && body[j].Role == RoleTool {
				u.msgs = append(u.msgs, body[j])
				j++
			}
			units = append(units, u)
			i = j
			continue
		}
		units = append(units, turnUnit{msgs: []Message{m}})
		i++
	}
	return units
}

func shrinkUnitToolOutputs(u *turnUnit, maxChars int) bool {
	changed := false
	for i := range u.msgs {
		if u.msgs[i].Role != RoleTool {
			continue
		}
		if len(u.msgs[i].Content) <= maxChars {
			continue
		}
		u.msgs[i].Content = trimMiddleUTF8(u.msgs[i].Content, maxChars)
		changed = true
	}
	return changed
}

func stubUnitToolOutputs(u *turnUnit) bool {
	changed := false
	for i := range u.msgs {
		if u.msgs[i].Role != RoleTool {
			continue
		}
		if len(u.msgs[i].Content) <= 140 {
			continue
		}
		name := u.msgs[i].ToolName
		if name == "" {
			name = "tool"
		}
		u.msgs[i].Content = fmt.Sprintf("[вывод %s сжат для экономии контекста: исходно %d байт]", name, len(u.msgs[i].Content))
		changed = true
	}
	return changed
}

func attachDropSummary(units []turnUnit, dropped []string) {
	if len(units) == 0 || len(dropped) == 0 {
		return
	}
	if len(dropped) > 12 {
		dropped = append(dropped[:12], fmt.Sprintf("... (+%d)", len(dropped)-12))
	}
	note := fmt.Sprintf("\n\n[Контекст сжат: ранние шаги (%d) удалены из истории, ранее вызывались: %s]",
		len(dropped), strings.Join(dropped, ", "))
	for i := range units {
		if units[i].firstRole() == RoleUser && len(units[i].msgs) > 0 {
			if !strings.Contains(units[i].msgs[0].Content, "[Контекст сжат:") {
				units[i].msgs[0].Content += note
			}
			return
		}
	}
}

func trimLargestUserMessage(units []turnUnit, excessTokens int) {
	excessChars := excessTokens*3 + 150
	for pass := 0; pass < 3 && excessChars > 0; pass++ {
		bestU, bestM, bestLen := -1, -1, 0
		for ui := range units {
			for mi := range units[ui].msgs {
				m := units[ui].msgs[mi]
				if m.Role != RoleUser && m.Role != RoleAssistant {
					continue
				}
				if len(m.Content) > bestLen && len(m.Content) > 400 {
					bestU, bestM, bestLen = ui, mi, len(m.Content)
				}
			}
		}
		if bestU < 0 {
			return
		}
		target := max(400, bestLen-excessChars)
		units[bestU].msgs[bestM].Content = trimMiddleUTF8(units[bestU].msgs[bestM].Content, target)
		saved := bestLen - len(units[bestU].msgs[bestM].Content)
		if saved <= 0 {
			return
		}
		excessChars -= saved
	}
}

// trimMiddleUTF8 keeps roughly 65% of the head and 35% of the tail while staying valid UTF-8.
func trimMiddleUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes < 80 {
		if len(s) <= maxBytes {
			return s
		}
		return truncateUTF8(s, maxBytes)
	}
	marker := fmt.Sprintf("\n... [сокращено %d байт для соблюдения контекстного окна] ...\n", len(s)-maxBytes)
	avail := maxBytes - len(marker)
	if avail < 60 {
		return truncateUTF8(s, maxBytes)
	}
	headBytes := avail * 65 / 100
	tailBytes := avail - headBytes
	head := truncateUTF8(s, headBytes)
	tail := tailUTF8(s, tailBytes)
	return head + marker + tail
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func tailUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// IsContextLengthError reports whether an upstream LLM error indicates context window overflow.
func IsContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	patterns := []string{
		"context_length_exceeded",
		"maximum context length",
		"context length",
		"context window",
		"exceeds the context",
		"prompt is too long",
		"input is too long",
		"too many tokens",
		"token limit",
		"max_model_len",
		"exceeds the model's maximum",
		"please reduce the length of the messages",
		"request too large",
	}
	for _, p := range patterns {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

var contextLimitRegexes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)maximum context length is\s+(\d+)\s*tokens?`),
	regexp.MustCompile(`(?i)context length is\s+(\d+)\s*tokens?`),
	regexp.MustCompile(`(?i)context window(?: of)?\s+(\d+)\s*tokens?`),
	regexp.MustCompile(`(?i)max_model_len[ =:]+(\d+)`),
	regexp.MustCompile(`(?i)prompt is too long:\s*\d+\s*tokens?\s*>\s*(\d+)\s*maximum`),
	regexp.MustCompile(`(?i)exceeds the available context size\s*\((\d+)\s*tokens?\)`),
	regexp.MustCompile(`(?i)maximum\s+(\d+)\s*tokens`),
}

// ParseContextLimitFromError tries to extract the provider-reported context window size from an error message.
func ParseContextLimitFromError(err error) int {
	if err == nil {
		return 0
	}
	msg := err.Error()
	for _, re := range contextLimitRegexes {
		m := re.FindStringSubmatch(msg)
		if len(m) >= 2 {
			if n, parseErr := strconv.Atoi(m[1]); parseErr == nil && n >= 1024 {
				return n
			}
		}
	}
	return 0
}

// ContextGuard wraps a Provider, proactively fitting every ChatRequest into the model's
// context window (calibrated against real Usage.PromptTokens) and reactively compacting &
// retrying if the server still reports overflow.
type ContextGuard struct {
	inner      Provider
	mu         sync.RWMutex
	limit      int
	tokenScale float64
}

// NewContextGuard wraps inner with proactive and reactive context window protection.
func NewContextGuard(inner Provider, contextWindow int) *ContextGuard {
	if contextWindow < minContextWindow {
		contextWindow = minContextWindow
	}
	return &ContextGuard{
		inner:      inner,
		limit:      contextWindow,
		tokenScale: 1.0,
	}
}

func (g *ContextGuard) Limit() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.limit
}

func (g *ContextGuard) state() (int, float64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.limit, g.tokenScale
}

func (g *ContextGuard) setLowerLimit(next int) {
	if next < minContextWindow {
		next = minContextWindow
	}
	g.mu.Lock()
	if next < g.limit {
		g.limit = next
	}
	g.mu.Unlock()
}

func (g *ContextGuard) observeUsage(rawEstTokens int, usage Usage) {
	if usage.PromptTokens <= 0 || usage.Estimated || rawEstTokens < 100 {
		return
	}
	g.mu.Lock()
	g.tokenScale = CalibrateTokenScale(g.tokenScale, rawEstTokens, usage.PromptTokens)
	g.mu.Unlock()
}

func (g *ContextGuard) ModelName() string {
	return g.inner.ModelName()
}

func (g *ContextGuard) Test(ctx context.Context) (string, error) {
	return g.inner.Test(ctx)
}

func (g *ContextGuard) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	const maxOverflowRetries = 2
	limit, scale := g.state()

	for attempt := 0; attempt <= maxOverflowRetries; attempt++ {
		fitted, stats := FitRequestWithScale(req, limit, scale)
		rawEst := EstimateRequestTokens(fitted)
		resp, err := g.inner.Chat(ctx, fitted)
		if err == nil {
			g.observeUsage(rawEst, resp.Usage)
			return resp, nil
		}
		if !IsContextLengthError(err) || attempt == maxOverflowRetries {
			return ChatResponse{}, err
		}

		nextLimit := ParseContextLimitFromError(err)
		if nextLimit > 0 && nextLimit < limit {
			limit = max(minContextWindow, nextLimit)
		} else {
			failedTotal := stats.EstimatedInputTokens + fitted.MaxTokens
			if failedTotal > 0 && failedTotal < limit {
				limit = max(minContextWindow, failedTotal*70/100)
			} else {
				limit = max(minContextWindow, limit*70/100)
			}
		}
		g.setLowerLimit(limit)
	}
	return ChatResponse{}, fmt.Errorf("context window exceeded")
}
