package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCodexUsesResponsesAPI(t *testing.T) {
	var sawPath string
	var sawModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		sawModel, _ = payload["model"].(string)
		if !strings.Contains(string(body), "function_call_output") {
			t.Errorf("tool result was not sent as function_call_output: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"gpt-5.3-codex",
			"output":[
				{"type":"function_call","call_id":"call_1","name":"search_code","arguments":"{\"query\":\"timeout\"}"},
				{"type":"message","content":[{"type":"output_text","text":"{\"summary\":\"ok\"}"}]}
			],
			"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}
		}`))
	}))
	defer srv.Close()

	p := NewOpenAICompatProvider(srv.URL, "sk-test", "gpt-5.3-codex", 5)
	resp, err := p.Chat(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: RoleSystem, Content: "rules"},
			{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_prev", Name: "search_code", Arguments: json.RawMessage(`{"query":"x"}`)}}},
			{Role: RoleTool, ToolCallID: "call_prev", Content: "no matches"},
		},
		Tools:     []ToolDefinition{{Name: "search_code", Description: "search", Parameters: map[string]any{"type": "object"}}},
		MaxTokens: 128,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sawPath != "/responses" {
		t.Fatalf("path %s", sawPath)
	}
	if sawModel != "gpt-5.3-codex" {
		t.Fatalf("model %s", sawModel)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "search_code" {
		t.Fatalf("tools %#v", resp.ToolCalls)
	}
	if !strings.Contains(resp.Content, "summary") {
		t.Fatalf("content %q", resp.Content)
	}
	if resp.Usage.TotalTokens != 18 {
		t.Fatalf("usage %#v", resp.Usage)
	}
}

func TestChatModelStaysOnChatCompletions(t *testing.T) {
	var sawPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
	}))
	defer srv.Close()

	p := NewOpenAICompatProvider(srv.URL, "", "gpt-4o-mini", 5)
	if _, err := p.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if sawPath != "/chat/completions" {
		t.Fatalf("path %s", sawPath)
	}
}
