package analyzer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/scrubber"
)

const maxAgentSteps = 5

type Input struct {
	Project        model.Project
	Profile        model.LLMProfile
	RawLog         string
	ContextLogs    []model.LogEntry
	Labels         map[string]string
	MetricSnapshot *model.MetricSnapshot
	RepoHandle     *repo.Handle
}

type Verdict struct {
	NeedsAction        bool                 `json:"needs_action"`
	Severity           model.IncidentSeverity `json:"severity"`
	Category           string               `json:"category"`
	Summary            string               `json:"summary"`
	RootCause          string               `json:"root_cause"`
	RecommendedActions []string             `json:"recommended_actions"`
	Evidence           []model.CodeEvidence `json:"evidence"`
	Confidence         float64              `json:"confidence"`
	AgentSteps         []model.AgentStep    `json:"-"`
	ModelUsed          string               `json:"-"`
}

const systemPrompt = `You are a senior SRE and backend engineer analyzing production error logs alongside the project's source code repository.

Your task:
1. Examine the error log, labels, and surrounding context logs.
2. Use the repository inspection tools (search_code, read_file, list_files, git_log) to locate the exact code producing or handling this error and check recent commits if relevant.
3. Determine the true root cause, whether engineers need to react (needs_action), severity, and concrete recommended actions.

Rules:
- Never fabricate file paths, line numbers, or code behavior you did not observe.
- If the error is caused by an external dependency (DB outage, third-party API timeout, network, config/env), state clearly what the code does at the failing point and what infrastructure/config to inspect.
- Distinguish real bugs/outages from harmless noise (e.g., expected 4xx client errors logged at ERROR level, bot scans, canceled requests).
- Write summary, root_cause, recommended_actions, and evidence reasons in clear Russian (technical identifiers/code symbols stay in English).
- When finished investigating, respond ONLY with a single valid JSON object matching this exact schema (no extra markdown outside JSON):
{
  "needs_action": true,
  "severity": "ignore|low|medium|high|critical",
  "category": "code_bug|external_dependency|client_error|infrastructure|config|unknown",
  "summary": "Короткий заголовок сути проблемы (до 120 символов)",
  "root_cause": "Подробный технический разбор причины с указанием файлов, функций и механизма сбоя",
  "recommended_actions": ["Конкретный шаг 1", "Конкретный шаг 2"],
  "evidence": [
    {"file_path": "path/to/file.go", "start_line": 42, "end_line": 60, "commit_sha": "", "reason": "Почему этот участок кода относится к ошибке"}
  ],
  "confidence": 0.85
}`

func repoTools() []llm.ToolDefinition {
	return []llm.ToolDefinition{
		{
			Name:        "search_code",
			Description: "Search for a literal string (error message, function name, symbol) across repository files using git grep.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Literal text or symbol to search for",
					},
					"path_filter": map[string]any{
						"type":        "string",
						"description": "Optional subdirectory or file path to restrict search",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "read_file",
			Description: "Read lines from a file in the repository with line numbers.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path": map[string]any{
						"type":        "string",
						"description": "Relative path to the file inside the repository",
					},
					"start_line": map[string]any{
						"type":        "integer",
						"description": "1-based starting line number (default 1)",
					},
					"end_line": map[string]any{
						"type":        "integer",
						"description": "1-based ending line number (max 250 lines per call)",
					},
				},
				"required": []string{"file_path"},
			},
		},
		{
			Name:        "list_files",
			Description: "List tracked files in the repository, optionally filtered by directory prefix.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prefix": map[string]any{
						"type":        "string",
						"description": "Optional directory prefix, e.g. 'internal/' or 'src/'",
					},
				},
			},
		},
		{
			Name:        "git_log",
			Description: "Show recent git commits for the repository or a specific file.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path": map[string]any{
						"type":        "string",
						"description": "Optional relative file path to inspect recent changes",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of commits to return (default 8)",
					},
				},
			},
		},
	}
}

func Analyze(ctx context.Context, provider llm.Provider, in Input) (Verdict, error) {
	rawLog := in.RawLog
	ctxLogs := in.ContextLogs
	if in.Profile.ScrubPII {
		rawLog = scrubber.Scrub(rawLog)
		scrubbedCtx := make([]model.LogEntry, len(ctxLogs))
		for i, e := range ctxLogs {
			e.Line = scrubber.Scrub(e.Line)
			scrubbedCtx[i] = e
		}
		ctxLogs = scrubbedCtx
	}

	ctxWindow := llm.EffectiveContextWindow(in.Profile)

	var userPrompt string
	if in.MetricSnapshot != nil {
		userPrompt = buildMetricPrompt(in.Project.Name, *in.MetricSnapshot, ctxLogs, ctxWindow)
	} else {
		userPrompt = buildLogPrompt(in.Project.Name, rawLog, ctxLogs, in.Labels, ctxWindow)
	}

	var (
		verdict Verdict
		err     error
	)

	if in.Profile.UseTools && in.RepoHandle != nil {
		verdict, err = runAgenticLoop(ctx, provider, in.Profile, in.RepoHandle, userPrompt, ctxWindow)
		if err != nil {
			// If a local model fails tool-calling syntax, gracefully fall back to context-first mode
			if in.Profile.IsLocal {
				verdict, err = runContextFirst(ctx, provider, in.Profile, in.RepoHandle, rawLog, userPrompt, ctxWindow)
			}
		}
	} else {
		verdict, err = runContextFirst(ctx, provider, in.Profile, in.RepoHandle, rawLog, userPrompt, ctxWindow)
	}
	if err != nil {
		return Verdict{}, err
	}

	// Enrich evidence with clickable GitLab links
	if in.RepoHandle != nil {
		for i := range verdict.Evidence {
			ev := &verdict.Evidence[i]
			if ev.FilePath != "" && ev.GitLabURL == "" {
				ev.GitLabURL = in.RepoHandle.BuildGitLabFileURL(ev.FilePath, ev.StartLine, ev.EndLine)
			}
		}
	}
	normalizeVerdict(&verdict)
	if verdict.ModelUsed == "" {
		verdict.ModelUsed = provider.ModelName()
	}
	return verdict, nil
}

func runAgenticLoop(ctx context.Context, provider llm.Provider, profile model.LLMProfile, rh *repo.Handle, userPrompt string, ctxWindow int) (Verdict, error) {
	messages := []llm.Message{
		{Role: llm.RoleSystem, Content: systemPrompt},
		{Role: llm.RoleUser, Content: userPrompt},
	}
	tools := repoTools()
	toolCap := llm.ToolOutputCharLimit(ctxWindow)
	tokenScale := 1.0
	steps := make([]model.AgentStep, 0)
	var lastModel string

	for step := 0; step < maxAgentSteps; step++ {
		useToolsNow := tools
		toolChoice := ""
		if step == maxAgentSteps-1 {
			// Keep tools in the prefix with tool_choice="none" to preserve KV cache on local servers.
			if len(useToolsNow) > 0 {
				toolChoice = "none"
			}
			messages = append(messages, llm.Message{
				Role:    llm.RoleUser,
				Content: "You have reached the tool call limit. Do not call any more tools. Now produce the final JSON verdict based on everything you observed.",
			})
		}

		req, fitStats := llm.FitRequestWithScale(llm.ChatRequest{
			Messages:    messages,
			Tools:       useToolsNow,
			ToolChoice:  toolChoice,
			Temperature: profile.Temperature,
			MaxTokens:   profile.MaxTokens,
		}, ctxWindow, tokenScale)
		if fitStats.Compacted {
			messages = req.Messages
			steps = append(steps, model.AgentStep{
				Tool: "context_compact",
				OutputPreview: fmt.Sprintf("Сжат контекст под окно %d токенов (~%d → ~%d ток., сжато выводов: %d, удалено шагов: %d)",
					fitStats.ContextWindow, fitStats.InitialInputTokens, fitStats.EstimatedInputTokens, fitStats.ShrunkTools, fitStats.DroppedTurns),
			})
		}
		rawEst := llm.EstimateRequestTokens(req)

		resp, err := provider.Chat(ctx, req)
		if err != nil {
			return Verdict{}, err
		}
		if resp.Usage.PromptTokens > 0 && !resp.Usage.Estimated {
			tokenScale = llm.CalibrateTokenScale(tokenScale, rawEst, resp.Usage.PromptTokens)
		}
		lastModel = resp.Model

		if len(resp.ToolCalls) == 0 {
			verdict, err := parseVerdictJSON(resp.Content)
			if err != nil {
				// Ask once to reformat into valid JSON
				messages = append(messages,
					llm.Message{Role: llm.RoleAssistant, Content: resp.Content},
					llm.Message{Role: llm.RoleUser, Content: "Your response was not valid JSON. Output ONLY the JSON object matching the required schema."},
				)
				retryReq, _ := llm.FitRequest(llm.ChatRequest{
					Messages:    messages,
					Temperature: 0,
					MaxTokens:   profile.MaxTokens,
				}, ctxWindow)
				retryResp, retryErr := provider.Chat(ctx, retryReq)
				if retryErr != nil {
					return Verdict{}, fmt.Errorf("parse verdict: %w", err)
				}
				verdict, err = parseVerdictJSON(retryResp.Content)
				if err != nil {
					return Verdict{}, fmt.Errorf("parse verdict after retry: %w", err)
				}
			}
			verdict.AgentSteps = steps
			verdict.ModelUsed = lastModel
			return verdict, nil
		}

		messages = append(messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		for _, tc := range resp.ToolCalls {
			toolOut := executeRepoTool(ctx, rh, tc)
			steps = append(steps, model.AgentStep{
				Tool:          tc.Name,
				Input:         string(tc.Arguments),
				OutputPreview: truncate(toolOut, 300),
			})
			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    truncate(toolOut, toolCap),
			})
		}
	}

	return Verdict{}, errors.New("agent exceeded step limit without producing verdict")
}

// runContextFirst gathers relevant code snippets automatically before making a single LLM call.
// Ideal for local models without reliable function calling.
func runContextFirst(ctx context.Context, provider llm.Provider, profile model.LLMProfile, rh *repo.Handle, rawLog, userPrompt string, ctxWindow int) (Verdict, error) {
	_, _, _, snippetCap, grepCap := llm.IncidentPromptBudgets(ctxWindow)
	steps := make([]model.AgentStep, 0)
	var codeContext strings.Builder

	if rh != nil {
		// 1. Try reading files directly referenced in stacktrace/log (e.g. handler.go:123)
		refs := extractFileLineRefs(rawLog)
		for i, ref := range refs {
			if i >= 3 {
				break
			}
			start := max(1, ref.line-25)
			end := ref.line + 25
			content, err := rh.ReadFile(ref.path, start, end)
			if err == nil {
				steps = append(steps, model.AgentStep{
					Tool:          "auto_read_file",
					Input:         fmt.Sprintf("%s:%d", ref.path, ref.line),
					OutputPreview: truncate(content, 240),
				})
				codeContext.WriteString("\n" + truncate(content, snippetCap) + "\n")
			}
		}

		// 2. Search code for distinctive phrases from the error log
		phrases := extractSearchPhrases(rawLog)
		for i, ph := range phrases {
			if i >= 3 {
				break
			}
			matches, err := rh.SearchCode(ctx, ph, "", 15)
			if err == nil && matches != "No matches found." {
				steps = append(steps, model.AgentStep{
					Tool:          "auto_search_code",
					Input:         ph,
					OutputPreview: truncate(matches, 240),
				})
				codeContext.WriteString(fmt.Sprintf("\n--- git grep %q ---\n%s\n", ph, truncate(matches, grepCap)))
			}
		}

		// 3. Recent commits
		if gl, err := rh.GitLog(ctx, "", 6); err == nil {
			steps = append(steps, model.AgentStep{
				Tool:          "auto_git_log",
				Input:         "recent 6 commits",
				OutputPreview: truncate(gl, 240),
			})
			codeContext.WriteString("\n--- Recent git commits ---\n" + truncate(gl, grepCap) + "\n")
		}
	}

	fullPrompt := userPrompt
	if codeContext.Len() > 0 {
		fullPrompt += "\n\n### Automatically gathered repository context:\n" + codeContext.String()
	}

	req, fitStats := llm.FitRequest(llm.ChatRequest{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: systemPrompt},
			{Role: llm.RoleUser, Content: fullPrompt},
		},
		Temperature: profile.Temperature,
		MaxTokens:   profile.MaxTokens,
	}, ctxWindow)
	if fitStats.Compacted {
		steps = append(steps, model.AgentStep{
			Tool: "context_compact",
			OutputPreview: fmt.Sprintf("Промпт сокращён под окно %d токенов (~%d → ~%d ток.)",
				fitStats.ContextWindow, fitStats.InitialInputTokens, fitStats.EstimatedInputTokens),
		})
	}

	resp, err := provider.Chat(ctx, req)
	if err != nil {
		return Verdict{}, err
	}

	verdict, err := parseVerdictJSON(resp.Content)
	if err != nil {
		return Verdict{}, fmt.Errorf("parse verdict: %w", err)
	}
	verdict.AgentSteps = steps
	verdict.ModelUsed = resp.Model
	return verdict, nil
}

func executeRepoTool(ctx context.Context, rh *repo.Handle, tc llm.ToolCall) string {
	var args map[string]any
	_ = json.Unmarshal(tc.Arguments, &args)
	if args == nil {
		args = map[string]any{}
	}

	strArg := func(k string) string {
		if v, ok := args[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
		return ""
	}
	intArg := func(k string) int {
		if v, ok := args[k]; ok {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case string:
				i, _ := strconv.Atoi(n)
				return i
			}
		}
		return 0
	}

	var (
		out string
		err error
	)
	switch tc.Name {
	case "search_code":
		out, err = rh.SearchCode(ctx, strArg("query"), strArg("path_filter"), 30)
	case "read_file":
		out, err = rh.ReadFile(strArg("file_path"), intArg("start_line"), intArg("end_line"))
	case "list_files":
		out, err = rh.ListFiles(ctx, strArg("prefix"), 100)
	case "git_log":
		out, err = rh.GitLog(ctx, strArg("file_path"), intArg("limit"))
	default:
		return fmt.Sprintf("Error: unknown tool %q", tc.Name)
	}
	if err != nil {
		return fmt.Sprintf("Tool error: %v", err)
	}
	return out
}

func buildLogPrompt(projectName, rawLog string, ctxLogs []model.LogEntry, labels map[string]string, ctxWindow int) string {
	rawLogCap, ctxLineCap, ctxTotalCap, _, _ := llm.IncidentPromptBudgets(ctxWindow)
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\n", projectName)
	if len(labels) > 0 {
		b.WriteString("Stream labels:\n")
		for k, v := range labels {
			fmt.Fprintf(&b, "  %s=%s\n", k, v)
		}
	}
	b.WriteString("\n### Error log entry:\n```\n")
	b.WriteString(truncate(rawLog, rawLogCap))
	b.WriteString("\n```\n")

	if len(ctxLogs) > 0 {
		b.WriteString("\n### Surrounding context logs:\n```\n")
		used := 0
		omitted := 0
		for _, e := range ctxLogs {
			line := fmt.Sprintf("[%s] %s\n", e.Timestamp.Format("15:04:05.000"), truncate(e.Line, ctxLineCap))
			if used+len(line) > ctxTotalCap {
				omitted++
				continue
			}
			b.WriteString(line)
			used += len(line)
		}
		if omitted > 0 {
			fmt.Fprintf(&b, "... (%d context log lines omitted to fit model context window)\n", omitted)
		}
		b.WriteString("```\n")
	}
	b.WriteString("\nInvestigate this error using the repository tools and return the JSON verdict.")
	return b.String()
}

func buildMetricPrompt(projectName string, snap model.MetricSnapshot, ctxLogs []model.LogEntry, ctxWindow int) string {
	_, ctxLineCap, ctxTotalCap, _, _ := llm.IncidentPromptBudgets(ctxWindow)
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\n", projectName)
	b.WriteString("Alert source: Grafana Metric Anomaly (Prometheus / PromQL)\n\n")
	fmt.Fprintf(&b, "### Metric / Graph Anomaly Details:\n")
	fmt.Fprintf(&b, "- Graph / Panel: %s\n", snap.MonitorName)
	fmt.Fprintf(&b, "- PromQL: `%s`\n", snap.PromQL)
	fmt.Fprintf(&b, "- Detector: %s\n", snap.DetectorType)
	fmt.Fprintf(&b, "- Anomaly Reason: %s\n", snap.Reason)
	fmt.Fprintf(&b, "- Baseline Avg: %.4g | Recent Avg: %.4g | Peak Value: %.4g at %s\n",
		snap.BaselineAvg, snap.RecentAvg, snap.PeakValue, snap.PeakTime.Format("2006-01-02 15:04:05 UTC"))
	if snap.ZScore != 0 {
		fmt.Fprintf(&b, "- Z-Score: %.2f\n", snap.ZScore)
	}
	if snap.GrowthPct != 0 {
		fmt.Fprintf(&b, "- Growth over window: +%.1f%%\n", snap.GrowthPct)
	}
	if len(snap.SeriesLabels) > 0 {
		b.WriteString("- Series labels:\n")
		for k, v := range snap.SeriesLabels {
			fmt.Fprintf(&b, "    %s=%s\n", k, v)
		}
	}

	if len(ctxLogs) > 0 {
		b.WriteString("\n### Correlated error/warning logs from Loki around anomaly time:\n```\n")
		used := 0
		omitted := 0
		for _, e := range ctxLogs {
			line := fmt.Sprintf("[%s] %s\n", e.Timestamp.Format("15:04:05.000"), truncate(e.Line, ctxLineCap))
			if used+len(line) > ctxTotalCap {
				omitted++
				continue
			}
			b.WriteString(line)
			used += len(line)
		}
		if omitted > 0 {
			fmt.Fprintf(&b, "... (%d correlated log lines omitted to fit model context window)\n", omitted)
		}
		b.WriteString("```\n")
	} else {
		b.WriteString("\n(No matching error logs were found in Loki around the anomaly window — check git_log for recent deployments/commits and search_code for the metric or related handlers.)\n")
	}

	b.WriteString("\nInvestigate why this graph/metric degraded using the repository tools (especially git_log for recent commits and search_code for metric/endpoint names) and return the JSON verdict.")
	return b.String()
}

func parseVerdictJSON(text string) (Verdict, error) {
	s := strings.TrimSpace(text)
	// Strip markdown fences if present
	if idx := strings.Index(s, "```"); idx != -1 {
		rest := s[idx+3:]
		if nl := strings.Index(rest, "\n"); nl != -1 {
			rest = rest[nl+1:]
		}
		if end := strings.LastIndex(rest, "```"); end != -1 {
			s = strings.TrimSpace(rest[:end])
		}
	}
	// Extract outermost JSON object
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start == -1 || end == -1 || end <= start {
		return Verdict{}, fmt.Errorf("no JSON object found in LLM output: %s", truncate(text, 200))
	}
	rawJSON := s[start : end+1]

	var v Verdict
	if err := json.Unmarshal([]byte(rawJSON), &v); err != nil {
		return Verdict{}, fmt.Errorf("invalid verdict JSON: %w (raw: %s)", err, truncate(rawJSON, 250))
	}
	return v, nil
}

func normalizeVerdict(v *Verdict) {
	switch v.Severity {
	case model.SeverityIgnore, model.SeverityLow, model.SeverityMedium, model.SeverityHigh, model.SeverityCritical:
	default:
		if v.NeedsAction {
			v.Severity = model.SeverityMedium
		} else {
			v.Severity = model.SeverityLow
		}
	}
	if v.Category == "" {
		v.Category = "unknown"
	}
	if v.Summary == "" {
		v.Summary = "Ошибка без заголовка"
	}
	if v.RecommendedActions == nil {
		v.RecommendedActions = []string{}
	}
	if v.Evidence == nil {
		v.Evidence = []model.CodeEvidence{}
	}
	if v.Confidence < 0 {
		v.Confidence = 0
	}
	if v.Confidence > 1 {
		v.Confidence = 1
	}
}

type fileRef struct {
	path string
	line int
}

var reFileLine = regexp.MustCompile(`([A-Za-z0-9_.\-/]+\.(?:go|py|ts|tsx|js|jsx|java|kt|rs|rb|php|cs|cpp|c)):(\d+)`)

func extractFileLineRefs(logText string) []fileRef {
	matches := reFileLine.FindAllStringSubmatch(logText, 10)
	seen := map[string]bool{}
	out := make([]fileRef, 0, len(matches))
	for _, m := range matches {
		p := strings.TrimPrefix(m[1], "/")
		ln, _ := strconv.Atoi(m[2])
		key := fmt.Sprintf("%s:%d", p, ln)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, fileRef{path: p, line: ln})
	}
	return out
}

var reQuotedMsg = regexp.MustCompile(`(?:"msg"|"message"|"error"|"err")\s*:\s*"([^"]{8,80})"`)

func extractSearchPhrases(logText string) []string {
	out := make([]string, 0, 3)
	for _, m := range reQuotedMsg.FindAllStringSubmatch(logText, 3) {
		p := strings.TrimSpace(m[1])
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		firstLine := strings.TrimSpace(strings.Split(logText, "\n")[0])
		words := strings.Fields(firstLine)
		if len(words) >= 3 {
			// Take up to 4 middle words as a heuristic grep phrase
			end := min(len(words), 6)
			start := max(0, end-4)
			out = append(out, strings.Join(words[start:end], " "))
		}
	}
	return out
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...(truncated)"
}
