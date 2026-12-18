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

type searchUntilClose struct{}

func (searchUntilClose) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	last := req.Messages[len(req.Messages)-1].Content
	if strings.Contains(last, "Step limit reached") {
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{
			{ID: "f", Name: "finish", Arguments: json.RawMessage(`{"summary":"Правка после лимита"}`)},
			{ID: "e", Name: "replace_in_file", Arguments: json.RawMessage(`{"file_path":"app.txt","old_string":"version = 1","new_string":"version = 2"}`)},
		}}, nil
	}
	return llm.ChatResponse{ToolCalls: []llm.ToolCall{
		{ID: "s", Name: "search_code", Arguments: json.RawMessage(`{"query":"version"}`)},
	}}, nil
}

func (searchUntilClose) Test(context.Context) (string, error) { return "ok", nil }
func (searchUntilClose) ModelName() string                    { return "scripted" }

type retryEmpty struct {
	n       int
	retried int
}

func (p *retryEmpty) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	p.n++
	switch p.n {
	case 1:
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{
			ID: "s", Name: "search_code", Arguments: json.RawMessage(`{"query":"version"}`),
		}}}, nil
	case 2:
		return llm.ChatResponse{StopReason: "length", Usage: llm.Usage{CompletionTokens: req.MaxTokens}}, nil
	case 3:
		if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "previous reply was empty") {
			return llm.ChatResponse{}, nil
		}
		if req.MaxTokens != 4096 {
			return llm.ChatResponse{}, nil
		}
		p.retried = req.MaxTokens
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{
			ID: "e", Name: "replace_in_file",
			Arguments: json.RawMessage(`{"file_path":"app.txt","old_string":"version = 1","new_string":"version = 2"}`),
		}}}, nil
	default:
		return llm.ChatResponse{ToolCalls: []llm.ToolCall{{
			ID: "f", Name: "finish", Arguments: json.RawMessage(`{"summary":"Поменял version на 2"}`),
		}}}, nil
	}
}

func (p *retryEmpty) Test(context.Context) (string, error) { return "ok", nil }
func (p *retryEmpty) ModelName() string                    { return "scripted" }

func TestRunRetriesEmptyReplyThenEdits(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	provider := &retryEmpty{}
	out, err := Run(context.Background(), provider, model.LLMProfile{MaxTokens: 2048}, &repo.Handle{Dir: dir}, model.Incident{
		ID: "inc-1", Summary: "неверная версия",
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if provider.retried != 4096 || out.Summary != "Поменял version на 2" {
		t.Fatalf("retried=%d summary=%q", provider.retried, out.Summary)
	}
}

type alwaysEmpty struct{}

func (alwaysEmpty) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{StopReason: "length", Usage: llm.Usage{CompletionTokens: req.MaxTokens}}, nil
}
func (alwaysEmpty) Test(context.Context) (string, error) { return "ok", nil }
func (alwaysEmpty) ModelName() string                    { return "scripted" }

func TestRunReportsRepeatedEmptyReply(t *testing.T) {
	_, err := Run(context.Background(), alwaysEmpty{}, model.LLMProfile{MaxTokens: 2048}, &repo.Handle{Dir: t.TempDir()}, model.Incident{
		ID: "inc-1", Summary: "неверная версия",
	}, "", nil)
	if err == nil || !strings.Contains(err.Error(), "лимиту выходных токенов") || !strings.Contains(err.Error(), "max_tokens=4096") {
		t.Fatal(err)
	}
}

func TestRunEditsAfterStepLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Run(context.Background(), searchUntilClose{}, model.LLMProfile{}, &repo.Handle{Dir: dir}, model.Incident{
		ID: "inc-1", Summary: "неверная версия",
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary != "Правка после лимита" {
		t.Fatalf("summary: %q", out.Summary)
	}
	body, err := os.ReadFile(filepath.Join(dir, "app.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(body)) != "version = 2" {
		t.Fatalf("file: %q", body)
	}
}
