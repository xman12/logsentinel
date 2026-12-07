package analyzer

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
)

type mockProvider struct {
	calls int
}

func (m *mockProvider) ModelName() string { return "mock-model" }
func (m *mockProvider) Test(context.Context) (string, error) {
	return "OK", nil
}

func (m *mockProvider) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	m.calls++
	if m.calls == 1 {
		return llm.ChatResponse{
			Model: "mock-model",
			ToolCalls: []llm.ToolCall{
				{
					ID:        "call_1",
					Name:      "search_code",
					Arguments: json.RawMessage(`{"query":"failed to charge invoice"}`),
				},
			},
		}, nil
	}
	if m.calls == 2 {
		return llm.ChatResponse{
			Model: "mock-model",
			ToolCalls: []llm.ToolCall{
				{
					ID:        "call_2",
					Name:      "read_file",
					Arguments: json.RawMessage(`{"file_path":"billing.go","start_line":1,"end_line":20}`),
				},
			},
		}, nil
	}
	return llm.ChatResponse{
		Model: "mock-model",
		Content: `{
			"needs_action": true,
			"severity": "high",
			"category": "code_bug",
			"summary": "Дублирование списания инвойса",
			"root_cause": "Функция ChargeInvoice не проверяет идемпотентность перед вставкой",
			"recommended_actions": ["Добавить проверку idempotency_key"],
			"evidence": [{"file_path": "billing.go", "start_line": 4, "end_line": 6, "reason": "Логирование ошибки"}],
			"confidence": 0.92
		}`,
	}, nil
}

func TestAnalyzeAgenticLoop(t *testing.T) {
	tmp := t.TempDir()
	code := "package billing\n\nimport \"log\"\n\nfunc ChargeInvoice() {\n\tlog.Println(\"failed to charge invoice\")\n}\n"
	if err := os.WriteFile(filepath.Join(tmp, "billing.go"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "billing.go"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	rh := &repo.Handle{
		Dir:        tmp,
		RepoWebURL: "https://gitlab.com/acme/billing",
		Branch:     "main",
	}

	verdict, err := Analyze(context.Background(), &mockProvider{}, Input{
		Project: model.Project{Name: "Billing"},
		Profile: model.LLMProfile{UseTools: true, ScrubPII: true, Model: "mock-model"},
		RawLog:  `ERROR failed to charge invoice for user@example.com`,
		RepoHandle: rh,
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !verdict.NeedsAction || verdict.Severity != model.SeverityHigh {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
	if len(verdict.AgentSteps) != 2 {
		t.Fatalf("expected 2 agent steps, got %d", len(verdict.AgentSteps))
	}
	if len(verdict.Evidence) != 1 || !strings.Contains(verdict.Evidence[0].GitLabURL, "https://gitlab.com/acme/billing/-/blob/main/billing.go#L4-6") {
		t.Fatalf("unexpected evidence GitLab URL: %+v", verdict.Evidence)
	}
}
