package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

func TestBridgeServerAndHTTPClient(t *testing.T) {
	tools := []llm.ToolDefinition{
		{
			Name:        "get_order",
			Description: "Look up an order by ID",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"order_id": map[string]any{"type": "string"},
				},
				"required": []string{"order_id"},
			},
		},
		{
			Name:        "delete_order",
			Description: "Delete an order",
			Parameters:  map[string]any{"type": "object"},
		},
	}

	bridge, err := StartBridgeServer(tools, func(_ context.Context, name string, args json.RawMessage) (string, error) {
		var p map[string]any
		_ = json.Unmarshal(args, &p)
		return fmt.Sprintf("called %s with %v", name, p["order_id"]), nil
	})
	if err != nil {
		t.Fatalf("StartBridgeServer: %v", err)
	}
	defer bridge.Close()

	srv := model.MCPServer{
		Name:          "billing",
		Transport:     model.MCPTransportHTTP,
		URL:           bridge.URL,
		Headers:       map[string]string{"Authorization": "Bearer " + bridge.Token},
		ToolPolicy:    model.MCPToolPolicyAllExceptDisabled,
		DisabledTools: []string{"delete_order"},
		TimeoutSec:    10,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Connect(ctx, srv)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	gotTools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(gotTools) != 2 {
		t.Fatalf("expected 2 raw tools, got %d", len(gotTools))
	}

	filtered := FilterTools(srv, gotTools)
	if len(filtered) != 1 || filtered[0].Name != "get_order" {
		t.Fatalf("expected only get_order after filtering, got %+v", filtered)
	}

	res, isErr, err := client.CallTool(ctx, "get_order", map[string]any{"order_id": "ORD-42"})
	if err != nil || isErr {
		t.Fatalf("CallTool get_order failed: res=%q isErr=%v err=%v", res, isErr, err)
	}
	if res != "called get_order with ORD-42" {
		t.Fatalf("unexpected tool result: %q", res)
	}

	// Disabled tool must be blocked even on direct CallTool.
	if _, _, err := client.CallTool(ctx, "delete_order", map[string]any{}); err == nil {
		t.Fatalf("expected error calling disabled tool")
	}
}

func TestLegacySSETransport(t *testing.T) {
	msgCh := make(chan string, 10)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sse":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flusher", 500)
				return
			}
			fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
			flusher.Flush()
			for {
				select {
				case payload := <-msgCh:
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
					flusher.Flush()
				case <-r.Context().Done():
					return
				}
			}
		case "/messages":
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusAccepted)
			if len(req.ID) == 0 {
				return
			}
			var result any
			switch req.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}}
			case "tools/list":
				result = map[string]any{"tools": []map[string]any{{"name": "ping_tool", "description": "Ping"}}}
			case "tools/call":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}}
			}
			raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			msgCh <- string(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	srv := model.MCPServer{
		Name:       "legacy-sse",
		Transport:  model.MCPTransportHTTP,
		URL:        ts.URL + "/sse",
		TimeoutSec: 5,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Connect(ctx, srv)
	if err != nil {
		t.Fatalf("Connect legacy SSE: %v", err)
	}
	defer client.Close()

	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "ping_tool" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	out, isErr, err := client.CallTool(ctx, "ping_tool", nil)
	if err != nil || isErr || out != "pong" {
		t.Fatalf("CallTool: out=%q isErr=%v err=%v", out, isErr, err)
	}
}

func TestStdioTransport(t *testing.T) {
	if os.Getenv("MCP_STDIO_HELPER") == "1" {
		runStdioMockServer()
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	srv := model.MCPServer{
		Name:       "mock-stdio",
		Transport:  model.MCPTransportStdio,
		Command:    exe,
		Args:       []string{"-test.run=^TestStdioTransport$"},
		Env:        map[string]string{"MCP_STDIO_HELPER": "1", "MCP_GREETING": "hello-product"},
		TimeoutSec: 10,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := Connect(ctx, srv)
	if err != nil {
		t.Fatalf("Connect stdio: %v", err)
	}
	defer client.Close()

	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools stdio: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "lookup_user" {
		t.Fatalf("unexpected stdio tools: %+v", tools)
	}
	out, isErr, err := client.CallTool(ctx, "lookup_user", map[string]any{"user_id": "u-7"})
	if err != nil || isErr {
		t.Fatalf("CallTool stdio failed: out=%q isErr=%v err=%v", out, isErr, err)
	}
	if !strings.Contains(out, "hello-product") || !strings.Contains(out, "u-7") {
		t.Fatalf("unexpected stdio result: %q", out)
	}
}

func runStdioMockServer() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil || len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": protocolVersionLatest, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{{
					"name":        "lookup_user",
					"description": "Lookup user",
					"inputSchema": map[string]any{"type": "object"},
				}},
			}
		case "tools/call":
			uid := fmt.Sprint(req.Params.Arguments["user_id"])
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": os.Getenv("MCP_GREETING") + ":" + uid}},
			}
		}
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		_, _ = fmt.Fprintln(os.Stdout, string(raw))
	}
}

func TestToolPolicyAllowlist(t *testing.T) {
	srv := model.MCPServer{
		ToolPolicy:   model.MCPToolPolicyAllowlist,
		AllowedTools: []string{"read_a"},
	}
	tools := []model.MCPToolInfo{{Name: "read_a"}, {Name: "write_b"}}
	filtered := FilterTools(srv, tools)
	if len(filtered) != 1 || filtered[0].Name != "read_a" {
		t.Fatalf("expected only read_a, got %+v", filtered)
	}
	if !IsToolAllowed(srv, "read_a") || IsToolAllowed(srv, "write_b") {
		t.Fatalf("IsToolAllowed mismatch")
	}
}
