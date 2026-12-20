package investigator

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"logsentinel/internal/crypto"
	"logsentinel/internal/llm"
	"logsentinel/internal/mcp"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
)

func TestRunHolisticInvestigationWithMCPAndCode(t *testing.T) {
	dir := t.TempDir()

	// Sample project source code on disk.
	repoDir := filepath.Join(dir, "billing-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	code := `package billing
func CanApplyPromo(tier string) bool {
	return tier == "pro"
}
`
	if err := os.WriteFile(filepath.Join(repoDir, "promo.go"), []byte(code), 0o644); err != nil {
		t.Fatalf("write code: %v", err)
	}

	// Start a live product MCP server exposing get_account + disabled write_account.
	mcpBridge, err := mcp.StartBridgeServer([]llm.ToolDefinition{
		{
			Name:        "get_account",
			Description: "Get user account tier and status",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"user_id": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "delete_account",
			Description: "Delete user account",
			Parameters:  map[string]any{"type": "object"},
		},
	}, func(_ context.Context, name string, args json.RawMessage) (string, error) {
		return `{"user_id":"u-99","tier":"basic","promo_attempts":2}`, nil
	})
	if err != nil {
		t.Fatalf("StartBridgeServer: %v", err)
	}
	defer mcpBridge.Close()

	// Mock OpenAI-compatible LLM server that calls MCP tool, reads code, then answers.
	var callNum atomic.Int32
	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		// Verify disabled MCP tool is NOT exposed.
		for _, tool := range req.Tools {
			if strings.Contains(tool.Function.Name, "delete_account") {
				t.Errorf("disabled MCP tool should not be exposed to LLM: %s", tool.Function.Name)
			}
		}

		n := callNum.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			// Find the exposed get_account MCP tool name.
			mcpName := ""
			for _, tool := range req.Tools {
				if strings.HasSuffix(tool.Function.Name, "get_account") {
					mcpName = tool.Function.Name
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "mock-gpt",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"id":   "tc_1",
								"type": "function",
								"function": map[string]any{
									"name":      mcpName,
									"arguments": `{"user_id":"u-99"}`,
								},
							},
							{
								"id":   "tc_2",
								"type": "function",
								"function": map[string]any{
									"name":      "read_file",
									"arguments": `{"file_path":"promo.go","start_line":1,"end_line":20}`,
								},
							},
						},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 30, "total_tokens": 130},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "mock-gpt",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": "У пользователя u-99 тариф basic, а в promo.go (CanApplyPromo) промокод разрешён только для tier == \"pro\".",
					},
				}},
				"usage": map[string]any{"prompt_tokens": 180, "completion_tokens": 50, "total_tokens": 230},
			})
		}
	}))
	defer llmServer.Close()

	// Wire SQLite store, MCP server, project, and chat session.
	box, err := crypto.NewBox("", dir)
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}
	store, err := storage.Open(filepath.Join(dir, "db.sqlite"), box)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	g, _ := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{Name: "G", BaseURL: "http://127.0.0.1:1", AuthType: model.GrafanaAuthToken, APIToken: "t"})
	prof, _ := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name:         "MockLLM",
		ProviderType: model.LLMProviderOpenAICompat,
		BaseURL:      llmServer.URL,
		Model:        "mock-gpt",
		APIKey:       "k",
		UseTools:     true,
		TimeoutSec:   15,
	})
	mcpSrv, err := store.CreateMCPServer(ctx, model.MCPServer{
		Name:          "Product Billing",
		Transport:     model.MCPTransportHTTP,
		URL:           mcpBridge.URL,
		Headers:       map[string]string{"Authorization": "Bearer " + mcpBridge.Token},
		ToolPolicy:    model.MCPToolPolicyAllExceptDisabled,
		DisabledTools: []string{"delete_account"},
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	proj, err := store.CreateProject(ctx, model.Project{
		Name:                "billing",
		GrafanaConnectionID: g.ID,
		LokiDatasourceUID:   "loki",
		LogQLQuery:          `{app="billing"}`,
		GitLabRepoURL:       repoDir,
		LLMProfileID:        prof.ID,
		MCPServerIDs:        []string{mcpSrv.ID},
		Enabled:             true,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sess, err := store.CreateChatSession(ctx, model.ChatSession{
		ProjectID:    proj.ID,
		LLMProfileID: prof.ID,
	})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}

	out, err := Run(ctx, RunInput{
		Store:     store,
		Repos:     repo.NewManager(filepath.Join(dir, "repos")),
		Session:   sess,
		Profile:   prof,
		UserInput: "Почему у пользователя u-99 не применился промокод?",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.Answer, "promo.go") || !strings.Contains(out.Answer, "basic") {
		t.Fatalf("unexpected investigation answer: %q", out.Answer)
	}
	if len(out.Steps) != 2 {
		t.Fatalf("expected 2 steps (MCP + read_file), got %d: %+v", len(out.Steps), out.Steps)
	}
	if out.Usage.TotalTokens != 360 || out.Calls != 2 {
		t.Fatalf("unexpected usage: %+v calls=%d", out.Usage, out.Calls)
	}
}
