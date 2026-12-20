package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/llm"
)

// ToolExecutor executes a named tool with raw JSON arguments and returns text output.
type ToolExecutor func(ctx context.Context, name string, args json.RawMessage) (string, error)

// BridgeServer is an ephemeral loopback Streamable HTTP MCP server used to expose
// LogSentinel's unified investigation tools (Loki, Jaeger, Prometheus, Code, and
// filtered product MCP tools) to local CLI agents (Cursor CLI and Codex CLI).
type BridgeServer struct {
	URL   string
	Token string

	srv      *http.Server
	listener net.Listener
	tools    []llm.ToolDefinition
	execute  ToolExecutor
}

func StartBridgeServer(tools []llm.ToolDefinition, execute ToolExecutor) (*BridgeServer, error) {
	tokenBytes := make([]byte, 24)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(tokenBytes)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen local mcp bridge: %w", err)
	}

	b := &BridgeServer{
		URL:      "http://" + ln.Addr().String() + "/mcp",
		Token:    token,
		listener: ln,
		tools:    tools,
		execute:  execute,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", b.handleMCP)
	b.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = b.srv.Serve(ln)
	}()
	return b, nil
}

func (b *BridgeServer) Close() error {
	if b == nil || b.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return b.srv.Shutdown(ctx)
}

func (b *BridgeServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	want := "Bearer " + b.Token
	if subtle.ConstantTimeCompare([]byte(auth), []byte(want)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if r.Method == http.MethodGet || r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		b.writeRPC(w, nil, nil, &rpcError{Code: -32700, Message: "parse error: " + err.Error()})
		return
	}

	// Notification (no ID)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		b.writeRPC(w, req.ID, map[string]any{
			"protocolVersion": protocolVersionLatest,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "logsentinel-investigation",
				"version": "1.0.0",
			},
		}, nil)
	case "ping":
		b.writeRPC(w, req.ID, map[string]any{}, nil)
	case "tools/list":
		out := make([]map[string]any, 0, len(b.tools))
		for _, t := range b.tools {
			schema := normalizeSchema(t.Parameters)
			out = append(out, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": schema,
			})
		}
		b.writeRPC(w, req.ID, map[string]any{"tools": out}, nil)
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			b.writeRPC(w, req.ID, nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()})
			return
		}
		if len(params.Arguments) == 0 {
			params.Arguments = json.RawMessage(`{}`)
		}
		text, err := b.execute(r.Context(), params.Name, params.Arguments)
		if err != nil {
			b.writeRPC(w, req.ID, map[string]any{
				"content": []map[string]any{{"type": "text", "text": "Error: " + err.Error()}},
				"isError": true,
			}, nil)
			return
		}
		b.writeRPC(w, req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": false,
		}, nil)
	default:
		b.writeRPC(w, req.ID, nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method})
	}
}

func (b *BridgeServer) writeRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *rpcError) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
	}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}
