package investigator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"logsentinel/internal/codex"
	"logsentinel/internal/cursorcli"
	"logsentinel/internal/llm"
	"logsentinel/internal/mcp"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
)

const maxInvestigationSteps = 25

type RunInput struct {
	Store     *storage.Store
	Repos     *repo.Manager
	Codex     *codex.Client
	Cursor    *cursorcli.Client
	Session   model.ChatSession
	History   []model.ChatMessage
	Profile   model.LLMProfile
	UserInput string
	OnStep    func(steps []model.AgentStep, statusText string)
}

type RunOutput struct {
	Answer    string
	Steps     []model.AgentStep
	ModelUsed string
	Usage     llm.Usage
	Calls     int
}

// Run executes one turn of an interactive holistic investigation chat across all
// supported LLM profile types: OpenAI-compatible, Anthropic, Codex CLI, and Cursor CLI.
func Run(ctx context.Context, in RunInput) (RunOutput, error) {
	publish := func(steps []model.AgentStep, statusText string) {
		if in.OnStep != nil {
			in.OnStep(steps, statusText)
		}
	}

	publish(nil, "Подключаю репозитории, Grafana и MCP-серверы проекта")
	tk, err := BuildToolkit(
		ctx,
		in.Store,
		in.Repos,
		in.Session.ProjectID,
		in.Session.ExtraProjectIDs,
		in.Profile.ScrubPII,
		publish,
	)
	if err != nil {
		return RunOutput{}, err
	}
	defer tk.Close()

	switch in.Profile.ProviderType {
	case model.LLMProviderCursorCLI:
		return runWithCursorCLI(ctx, in, tk, publish)
	case model.LLMProviderCodexCLI:
		return runWithCodexCLI(ctx, in, tk, publish)
	default:
		return runWithAPIProvider(ctx, in, tk, publish)
	}
}

func runWithAPIProvider(ctx context.Context, in RunInput, tk *Toolkit, publish func([]model.AgentStep, string)) (RunOutput, error) {
	provider, err := llm.NewProviderFromProfile(in.Profile)
	if err != nil {
		return RunOutput{}, err
	}

	systemPrompt := buildSystemPrompt(tk, false)
	messages := make([]llm.Message, 0, len(in.History)+3)
	messages = append(messages, llm.Message{
		Role:    llm.RoleSystem,
		Content: systemPrompt,
	})
	for _, m := range in.History {
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		role := llm.RoleUser
		if m.Role == "assistant" {
			role = llm.RoleAssistant
		}
		messages = append(messages, llm.Message{
			Role:    role,
			Content: m.Content,
		})
	}
	messages = append(messages, llm.Message{
		Role:    llm.RoleUser,
		Content: in.UserInput,
	})

	tools := tk.Definitions()
	if !in.Profile.UseTools {
		tools = nil
	}

	temp := in.Profile.Temperature
	if temp <= 0 {
		temp = 0.1
	}
	maxTokens := in.Profile.MaxTokens
	if maxTokens < 2048 {
		maxTokens = 4096
	}

	var totalUsage llm.Usage
	calls := 0
	modelUsed := in.Profile.Model
	ctxWindow := llm.EffectiveContextWindow(in.Profile)
	toolCap := llm.ToolOutputCharLimit(ctxWindow)
	tokenScale := 1.0

	for step := 0; step < maxInvestigationSteps; step++ {
		publish(tk.Steps(), fmt.Sprintf("Модель анализирует данные (шаг %d)", step+1))

		reqTools := tools
		toolChoice := ""
		if step == maxInvestigationSteps-1 {
			// Keep tools in the prompt prefix and set tool_choice="none" so llama.cpp/vLLM/OpenAI
			// reuse the KV prompt cache instead of re-prefilling tens of thousands of tokens.
			if len(reqTools) > 0 {
				toolChoice = "none"
			}
			messages = append(messages, llm.Message{
				Role:    llm.RoleUser,
				Content: "Достигнут лимит шагов расследования. Больше не вызывай инструменты. Сформируй итоговое структурированное заключение на основе уже собранных данных.",
			})
		}

		req, fitStats := llm.FitRequestWithScale(llm.ChatRequest{
			Messages:    messages,
			Tools:       reqTools,
			ToolChoice:  toolChoice,
			Temperature: temp,
			MaxTokens:   maxTokens,
		}, ctxWindow, tokenScale)
		if fitStats.Compacted {
			messages = req.Messages
			publish(tk.Steps(), fmt.Sprintf("Контекст сжат под окно модели (%d токенов)", fitStats.ContextWindow))
		}
		rawEst := llm.EstimateRequestTokens(req)

		resp, err := provider.Chat(ctx, req)
		if err != nil {
			return RunOutput{Steps: tk.Steps(), ModelUsed: modelUsed, Usage: totalUsage, Calls: calls}, err
		}
		calls++
		totalUsage = totalUsage.Add(resp.Usage)
		if resp.Usage.PromptTokens > 0 && !resp.Usage.Estimated {
			tokenScale = llm.CalibrateTokenScale(tokenScale, rawEst, resp.Usage.PromptTokens)
		}
		if resp.Model != "" {
			modelUsed = resp.Model
		}

		if len(resp.ToolCalls) == 0 {
			answer := strings.TrimSpace(resp.Content)
			if answer == "" {
				answer = "Модель вернула пустой ответ."
			}
			return RunOutput{
				Answer:    answer,
				Steps:     tk.Steps(),
				ModelUsed: modelUsed,
				Usage:     totalUsage,
				Calls:     calls,
			}, nil
		}

		messages = append(messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		for _, tc := range resp.ToolCalls {
			result, execErr := tk.Execute(ctx, tc.Name, tc.Arguments)
			if execErr != nil {
				result = "Tool error: " + execErr.Error()
			}
			if len(result) > toolCap {
				result = clipRunes(result, toolCap) + fmt.Sprintf("\n... [обрезано до %d симв. под контекстное окно модели]", toolCap)
			}
			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    result,
			})
		}
	}

	return RunOutput{
		Answer:    "Не удалось завершить расследование в пределах лимита шагов.",
		Steps:     tk.Steps(),
		ModelUsed: modelUsed,
		Usage:     totalUsage,
		Calls:     calls,
	}, nil
}

func runWithCursorCLI(ctx context.Context, in RunInput, tk *Toolkit, publish func([]model.AgentStep, string)) (RunOutput, error) {
	if in.Cursor == nil {
		return RunOutput{}, fmt.Errorf("Cursor CLI не настроен на сервере")
	}
	bridge, err := mcp.StartBridgeServer(tk.Definitions(), tk.Execute)
	if err != nil {
		return RunOutput{}, err
	}
	defer bridge.Close()

	prompt := buildCLIPrompt(tk, in.History, in.UserInput)
	publish(tk.Steps(), "Cursor CLI расследует обращение")

	res, err := in.Cursor.Investigate(ctx, tk.PrimaryRepoDir(), in.Profile.Model, prompt, bridge.URL, bridge.Token, func(cliSteps []model.AgentStep) {
		merged := mergeCLISteps(tk.Steps(), cliSteps)
		publish(merged, fmt.Sprintf("Cursor CLI выполняет расследование (%d шагов)", len(merged)))
	})
	merged := mergeCLISteps(tk.Steps(), res.Steps)
	modelUsed := in.Profile.Model
	if strings.TrimSpace(modelUsed) == "" {
		modelUsed = "cursor-cli"
	}
	if err != nil {
		return RunOutput{Steps: merged, ModelUsed: modelUsed, Usage: res.Usage, Calls: res.Calls}, err
	}
	answer := strings.TrimSpace(res.Summary)
	if answer == "" {
		answer = "Cursor CLI завершил работу без текстового ответа."
	}
	return RunOutput{
		Answer:    answer,
		Steps:     merged,
		ModelUsed: modelUsed,
		Usage:     res.Usage,
		Calls:     max(res.Calls, 1),
	}, nil
}

func runWithCodexCLI(ctx context.Context, in RunInput, tk *Toolkit, publish func([]model.AgentStep, string)) (RunOutput, error) {
	if in.Codex == nil {
		return RunOutput{}, fmt.Errorf("Codex CLI не настроен на сервере")
	}
	bridge, err := mcp.StartBridgeServer(tk.Definitions(), tk.Execute)
	if err != nil {
		return RunOutput{}, err
	}
	defer bridge.Close()

	prompt := buildCLIPrompt(tk, in.History, in.UserInput)
	publish(tk.Steps(), "Codex CLI расследует обращение")

	res, err := in.Codex.Investigate(ctx, tk.PrimaryRepoDir(), in.Profile.Model, prompt, bridge.URL, bridge.Token, func(cliSteps []model.AgentStep) {
		merged := mergeCLISteps(tk.Steps(), cliSteps)
		publish(merged, fmt.Sprintf("Codex CLI выполняет расследование (%d шагов)", len(merged)))
	})
	merged := mergeCLISteps(tk.Steps(), res.Steps)
	modelUsed := in.Profile.Model
	if strings.TrimSpace(modelUsed) == "" {
		modelUsed = "codex-cli"
	}
	if err != nil {
		return RunOutput{Steps: merged, ModelUsed: modelUsed, Usage: res.Usage, Calls: res.Calls}, err
	}
	answer := strings.TrimSpace(res.Summary)
	if answer == "" {
		answer = "Codex CLI завершил работу без текстового ответа."
	}
	return RunOutput{
		Answer:    answer,
		Steps:     merged,
		ModelUsed: modelUsed,
		Usage:     res.Usage,
		Calls:     max(res.Calls, 1),
	}, nil
}

func buildSystemPrompt(tk *Toolkit, viaMCPBridge bool) string {
	var b strings.Builder
	b.WriteString(`You are a senior Staff Engineer and SRE conducting a comprehensive product- and system-level investigation in LogSentinel.
A team member has come with a question, user complaint, business anomaly, or incident idea — there may or may not be an explicit error log.

Your mission:
Investigate the issue holistically by combining ALL available evidence sources:
1. Product / domain data via attached MCP server tools (to inspect real business entities, statuses, balances, orders, configs, users, etc.).
2. Runtime observability via Grafana Loki logs (search_logs), Jaeger traces (search_traces, get_trace), and Prometheus metrics (query_metrics).
3. Source code & recent commits across the primary project and related projects (search_code, read_file, list_files, git_log).

Rules:
- Start by identifying what facts you need to check (entity state in MCP, logs/traces around the time/ID, and code logic that governs this flow).
- Cross-check product data against logs and actual source code before drawing conclusions.
- Never fabricate data, log lines, MCP responses, file paths, or line numbers you did not observe.
- If a source is unavailable or returns no data, explicitly mention that in your conclusion.
- Do not modify any files or perform destructive mutations.
- Respond in clear, structured Russian (keep code symbols, file paths, IDs, and technical terms in English).
- Structure your final conclusion with clear sections when appropriate:
  - **Краткий вывод** — суть причины / ответ на запрос
  - **Данные продукта (MCP)** — что найдено в продукте (если применялось)
  - **Логи и трейсы** — что произошло в рантайме (если применялось)
  - **Разбор по коду** — конкретные файлы, строки, условия/логика
  - **Рекомендации** — что проверить или исправить дальше
`)
	if viaMCPBridge {
		b.WriteString("\nIMPORTANT: All LogSentinel investigation tools (search_logs, search_traces, get_trace, query_metrics, list_scope, related-project code tools, and all product MCP tools prefixed with mcp__*) are attached via the `logsentinel` MCP server. Use them actively!\n")
	}

	b.WriteString("\n--- Investigation Context ---\n")
	b.WriteString(tk.execListScope())
	return b.String()
}

func buildCLIPrompt(tk *Toolkit, history []model.ChatMessage, userInput string) string {
	var b strings.Builder
	b.WriteString(buildSystemPrompt(tk, true))
	if len(history) > 0 {
		b.WriteString("\n--- Previous Conversation ---\n")
		for _, m := range history {
			if strings.TrimSpace(m.Content) == "" {
				continue
			}
			label := "User"
			if m.Role == "assistant" {
				label = "Assistant"
			}
			b.WriteString(fmt.Sprintf("%s:\n%s\n\n", label, m.Content))
		}
	}
	b.WriteString("\n--- Current Question ---\n")
	b.WriteString(userInput)
	b.WriteString("\n")
	return b.String()
}

// mergeCLISteps keeps all detailed bridge tool steps (which have exact inputs and
// output previews) and appends non-MCP native CLI steps (like local reads/commands).
func mergeCLISteps(bridgeSteps, cliSteps []model.AgentStep) []model.AgentStep {
	out := make([]model.AgentStep, 0, len(bridgeSteps)+len(cliSteps))
	out = append(out, bridgeSteps...)
	for _, s := range cliSteps {
		low := strings.ToLower(s.Tool)
		// Skip generic CLI wrapper entries for MCP calls already tracked in bridgeSteps
		// and final "ответ" duplicates.
		if strings.Contains(low, "mcp") || low == "ответ" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// BuildAutoTitle derives a concise Russian session title from the first user message.
func BuildAutoTitle(message string) string {
	clean := strings.TrimSpace(strings.ReplaceAll(message, "\n", " "))
	for strings.Contains(clean, "  ") {
		clean = strings.ReplaceAll(clean, "  ", " ")
	}
	if clean == "" {
		return "Новое расследование"
	}
	return clipRunes(clean, 64)
}

// Ensure json import stays used if future helpers need it.
var _ = json.Valid
