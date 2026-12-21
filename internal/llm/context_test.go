package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"logsentinel/internal/model"
)

func TestInferAndEffectiveContextWindow(t *testing.T) {
	cases := []struct {
		name    string
		profile model.LLMProfile
		want    int
	}{
		{
			name:    "explicit overrides model",
			profile: model.LLMProfile{Model: "gpt-4o", ContextWindow: 32768},
			want:    32768,
		},
		{
			name:    "local conservative default when auto",
			profile: model.LLMProfile{Model: "qwen2.5-coder:14b", IsLocal: true, ContextWindow: 0},
			want:    defaultLocalContext,
		},
		{
			name:    "local explicit respected",
			profile: model.LLMProfile{Model: "qwen2.5-coder:14b", IsLocal: true, ContextWindow: 65536},
			want:    65536,
		},
		{
			name:    "claude 200k",
			profile: model.LLMProfile{Model: "claude-sonnet-4-5", ProviderType: model.LLMProviderAnthropic},
			want:    200000,
		},
		{
			name:    "gpt-4o 128k",
			profile: model.LLMProfile{Model: "openai/gpt-4o-mini"},
			want:    128000,
		},
		{
			name:    "gemini 2.5 1m",
			profile: model.LLMProfile{Model: "google/gemini-2.5-pro"},
			want:    1000000,
		},
		{
			name:    "deepseek 64k",
			profile: model.LLMProfile{Model: "deepseek-chat"},
			want:    64000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveContextWindow(tc.profile)
			if got != tc.want {
				t.Fatalf("EffectiveContextWindow(%+v) = %d, want %d", tc.profile, got, tc.want)
			}
		})
	}
}

func TestFitRequestPreservesToolCallPairsAndCompacts(t *testing.T) {
	msgs := []Message{
		{Role: RoleSystem, Content: "You are an engineer."},
		{Role: RoleUser, Content: "Fix incident: NullPointerException in billing.go:42"},
	}
	// Add 10 tool turns with large outputs (~2000 tokens each -> ~20000 tokens total).
	bigOut := strings.Repeat("func billingHandler() error { return nil }\n", 140)
	for i := 0; i < 10; i++ {
		callID := fmt.Sprintf("call_%d", i)
		msgs = append(msgs,
			Message{
				Role: RoleAssistant,
				ToolCalls: []ToolCall{{
					ID:        callID,
					Name:      "read_file",
					Arguments: json.RawMessage(`{"file_path":"billing.go"}`),
				}},
			},
			Message{
				Role:       RoleTool,
				ToolCallID: callID,
				ToolName:   "read_file",
				Content:    bigOut,
			},
		)
	}

	fitted, stats := FitRequest(ChatRequest{
		Messages:  msgs,
		MaxTokens: 1024,
	}, 4096)

	if !stats.Compacted {
		t.Fatalf("expected request to be compacted, stats=%+v", stats)
	}
	if stats.EstimatedInputTokens > stats.InputBudget {
		t.Fatalf("estimated input %d exceeds input budget %d", stats.EstimatedInputTokens, stats.InputBudget)
	}
	if stats.EstimatedInputTokens+fitted.MaxTokens > 4096 {
		t.Fatalf("input %d + max_tokens %d exceeds 4096", stats.EstimatedInputTokens, fitted.MaxTokens)
	}

	// Verify system and initial user anchor are preserved.
	if len(fitted.Messages) < 3 || fitted.Messages[0].Role != RoleSystem || fitted.Messages[1].Role != RoleUser {
		t.Fatalf("unexpected prefix roles: %+v", fitted.Messages)
	}
	if !strings.Contains(fitted.Messages[1].Content, "billing.go:42") {
		t.Fatalf("initial incident prompt lost: %q", fitted.Messages[1].Content)
	}

	// Verify no orphaned RoleTool messages exist and every assistant tool_call is followed by matching RoleTool.
	for i := 0; i < len(fitted.Messages); i++ {
		m := fitted.Messages[i]
		if m.Role == RoleTool {
			if i == 0 || (fitted.Messages[i-1].Role != RoleAssistant && fitted.Messages[i-1].Role != RoleTool) {
				t.Fatalf("orphaned RoleTool at index %d", i)
			}
		}
		if m.Role == RoleAssistant && len(m.ToolCalls) > 0 {
			for j, tc := range m.ToolCalls {
				idx := i + 1 + j
				if idx >= len(fitted.Messages) || fitted.Messages[idx].Role != RoleTool || fitted.Messages[idx].ToolCallID != tc.ID {
					t.Fatalf("assistant tool_call %s missing matching tool result at index %d", tc.ID, idx)
				}
			}
		}
	}
}

func TestFitRequestMultiTurnChatKeepsLatestQuestion(t *testing.T) {
	msgs := []Message{
		{Role: RoleSystem, Content: "You are an investigator."},
	}
	for i := 0; i < 8; i++ {
		msgs = append(msgs,
			Message{Role: RoleUser, Content: fmt.Sprintf("Old question %d: %s", i, strings.Repeat("details ", 250))},
			Message{Role: RoleAssistant, Content: fmt.Sprintf("Old answer %d: %s", i, strings.Repeat("analysis ", 250))},
		)
	}
	msgs = append(msgs, Message{Role: RoleUser, Content: "CURRENT_QUESTION: Why did payments fail at 10:15?"})

	fitted, stats := FitRequest(ChatRequest{
		Messages:  msgs,
		MaxTokens: 1024,
	}, 4096)

	if !stats.Compacted || stats.DroppedTurns == 0 {
		t.Fatalf("expected old chat turns to be dropped, stats=%+v", stats)
	}
	last := fitted.Messages[len(fitted.Messages)-1]
	if last.Role != RoleUser || !strings.Contains(last.Content, "CURRENT_QUESTION") {
		t.Fatalf("latest question was not preserved: %+v", last)
	}
	// First non-system message must be RoleUser (valid for Anthropic & OpenAI).
	if fitted.Messages[1].Role != RoleUser {
		t.Fatalf("first non-system message must be RoleUser, got %s", fitted.Messages[1].Role)
	}
}

func TestFitRequestClampsMaxTokensForSmallWindow(t *testing.T) {
	req := ChatRequest{
		Messages: []Message{
			{Role: RoleSystem, Content: "sys"},
			{Role: RoleUser, Content: strings.Repeat("error log line\n", 400)},
		},
		MaxTokens: 4096,
	}
	fitted, stats := FitRequest(req, 4096)
	if !stats.ClampedMaxTokens {
		t.Fatalf("expected MaxTokens to be clamped for 4096 window, stats=%+v", stats)
	}
	if fitted.MaxTokens >= 4096 || fitted.MaxTokens < minOutputTokensClamp {
		t.Fatalf("unexpected clamped MaxTokens: %d", fitted.MaxTokens)
	}
	if stats.EstimatedInputTokens+fitted.MaxTokens > 4096 {
		t.Fatalf("input %d + max_tokens %d exceeds 4096", stats.EstimatedInputTokens, fitted.MaxTokens)
	}
}

func TestParseContextLimitFromError(t *testing.T) {
	cases := []struct {
		err  string
		want int
	}{
		{"This model's maximum context length is 8192 tokens. However, your messages resulted in 10240 tokens.", 8192},
		{"prompt is too long: 210000 tokens > 200000 maximum", 200000},
		{"request (9000 tokens) exceeds the available context size (4096 tokens)", 4096},
		{"max_model_len=16384 exceeded", 16384},
		{"rate limit exceeded", 0},
	}
	for _, tc := range cases {
		got := ParseContextLimitFromError(errors.New(tc.err))
		if got != tc.want {
			t.Fatalf("ParseContextLimitFromError(%q) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

type fakeOverflowProvider struct {
	serverLimit int
	attempts    int
	lastTokens  int
}

func (f *fakeOverflowProvider) Chat(_ context.Context, req ChatRequest) (ChatResponse, error) {
	f.attempts++
	est := EstimateRequestTokens(req)
	f.lastTokens = est
	if est+req.MaxTokens > f.serverLimit {
		return ChatResponse{}, fmt.Errorf("llm error (400): This model's maximum context length is %d tokens. However, your messages resulted in %d tokens.", f.serverLimit, est+req.MaxTokens)
	}
	return ChatResponse{Content: "ok", Model: "local-8k"}, nil
}

func (f *fakeOverflowProvider) Test(context.Context) (string, error) { return "ok", nil }
func (f *fakeOverflowProvider) ModelName() string                    { return "local-8k" }

func TestContextGuardRecoversFromServerOverflowError(t *testing.T) {
	inner := &fakeOverflowProvider{serverLimit: 4096}
	// Suppose profile assumed 32768, but the actual vLLM/Ollama server has 4096.
	guard := NewContextGuard(inner, 32768)

	msgs := []Message{
		{Role: RoleSystem, Content: "You are an engineer."},
		{Role: RoleUser, Content: strings.Repeat("stacktrace line in app.go:99\n", 900)},
	}
	resp, err := guard.Chat(context.Background(), ChatRequest{
		Messages:  msgs,
		MaxTokens: 1024,
	})
	if err != nil {
		t.Fatalf("expected ContextGuard to recover, got error: %v", err)
	}
	if resp.Content != "ok" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if inner.attempts != 2 {
		t.Fatalf("expected 2 attempts (1 overflow + 1 compacted retry), got %d", inner.attempts)
	}
	if guard.Limit() > 4096 {
		t.Fatalf("expected guard to learn lower limit <= 4096, got %d", guard.Limit())
	}
}

func TestFitRequestHysteresisAvoidsNextTurnThrashing(t *testing.T) {
	msgs := []Message{
		{Role: RoleSystem, Content: "You are an investigator."},
		{Role: RoleUser, Content: "Investigate slow payments."},
	}
	chunk := strings.Repeat("log line with order_id=12345 status=pending latency=540ms\n", 80)
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("c%d", i)
		msgs = append(msgs,
			Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: id, Name: "search_logs", Arguments: json.RawMessage(`{}`)}}},
			Message{Role: RoleTool, ToolCallID: id, ToolName: "search_logs", Content: chunk},
		)
	}

	fitted, stats := FitRequest(ChatRequest{Messages: msgs, MaxTokens: 1024}, 8192)
	if !stats.Compacted {
		t.Fatalf("expected compaction, stats=%+v", stats)
	}
	// After compaction, there should be noticeable headroom (< 85% of inputBudget)
	// so the very next tool call doesn't immediately thrash the KV cache.
	if stats.EstimatedInputTokens > stats.InputBudget*85/100 {
		t.Fatalf("expected hysteresis headroom below 85%% of budget (%d), got %d", stats.InputBudget, stats.EstimatedInputTokens)
	}

	// Appending one more modest turn should fit WITHOUT triggering compaction again.
	nextMsgs := append(fitted.Messages,
		Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "c_next", Name: "read_file", Arguments: json.RawMessage(`{}`)}}},
		Message{Role: RoleTool, ToolCallID: "c_next", ToolName: "read_file", Content: strings.Repeat("code line\n", 40)},
	)
	_, nextStats := FitRequest(ChatRequest{Messages: nextMsgs, MaxTokens: 1024}, 8192)
	if nextStats.Compacted {
		t.Fatalf("expected next turn to fit without re-compacting, stats=%+v", nextStats)
	}
}

func TestCalibrateTokenScaleAdjustsFitRequest(t *testing.T) {
	// Suppose our heuristic estimated 2000 tokens, but server reported 3400 actual prompt tokens (1.7x).
	scale := CalibrateTokenScale(1.0, 2000, 3400)
	if scale < 1.65 || scale > 1.75 {
		t.Fatalf("unexpected calibrated scale: %.3f", scale)
	}

	msgs := []Message{
		{Role: RoleSystem, Content: "sys"},
		{Role: RoleUser, Content: strings.Repeat("абвгд 12345 json field ", 400)},
	}
	// Without scale (~3100 raw tokens) it fits in 8192; with 1.7x scale (~5300) it still fits;
	// in 4096 window with 1.7x scale it must compact cleanly below budget.
	_, stats := FitRequestWithScale(ChatRequest{Messages: msgs, MaxTokens: 1024}, 4096, scale)
	if !stats.Compacted {
		t.Fatalf("expected calibrated FitRequestWithScale to compact, stats=%+v", stats)
	}
	if stats.EstimatedInputTokens > stats.InputBudget {
		t.Fatalf("calibrated estimated %d exceeds budget %d", stats.EstimatedInputTokens, stats.InputBudget)
	}
}
