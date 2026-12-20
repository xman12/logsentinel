package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"logsentinel/internal/model"
)

const (
	protocolVersionLatest = "2025-03-26"
	protocolVersionLegacy = "2024-11-05"
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("mcp rpc error (%d): %s", e.Code, e.Message)
}

type transport interface {
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Notify(ctx context.Context, method string, params any) error
	Close() error
}

// Client is an active connection to a single MCP server.
type Client struct {
	server    model.MCPServer
	transport transport
	timeout   time.Duration
}

// Connect opens a transport to srv and completes the MCP initialize handshake.
func Connect(ctx context.Context, srv model.MCPServer) (*Client, error) {
	timeoutSec := srv.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	timeout := time.Duration(timeoutSec) * time.Second

	var (
		tr  transport
		err error
	)
	switch srv.Transport {
	case model.MCPTransportStdio:
		tr, err = newStdioTransport(srv.Command, srv.Args, srv.Env)
	case model.MCPTransportHTTP, "":
		tr, err = newHTTPTransport(srv.URL, srv.Headers, timeout)
	default:
		return nil, fmt.Errorf("unsupported mcp transport: %s", srv.Transport)
	}
	if err != nil {
		return nil, err
	}

	c := &Client{
		server:    srv,
		transport: tr,
		timeout:   timeout,
	}

	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := c.initialize(initCtx); err != nil {
		_ = tr.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": protocolVersionLatest,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "logsentinel",
			"version": "1.0.0",
		},
	}
	_, err := c.transport.Call(ctx, "initialize", params)
	if err != nil {
		// Retry once with 2024-11-05 if server rejects newer protocolVersion.
		params["protocolVersion"] = protocolVersionLegacy
		if _, err2 := c.transport.Call(ctx, "initialize", params); err2 != nil {
			return fmt.Errorf("mcp initialize failed: %w", err)
		}
	}
	// Best-effort initialized notification (some servers return 202/204 or ignore).
	_ = c.transport.Notify(ctx, "notifications/initialized", map[string]any{})
	return nil
}

func (c *Client) Close() error {
	if c == nil || c.transport == nil {
		return nil
	}
	return c.transport.Close()
}

type listToolsResult struct {
	Tools []struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"inputSchema"`
		Annotations *struct {
			ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
			DestructiveHint *bool `json:"destructiveHint,omitempty"`
		} `json:"annotations,omitempty"`
	} `json:"tools"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// ListTools fetches all tools exposed by the server (handling cursor pagination).
func (c *Client) ListTools(ctx context.Context) ([]model.MCPToolInfo, error) {
	out := make([]model.MCPToolInfo, 0)
	cursor := ""
	for page := 0; page < 20; page++ {
		callCtx, cancel := context.WithTimeout(ctx, c.timeout)
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		} else {
			params = map[string]any{}
		}
		raw, err := c.transport.Call(callCtx, "tools/list", params)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("mcp tools/list: %w", err)
		}
		var res listToolsResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("decode mcp tools/list: %w", err)
		}
		for _, t := range res.Tools {
			if strings.TrimSpace(t.Name) == "" {
				continue
			}
			info := model.MCPToolInfo{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: normalizeSchema(t.InputSchema),
			}
			if t.Annotations != nil {
				info.ReadOnlyHint = t.Annotations.ReadOnlyHint
				info.DestructiveHint = t.Annotations.DestructiveHint
			}
			out = append(out, info)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return out, nil
}

type callToolResult struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		MimeType string `json:"mimeType,omitempty"`
		Resource *struct {
			URI      string `json:"uri,omitempty"`
			Text     string `json:"text,omitempty"`
			MimeType string `json:"mimeType,omitempty"`
		} `json:"resource,omitempty"`
	} `json:"content"`
	StructuredContent any  `json:"structuredContent,omitempty"`
	IsError           bool `json:"isError,omitempty"`
}

// CallTool invokes a tool on the MCP server after enforcing the server's tool policy.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (string, bool, error) {
	if !IsToolAllowed(c.server, name) {
		return "", true, fmt.Errorf("mcp tool %q is disabled in settings for server %q", name, c.server.Name)
	}
	if args == nil {
		args = map[string]any{}
	}
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	raw, err := c.transport.Call(callCtx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return "", true, fmt.Errorf("mcp tools/call %s: %w", name, err)
	}
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		// Fallback to raw JSON text if a server returns non-standard shape.
		return strings.TrimSpace(string(raw)), false, nil
	}

	parts := make([]string, 0, len(res.Content)+1)
	for _, block := range res.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		case "resource":
			if block.Resource != nil {
				if block.Resource.Text != "" {
					parts = append(parts, block.Resource.Text)
				} else if block.Resource.URI != "" {
					parts = append(parts, "[resource: "+block.Resource.URI+"]")
				}
			}
		default:
			if block.Text != "" {
				parts = append(parts, block.Text)
			} else if block.Type != "" {
				parts = append(parts, fmt.Sprintf("[%s content]", block.Type))
			}
		}
	}
	if res.StructuredContent != nil && len(parts) == 0 {
		if b, err := json.MarshalIndent(res.StructuredContent, "", "  "); err == nil {
			parts = append(parts, string(b))
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		text = "(empty response)"
	}
	return text, res.IsError, nil
}

// IsToolAllowed checks whether toolName is permitted by srv's tool policy.
func IsToolAllowed(srv model.MCPServer, toolName string) bool {
	toolName = strings.TrimSpace(toolName)
	if toolName == "" {
		return false
	}
	if srv.ToolPolicy == model.MCPToolPolicyAllowlist {
		for _, allowed := range srv.AllowedTools {
			if allowed == toolName {
				return true
			}
		}
		return false
	}
	for _, disabled := range srv.DisabledTools {
		if disabled == toolName {
			return false
		}
	}
	return true
}

// FilterTools returns only the tools permitted by srv's tool policy.
func FilterTools(srv model.MCPServer, tools []model.MCPToolInfo) []model.MCPToolInfo {
	out := make([]model.MCPToolInfo, 0, len(tools))
	for _, t := range tools {
		if IsToolAllowed(srv, t.Name) {
			out = append(out, t)
		}
	}
	return out
}

func normalizeSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}
	out := make(map[string]any, len(schema)+1)
	for k, v := range schema {
		out[k] = v
	}
	if _, ok := out["type"]; !ok {
		out["type"] = "object"
	}
	if out["type"] == "object" {
		if _, ok := out["properties"]; !ok {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func parseIDKey(raw json.RawMessage) (string, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return "", false
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return "s:" + str, true
	}
	var num json.Number
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if dec.Decode(&num) == nil {
		return "n:" + num.String(), true
	}
	return s, true
}

var errTransportClosed = errors.New("mcp transport closed")
