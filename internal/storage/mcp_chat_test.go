package storage

import (
	"context"
	"path/filepath"
	"testing"

	"logsentinel/internal/crypto"
	"logsentinel/internal/model"
)

func TestMCPServersAndChatSessions(t *testing.T) {
	dir := t.TempDir()
	box, err := crypto.NewBox("", dir)
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}
	store, err := Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()

	// Create HTTP MCP server with encrypted headers.
	srv, err := store.CreateMCPServer(ctx, model.MCPServer{
		Name:          "Billing MCP",
		Description:   "Product billing data",
		Transport:     model.MCPTransportHTTP,
		URL:           "https://mcp.example.com/billing",
		Headers:       map[string]string{"Authorization": "Bearer secret-123", "X-Org": "acme"},
		ToolPolicy:    model.MCPToolPolicyAllExceptDisabled,
		DisabledTools: []string{"refund_payment"},
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	if !srv.HasHeaders || len(srv.Headers) != 0 || len(srv.HeaderKeys) != 2 {
		t.Fatalf("expected masked headers in response, got %+v", srv)
	}

	// Verify decryption when includeSecrets=true.
	withSecrets, err := store.GetMCPServer(ctx, srv.ID, true)
	if err != nil {
		t.Fatalf("GetMCPServer(true): %v", err)
	}
	if withSecrets.Headers["Authorization"] != "Bearer secret-123" {
		t.Fatalf("unexpected decrypted header: %+v", withSecrets.Headers)
	}

	// Partial update preserving existing secret when empty string is sent for existing key.
	srv.Headers = map[string]string{"Authorization": "", "X-Org": "acme-2"}
	srv.DisabledTools = []string{"refund_payment", "cancel_sub"}
	if _, err := store.UpdateMCPServer(ctx, srv); err != nil {
		t.Fatalf("UpdateMCPServer: %v", err)
	}
	afterUpdate, err := store.GetMCPServer(ctx, srv.ID, true)
	if err != nil {
		t.Fatalf("GetMCPServer after update: %v", err)
	}
	if afterUpdate.Headers["Authorization"] != "Bearer secret-123" || afterUpdate.Headers["X-Org"] != "acme-2" {
		t.Fatalf("expected preserved Authorization and updated X-Org, got %+v", afterUpdate.Headers)
	}

	// Bind MCP server to a project.
	g, err := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{Name: "G", BaseURL: "http://grafana", AuthType: model.GrafanaAuthToken, APIToken: "tok"})
	if err != nil {
		t.Fatalf("CreateGrafanaConnection: %v", err)
	}
	l, err := store.CreateLLMProfile(ctx, model.LLMProfile{Name: "L", ProviderType: model.LLMProviderOpenAICompat, BaseURL: "http://llm/v1", Model: "gpt-4o"})
	if err != nil {
		t.Fatalf("CreateLLMProfile: %v", err)
	}
	p, err := store.CreateProject(ctx, model.Project{
		Name:                "billing-api",
		GrafanaConnectionID: g.ID,
		LokiDatasourceUID:   "loki",
		LogQLQuery:          `{app="billing"}`,
		GitLabRepoURL:       dir,
		LLMProfileID:        l.ID,
		MCPServerIDs:        []string{srv.ID},
		Enabled:             true,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	gotProj, err := store.GetProject(ctx, p.ID, false)
	if err != nil || len(gotProj.MCPServerIDs) != 1 || gotProj.MCPServerIDs[0] != srv.ID {
		t.Fatalf("expected project mcp_server_ids=[%s], got %+v err=%v", srv.ID, gotProj.MCPServerIDs, err)
	}

	// Chat session & messages CRUD.
	sess, err := store.CreateChatSession(ctx, model.ChatSession{
		ProjectID:    p.ID,
		LLMProfileID: l.ID,
		Title:        "Почему не прошёл платёж",
	})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	if _, err := store.AppendChatMessage(ctx, model.ChatMessage{
		SessionID: sess.ID,
		Role:      "user",
		Content:   "Проверь заказ ORD-100",
	}); err != nil {
		t.Fatalf("AppendChatMessage user: %v", err)
	}
	if _, err := store.AppendChatMessage(ctx, model.ChatMessage{
		SessionID: sess.ID,
		Role:      "assistant",
		Content:   "Заказ отклонён по лимиту",
		Steps:     []model.AgentStep{{Tool: "mcp:Billing MCP/get_order", Input: `{"id":"ORD-100"}`, OutputPreview: `status=declined`}},
		ModelUsed: "gpt-4o",
	}); err != nil {
		t.Fatalf("AppendChatMessage assistant: %v", err)
	}

	detail, err := store.GetChatSessionDetail(ctx, sess.ID)
	if err != nil {
		t.Fatalf("GetChatSessionDetail: %v", err)
	}
	if detail.MessageCount != 2 || len(detail.Messages) != 2 || len(detail.Messages[1].Steps) != 1 {
		t.Fatalf("unexpected chat detail: %+v", detail)
	}

	// Deleting MCP server cleanly detaches it from projects.
	if err := store.DeleteMCPServer(ctx, srv.ID); err != nil {
		t.Fatalf("DeleteMCPServer: %v", err)
	}
	gotProj2, err := store.GetProject(ctx, p.ID, false)
	if err != nil || len(gotProj2.MCPServerIDs) != 0 {
		t.Fatalf("expected detached mcp_server_ids, got %+v err=%v", gotProj2.MCPServerIDs, err)
	}
}
