package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"logsentinel/internal/crypto"
	"logsentinel/internal/llm"
	"logsentinel/internal/mcp"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
)

func TestMCPAndChatAPIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "service-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "orders.go"), []byte("package orders\nconst MaxAmount = 5000\n"), 0o644); err != nil {
		t.Fatalf("write orders.go: %v", err)
	}

	// Product MCP bridge
	productMCP, err := mcp.StartBridgeServer([]llm.ToolDefinition{
		{
			Name:        "get_order",
			Description: "Fetch order details",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
		},
	}, func(_ context.Context, _ string, _ json.RawMessage) (string, error) {
		return `{"id":"ORD-7","amount":9000,"status":"rejected"}`, nil
	})
	if err != nil {
		t.Fatalf("StartBridgeServer: %v", err)
	}
	defer productMCP.Close()

	// Mock LLM
	turn := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "mock-model",
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "call_1",
							"type": "function",
							"function": map[string]any{
								"name":      "mcp__orders_mcp__get_order",
								"arguments": `{"id":"ORD-7"}`,
							},
						}},
					},
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "mock-model",
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": "Заказ ORD-7 на сумму 9000 отклонён, так как превышает MaxAmount=5000.",
				},
			}},
		})
	}))
	defer mockLLM.Close()

	box, err := crypto.NewBox("", dir)
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}
	store, err := storage.Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := NewServer(store, repo.NewManager(filepath.Join(dir, "repos")), nil, logger, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx := context.Background()
	g, _ := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{Name: "G", BaseURL: "http://127.0.0.1:1", AuthType: model.GrafanaAuthToken, APIToken: "t"})
	l, _ := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name:         "Mock",
		ProviderType: model.LLMProviderOpenAICompat,
		BaseURL:      mockLLM.URL,
		Model:        "mock-model",
		APIKey:       "k",
		UseTools:     true,
	})

	// 1. Create MCP server via API
	mcpPayload, _ := json.Marshal(map[string]any{
		"name":      "Orders MCP",
		"transport": "http",
		"url":       productMCP.URL,
		"headers":   map[string]string{"Authorization": "Bearer " + productMCP.Token},
		"enabled":   true,
	})
	resp, err := http.Post(ts.URL+"/api/mcp-servers", "application/json", bytes.NewReader(mcpPayload))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/mcp-servers failed: status=%v err=%v", resp.StatusCode, err)
	}
	var createdMCP model.MCPServer
	_ = json.NewDecoder(resp.Body).Decode(&createdMCP)
	resp.Body.Close()

	// 2. Test saved MCP server (discovers & caches tools)
	resp, err = http.Post(ts.URL+"/api/mcp-servers/"+createdMCP.ID+"/test", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/mcp-servers/{id}/test failed: err=%v", err)
	}
	var testRes struct {
		OK         bool                `json:"ok"`
		TotalCount int                 `json:"total_count"`
		Tools      []model.MCPToolInfo `json:"tools"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&testRes)
	resp.Body.Close()
	if !testRes.OK || testRes.TotalCount != 1 || testRes.Tools[0].Name != "get_order" {
		t.Fatalf("unexpected MCP test result: %+v", testRes)
	}

	// 3. Create project bound to MCP server
	proj, err := store.CreateProject(ctx, model.Project{
		Name:                "orders-svc",
		GrafanaConnectionID: g.ID,
		LokiDatasourceUID:   "loki",
		LogQLQuery:          `{app="orders"}`,
		GitLabRepoURL:       repoDir,
		LLMProfileID:        l.ID,
		MCPServerIDs:        []string{createdMCP.ID},
		Enabled:             true,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// 4. Create chat session
	sessPayload, _ := json.Marshal(map[string]any{"project_id": proj.ID, "llm_profile_id": l.ID})
	resp, err = http.Post(ts.URL+"/api/chat/sessions", "application/json", bytes.NewReader(sessPayload))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/chat/sessions failed: status=%v err=%v", resp.StatusCode, err)
	}
	var createdSess model.ChatSessionDetail
	_ = json.NewDecoder(resp.Body).Decode(&createdSess)
	resp.Body.Close()

	// 5. Send message
	msgPayload, _ := json.Marshal(map[string]any{"content": "Почему заказ ORD-7 отклонён?"})
	resp, err = http.Post(ts.URL+"/api/chat/sessions/"+createdSess.ID+"/messages", "application/json", bytes.NewReader(msgPayload))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/chat/sessions/{id}/messages failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// 6. Poll until idle
	deadline := time.Now().Add(5 * time.Second)
	var finalDetail model.ChatSessionDetail
	for time.Now().Before(deadline) {
		r, err := http.Get(ts.URL + "/api/chat/sessions/" + createdSess.ID)
		if err != nil {
			t.Fatalf("GET session: %v", err)
		}
		_ = json.NewDecoder(r.Body).Decode(&finalDetail)
		r.Body.Close()
		if finalDetail.Status != "running" && len(finalDetail.Messages) >= 2 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}

	if finalDetail.Status != "idle" {
		t.Fatalf("expected session status=idle, got %q (last_error=%q)", finalDetail.Status, finalDetail.LastError)
	}
	if len(finalDetail.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(finalDetail.Messages))
	}
	assistant := finalDetail.Messages[1]
	if !strings.Contains(assistant.Content, "ORD-7") || !strings.Contains(assistant.Content, "9000") {
		t.Fatalf("unexpected assistant answer: %q", assistant.Content)
	}
	if len(assistant.Steps) != 1 || !strings.Contains(assistant.Steps[0].Tool, "get_order") {
		t.Fatalf("expected MCP tool step, got %+v", assistant.Steps)
	}
}
