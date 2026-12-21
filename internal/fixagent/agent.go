package fixagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/scrubber"
)

// maxSteps is the number of model calls the editor may make. One call is
// one search, read, or edit. The whole fix is also stopped after 60 minutes.
const maxSteps = 150

// Outcome is what the model did before git commit.
type Outcome struct {
	Summary string
	Usage   llm.Usage
	Calls   int
}

// Run asks the model to edit the worktree. It does not commit or push.
func Run(ctx context.Context, provider llm.Provider, profile model.LLMProfile, handle *repo.Handle, inc model.Incident, repoNote string, onStep func([]model.AgentStep)) (Outcome, error) {
	if handle == nil {
		return Outcome{}, fmt.Errorf("репозиторий недоступен")
	}
	ctxWindow := llm.EffectiveContextWindow(profile)
	toolCap := llm.ToolOutputCharLimit(ctxWindow)
	tokenScale := 1.0
	messages := []llm.Message{
		{Role: llm.RoleSystem, Content: systemPrompt},
		{Role: llm.RoleUser, Content: userPrompt(profile, inc, repoNote)},
	}
	var out Outcome
	var steps []model.AgentStep
	seen := map[string]int{}
	budget := profile.MaxTokens
	emptyReplies := 0
	report := func() {
		if onStep == nil {
			return
		}
		onStep(append([]model.AgentStep(nil), steps...))
	}
	for step := 0; step < maxSteps; step++ {
		if step == maxSteps-3 {
			messages = append(messages, llm.Message{
				Role:    llm.RoleUser,
				Content: "Few steps remain. Stop searching. Apply the code change with replace_in_file, then call finish. If the fix is unsafe, call finish and explain why.",
			})
		}
		req, fitStats := llm.FitRequestWithScale(llm.ChatRequest{
			Messages:    messages,
			Tools:       tools(),
			Temperature: profile.Temperature,
			MaxTokens:   budget,
		}, ctxWindow, tokenScale)
		if fitStats.Compacted {
			messages = req.Messages
			steps = append(steps, model.AgentStep{
				Tool: "контекст",
				OutputPreview: fmt.Sprintf("Сжатие истории под окно %d токенов (~%d → ~%d ток., сжато выводов: %d, удалено шагов: %d)",
					fitStats.ContextWindow, fitStats.InitialInputTokens, fitStats.EstimatedInputTokens, fitStats.ShrunkTools, fitStats.DroppedTurns),
			})
			report()
		}
		rawEst := llm.EstimateRequestTokens(req)
		resp, err := provider.Chat(ctx, req)
		if err != nil {
			return out, err
		}
		if resp.Usage.PromptTokens > 0 && !resp.Usage.Estimated {
			tokenScale = llm.CalibrateTokenScale(tokenScale, rawEst, resp.Usage.PromptTokens)
		}
		out.Calls++
		out.Usage = out.Usage.Add(resp.Usage)
		if len(resp.ToolCalls) == 0 {
			text := strings.TrimSpace(resp.Content)
			if text == "" {
				emptyReplies++
				if emptyReplies == 1 {
					note := "Модель вернула пустой ответ. Повторяю запрос."
					maxBudgetCap := min(16384, max(2048, ctxWindow/2))
					if outputCut(resp, budget) && budget > 0 && budget < maxBudgetCap {
						note = fmt.Sprintf("Ответ обрезан лимитом токенов (%d). Повторяю с большим лимитом.", budget)
						budget *= 2
						if budget > maxBudgetCap {
							budget = maxBudgetCap
						}
					}
					steps = append(steps, model.AgentStep{Tool: "лимит", OutputPreview: note})
					report()
					messages = append(messages, llm.Message{
						Role:    llm.RoleUser,
						Content: "Your previous reply was empty, so no edit was made. Continue now: call replace_in_file or write_file, or call finish and explain why in Russian. Do not reply with empty content.",
					})
					continue
				}
				return out, emptyReplyError(resp, budget)
			}
			steps = append(steps, model.AgentStep{Tool: "мысль", OutputPreview: truncate(text, 700)})
			report()
			out.Summary = text
			if outputCut(resp, budget) {
				out.Summary += "\n\nОтвет модели обрезан лимитом выходных токенов."
			}
			return out, nil
		}
		emptyReplies = 0
		if text := strings.TrimSpace(resp.Content); text != "" {
			steps = append(steps, model.AgentStep{Tool: "мысль", OutputPreview: truncate(text, 700)})
		}
		messages = append(messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})
		finished := false
		for _, tc := range resp.ToolCalls {
			if tc.Name == "finish" {
				out.Summary = finishSummary(tc.Arguments, resp.Content)
				steps = append(steps, model.AgentStep{Tool: "finish", OutputPreview: truncate(out.Summary, 700)})
				report()
				finished = true
				messages = append(messages, llm.Message{
					Role:       llm.RoleTool,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Content:    "ok",
				})
				continue
			}
			var result string
			if repeatedRead(tc, seen) {
				result = "This exact read or search was already done. Use that result. Edit the file or call finish. Do not repeat the call."
			} else {
				result = execute(ctx, handle, tc)
			}
			steps = append(steps, model.AgentStep{
				Tool:          tc.Name,
				Input:         toolInput(tc),
				OutputPreview: truncate(result, 500),
			})
			report()
			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    truncate(result, toolCap),
			})
		}
		if finished {
			return out, nil
		}
	}
	messages = append(messages, llm.Message{
		Role:    llm.RoleUser,
		Content: "Step limit reached. Do not search or read more files. Apply the remaining edit with replace_in_file or write_file, then call finish. If you cannot change the code safely, call finish and explain why in Russian.",
	})
	finalReq, finalFit := llm.FitRequestWithScale(llm.ChatRequest{
		Messages:    messages,
		Tools:       editTools(),
		Temperature: profile.Temperature,
		MaxTokens:   budget,
	}, ctxWindow, tokenScale)
	if finalFit.Compacted {
		steps = append(steps, model.AgentStep{
			Tool: "контекст",
			OutputPreview: fmt.Sprintf("Сжатие истории перед финальной правкой (~%d → ~%d ток.)",
				finalFit.InitialInputTokens, finalFit.EstimatedInputTokens),
		})
		report()
	}
	resp, err := provider.Chat(ctx, finalReq)
	if err != nil {
		return out, err
	}
	out.Calls++
	out.Usage = out.Usage.Add(resp.Usage)
	if strings.TrimSpace(resp.Content) == "" && len(resp.ToolCalls) == 0 {
		return out, emptyReplyError(resp, budget)
	}
	if text := strings.TrimSpace(resp.Content); text != "" && len(resp.ToolCalls) == 0 {
		out.Summary = text
		steps = append(steps, model.AgentStep{Tool: "мысль", OutputPreview: truncate(text, 700)})
		report()
		return out, nil
	}
	messages = append(messages, llm.Message{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls})
	var finishCall *llm.ToolCall
	for i := range resp.ToolCalls {
		tc := resp.ToolCalls[i]
		if tc.Name == "finish" {
			finishCall = &resp.ToolCalls[i]
			continue
		}
		if tc.Name != "replace_in_file" && tc.Name != "write_file" {
			continue
		}
		result := execute(ctx, handle, tc)
		steps = append(steps, model.AgentStep{Tool: tc.Name, Input: toolInput(tc), OutputPreview: truncate(result, 500)})
		report()
	}
	if finishCall != nil {
		out.Summary = finishSummary(finishCall.Arguments, resp.Content)
		steps = append(steps, model.AgentStep{Tool: "finish", OutputPreview: truncate(out.Summary, 700)})
		report()
		return out, nil
	}
	if out.Summary == "" {
		out.Summary = "Агент остановился по лимиту шагов и не завершил правку."
	}
	steps = append(steps, model.AgentStep{Tool: "лимит", OutputPreview: out.Summary})
	report()
	return out, nil
}

func outputCut(resp llm.ChatResponse, budget int) bool {
	switch strings.ToLower(strings.TrimSpace(resp.StopReason)) {
	case "length", "max_tokens", "max_output_tokens":
		return true
	}
	return budget > 0 && resp.Usage.CompletionTokens > 0 && resp.Usage.CompletionTokens >= budget
}

func emptyReplyError(resp llm.ChatResponse, budget int) error {
	limit := budget
	if limit <= 0 {
		limit = 2048
	}
	if outputCut(resp, budget) {
		return fmt.Errorf("модель обрезала ответ по лимиту выходных токенов (max_tokens=%d) и не успела вызвать правку файла. Увеличьте max_tokens у профиля для исправления: для reasoning-моделей нужно 8192 или больше", limit)
	}
	return fmt.Errorf("модель вернула пустой ответ и не вызвала правку файла. Это не лимит шагов и не лимит времени. Обычно max_tokens (%d) съедается рассуждением модели или контекст уже полный. Увеличьте max_tokens у профиля для исправления", limit)
}

func repeatedRead(tc llm.ToolCall, seen map[string]int) bool {
	switch tc.Name {
	case "search_code", "read_file", "list_files":
	default:
		return false
	}
	sig := tc.Name + "\n" + string(tc.Arguments)
	seen[sig]++
	return seen[sig] > 1
}

func toolInput(tc llm.ToolCall) string {
	var m map[string]any
	if len(tc.Arguments) == 0 || json.Unmarshal(tc.Arguments, &m) != nil {
		return truncate(string(tc.Arguments), 180)
	}
	parts := make([]string, 0, 4)
	for _, key := range []string{"query", "file_path", "path_filter", "prefix"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			parts = append(parts, key+"="+truncate(v, 120))
		}
	}
	if v, ok := m["old_string"].(string); ok && v != "" {
		parts = append(parts, "old="+truncate(v, 80))
	}
	return strings.Join(parts, " ")
}

func userPrompt(profile model.LLMProfile, inc model.Incident, repoNote string) string {
	logText := inc.RawLog
	if profile.ScrubPII {
		logText = scrubber.Scrub(logText)
	}
	var b strings.Builder
	if note := strings.TrimSpace(repoNote); note != "" {
		fmt.Fprintf(&b, "%s\n\n", note)
	}
	fmt.Fprintf(&b, "Incident %s\n", inc.ID)
	if inc.ProjectName != "" {
		fmt.Fprintf(&b, "Project: %s\n", inc.ProjectName)
	}
	fmt.Fprintf(&b, "Severity: %s\nSummary: %s\n\n", inc.Severity, strings.TrimSpace(inc.Summary))
	if cause := strings.TrimSpace(inc.RootCause); cause != "" {
		fmt.Fprintf(&b, "Root cause:\n%s\n\n", cause)
	}
	if len(inc.RecommendedActions) > 0 {
		b.WriteString("Suggested actions:\n")
		for _, act := range inc.RecommendedActions {
			act = strings.TrimSpace(act)
			if act != "" {
				fmt.Fprintf(&b, "- %s\n", act)
			}
		}
		b.WriteString("\n")
	}
	if len(inc.Evidence) > 0 {
		b.WriteString("Code locations from the investigation:\n")
		for _, ev := range inc.Evidence {
			if ev.FilePath == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s", ev.FilePath)
			if ev.StartLine > 0 {
				fmt.Fprintf(&b, ":%d", ev.StartLine)
				if ev.EndLine > ev.StartLine {
					fmt.Fprintf(&b, "-%d", ev.EndLine)
				}
			}
			if ev.Reason != "" {
				fmt.Fprintf(&b, " — %s", ev.Reason)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if logText != "" {
		fmt.Fprintf(&b, "Log:\n```\n%s\n```\n", truncate(logText, 4000))
	}
	b.WriteString("\nFix this bug in the current checkout. Call finish when the edit is ready.")
	return b.String()
}

func execute(ctx context.Context, handle *repo.Handle, tc llm.ToolCall) string {
	var args struct {
		FilePath   string `json:"file_path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		Content    string `json:"content"`
		Query      string `json:"query"`
		PathFilter string `json:"path_filter"`
		Prefix     string `json:"prefix"`
		StartLine  int    `json:"start_line"`
		EndLine    int    `json:"end_line"`
	}
	if len(tc.Arguments) > 0 {
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "Error: invalid tool arguments: " + err.Error()
		}
	}
	var (
		out string
		err error
	)
	switch tc.Name {
	case "search_code":
		out, err = handle.SearchCode(ctx, args.Query, args.PathFilter, 30)
	case "read_file":
		out, err = handle.ReadFile(args.FilePath, args.StartLine, args.EndLine)
	case "list_files":
		out, err = handle.ListFiles(ctx, args.Prefix, 80)
	case "replace_in_file":
		out, err = handle.ReplaceInFile(args.FilePath, args.OldString, args.NewString)
	case "write_file":
		out, err = handle.WriteFile(args.FilePath, args.Content)
	default:
		return fmt.Sprintf("Error: unknown tool %q", tc.Name)
	}
	if err != nil {
		return "Error: " + err.Error()
	}
	return out
}

func finishSummary(raw json.RawMessage, fallback string) string {
	var args struct {
		Summary string `json:"summary"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &args) == nil {
		if s := strings.TrimSpace(args.Summary); s != "" {
			return s
		}
	}
	return strings.TrimSpace(fallback)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…truncated"
}

func editTools() []llm.ToolDefinition {
	out := make([]llm.ToolDefinition, 0, 3)
	for _, tool := range tools() {
		switch tool.Name {
		case "replace_in_file", "write_file", "finish":
			out = append(out, tool)
		}
	}
	return out
}

func tools() []llm.ToolDefinition {
	return []llm.ToolDefinition{
		{
			Name:        "search_code",
			Description: "Search the repository for a literal string.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":       map[string]any{"type": "string"},
					"path_filter": map[string]any{"type": "string"},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "read_file",
			Description: "Read a range of lines from a repository file.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path":  map[string]any{"type": "string"},
					"start_line": map[string]any{"type": "integer"},
					"end_line":   map[string]any{"type": "integer"},
				},
				"required": []string{"file_path"},
			},
		},
		{
			Name:        "list_files",
			Description: "List tracked files, optionally under a directory prefix.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prefix": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "replace_in_file",
			Description: "Replace one unique exact snippet in a file. old_string must match once.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path":  map[string]any{"type": "string"},
					"old_string": map[string]any{"type": "string"},
					"new_string": map[string]any{"type": "string"},
				},
				"required": []string{"file_path", "old_string", "new_string"},
			},
		},
		{
			Name:        "write_file",
			Description: "Create or overwrite a text file with the full contents.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path": map[string]any{"type": "string"},
					"content":   map[string]any{"type": "string"},
				},
				"required": []string{"file_path", "content"},
			},
		},
		{
			Name:        "finish",
			Description: "Stop after the fix is ready. summary is a short explanation in Russian.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"summary": map[string]any{"type": "string"},
				},
				"required": []string{"summary"},
			},
		},
	}
}

const systemPrompt = `You are a coding agent fixing one production incident.
The checkout is already a dedicated git branch. Do not switch branches, do not push, and do not change git config.
The log may come from another service. Edit this checkout: it is the repository chosen for the fix.
Edit only the code required to fix this incident. Do not reformat unrelated files.
Search only until you find the code named in the root cause, then edit it. Do not repeat the same search or read.
Prefer replace_in_file. old_string must be copied exactly from read_file and must occur once.
When the fix is ready, call finish with a short Russian summary of the change.
If you cannot fix it safely, call finish and do not edit files.`
