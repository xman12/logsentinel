package llm

import (
	"context"
	"testing"
)

func TestEstimateUsageAndTracker(t *testing.T) {
	inner := &stubProvider{resp: ChatResponse{
		Content: `{"ok":true}`,
		Model:   "stub",
	}}
	tr := Track(inner)
	resp, err := tr.Chat(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: RoleSystem, Content: "system prompt text"},
			{Role: RoleUser, Content: "analyze this rather long error message please"},
		},
		MaxTokens: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Usage.Estimated || resp.Usage.TotalTokens <= 0 {
		t.Fatalf("expected estimated usage, got %+v", resp.Usage)
	}
	usage, calls := tr.Snapshot()
	if calls != 1 || usage.TotalTokens != resp.Usage.TotalTokens {
		t.Fatalf("snapshot mismatch: usage=%+v calls=%d", usage, calls)
	}
}

func TestUsageAdd(t *testing.T) {
	a := Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	b := Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5, Estimated: true}
	sum := a.Add(b)
	if sum.PromptTokens != 13 || sum.CompletionTokens != 7 || sum.TotalTokens != 20 || !sum.Estimated {
		t.Fatalf("unexpected sum: %+v", sum)
	}
}

type stubProvider struct {
	resp ChatResponse
}

func (s *stubProvider) ModelName() string                       { return "stub" }
func (s *stubProvider) Test(context.Context) (string, error)     { return "OK", nil }
func (s *stubProvider) Chat(context.Context, ChatRequest) (ChatResponse, error) {
	return s.resp, nil
}
