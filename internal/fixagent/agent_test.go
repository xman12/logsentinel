package fixagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
)

type scripted struct {
	responses []llm.ChatResponse
}

func (s *scripted) Chat(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
	resp := s.responses[0]
	s.responses = s.responses[1:]
	return resp, nil
}

func (s *scripted) Test(context.Context) (string, error) { return "ok", nil }
func (s *scripted) ModelName() string                    { return "scripted" }

func TestRunReplacesFileAndFinishes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := &repo.Handle{Dir: dir}
	provider := &scripted{responses: []llm.ChatResponse{
		{ToolCalls: []llm.ToolCall{{
			ID:        "1",
			Name:      "replace_in_file",
			Arguments: json.RawMessage(`{"file_path":"app.txt","old_string":"version = 1","new_string":"version = 2"}`),
		}}},
		{ToolCalls: []llm.ToolCall{{
			ID:        "2",
			Name:      "finish",
			Arguments: json.RawMessage(`{"summary":"Поменял version на 2"}`),
		}}},
	}}
	out, err := Run(context.Background(), provider, model.LLMProfile{}, handle, model.Incident{
		ID: "inc-1", Summary: "неверная версия", RawLog: "version mismatch",
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary != "Поменял version на 2" || out.Calls != 2 {
		t.Fatalf("outcome: %+v", out)
	}
	body, err := os.ReadFile(filepath.Join(dir, "app.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(body)) != "version = 2" {
		t.Fatalf("file: %q", body)
	}
}
