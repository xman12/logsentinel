package llm

import (
	"context"
	"encoding/json"
	"sync"
)

// UsageTracker wraps a Provider and accumulates token usage across Chat calls.
// When the upstream API omits usage (common for Ollama/local servers), tokens are
// estimated as ~4 characters per token.
type UsageTracker struct {
	Inner Provider

	mu    sync.Mutex
	usage Usage
	calls int
}

func Track(inner Provider) *UsageTracker {
	return &UsageTracker{Inner: inner}
}

func (t *UsageTracker) ModelName() string {
	return t.Inner.ModelName()
}

func (t *UsageTracker) Test(ctx context.Context) (string, error) {
	return t.Inner.Test(ctx)
}

func (t *UsageTracker) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	resp, err := t.Inner.Chat(ctx, req)
	if err != nil {
		return resp, err
	}

	usage := resp.Usage
	if usage.TotalTokens == 0 && usage.PromptTokens == 0 && usage.CompletionTokens == 0 {
		usage = EstimateUsage(req, resp)
	} else if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	resp.Usage = usage

	t.mu.Lock()
	t.usage = t.usage.Add(usage)
	t.calls++
	t.mu.Unlock()
	return resp, nil
}

func (t *UsageTracker) Snapshot() (Usage, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usage, t.calls
}

// EstimateUsage approximates tokens when the provider does not report usage.
func EstimateUsage(req ChatRequest, resp ChatResponse) Usage {
	promptChars := 0
	for _, m := range req.Messages {
		promptChars += len(m.Content)
		promptChars += len(m.ToolCallID) + len(m.ToolName)
		for _, tc := range m.ToolCalls {
			promptChars += len(tc.Name) + len(tc.Arguments) + len(tc.ID)
		}
	}
	for _, tool := range req.Tools {
		promptChars += len(tool.Name) + len(tool.Description)
		if b, err := json.Marshal(tool.Parameters); err == nil {
			promptChars += len(b)
		}
	}

	completionChars := len(resp.Content)
	for _, tc := range resp.ToolCalls {
		completionChars += len(tc.Name) + len(tc.Arguments) + len(tc.ID)
	}

	promptTokens := charsToTokens(promptChars)
	completionTokens := charsToTokens(completionChars)
	return Usage{
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      promptTokens + completionTokens,
		Estimated:        true,
	}
}

func charsToTokens(n int) int {
	if n <= 0 {
		return 0
	}
	// Rough English/code heuristic used across OpenAI-compatible tooling.
	tok := (n + 3) / 4
	if tok < 1 {
		return 1
	}
	return tok
}
