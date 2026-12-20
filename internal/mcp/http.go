package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// httpTransport speaks MCP Streamable HTTP (2025-03-26) and automatically falls
// back to Legacy HTTP+SSE (2024-11-05) when the server exposes an SSE endpoint.
type httpTransport struct {
	baseURL    string
	headers    map[string]string
	httpClient *http.Client
	sseClient  *http.Client

	nextID atomic.Int64

	mu        sync.Mutex
	sessionID string
	legacy    *legacySSE
}

func newHTTPTransport(rawURL string, headers map[string]string, timeout time.Duration) (*httpTransport, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("mcp http url is required")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid mcp http url: %q", rawURL)
	}
	hdrs := make(map[string]string, len(headers))
	for k, v := range headers {
		if strings.TrimSpace(k) != "" {
			hdrs[k] = v
		}
	}
	return &httpTransport{
		baseURL:    rawURL,
		headers:    hdrs,
		httpClient: &http.Client{Timeout: timeout},
		sseClient:  &http.Client{}, // long-lived SSE stream; controlled by cancel context
	}, nil
}

func (t *httpTransport) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	t.mu.Lock()
	legacy := t.legacy
	t.mu.Unlock()
	if legacy != nil {
		return legacy.Call(ctx, method, params)
	}

	// If URL explicitly ends with /sse, prefer legacy SSE directly on first call.
	if method == "initialize" && strings.HasSuffix(strings.ToLower(strings.TrimRight(t.baseURL, "/")), "/sse") {
		if l, err := t.openLegacySSE(ctx); err == nil {
			return l.Call(ctx, method, params)
		}
	}

	id := t.nextID.Add(1)
	res, status, err := t.postStreamable(ctx, rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}, true)
	if err != nil {
		// On initial handshake, fall back to Legacy HTTP+SSE if server rejects POST.
		if method == "initialize" && (status == http.StatusMethodNotAllowed || status == http.StatusNotFound) {
			if l, sseErr := t.openLegacySSE(ctx); sseErr == nil {
				return l.Call(ctx, method, params)
			}
		}
		return nil, err
	}
	return res, nil
}

func (t *httpTransport) Notify(ctx context.Context, method string, params any) error {
	t.mu.Lock()
	legacy := t.legacy
	t.mu.Unlock()
	if legacy != nil {
		return legacy.Notify(ctx, method, params)
	}
	_, _, err := t.postStreamable(ctx, rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}, false)
	return err
}

func (t *httpTransport) Close() error {
	t.mu.Lock()
	legacy := t.legacy
	t.legacy = nil
	t.mu.Unlock()
	if legacy != nil {
		return legacy.Close()
	}
	return nil
}

func (t *httpTransport) postStreamable(ctx context.Context, reqBody rpcRequest, expectResult bool) (json.RawMessage, int, error) {
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	t.applyHeaders(req)

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		if !expectResult {
			return nil, resp.StatusCode, nil
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return nil, resp.StatusCode, fmt.Errorf("mcp http %d: %s", resp.StatusCode, msg)
	}
	if !expectResult {
		return nil, resp.StatusCode, nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		rpcResp, err := parseRPCFromSSE(body, reqBody.ID)
		if err != nil {
			return nil, resp.StatusCode, err
		}
		if rpcResp.Error != nil {
			return nil, resp.StatusCode, rpcResp.Error
		}
		return rpcResp.Result, resp.StatusCode, nil
	}

	var rpcResp rpcResponse
	if err := json.Unmarshal(bytes.TrimSpace(body), &rpcResp); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode mcp json response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, resp.StatusCode, rpcResp.Error
	}
	return rpcResp.Result, resp.StatusCode, nil
}

func (t *httpTransport) applyHeaders(req *http.Request) {
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.mu.Lock()
	sid := t.sessionID
	t.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
}

func parseRPCFromSSE(body []byte, wantID any) (rpcResponse, error) {
	wantKey := ""
	if wantID != nil {
		rawID, _ := json.Marshal(wantID)
		wantKey, _ = parseIDKey(rawID)
	}
	var lastResp *rpcResponse
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 16<<20)
	var dataLines []string
	flush := func() (*rpcResponse, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = nil
		if payload == "" || payload[0] != '{' {
			return nil, false
		}
		var r rpcResponse
		if json.Unmarshal([]byte(payload), &r) != nil {
			return nil, false
		}
		if key, ok := parseIDKey(r.ID); ok {
			cp := r
			lastResp = &cp
			if wantKey == "" || key == wantKey {
				return &cp, true
			}
		}
		return nil, false
	}
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			if found, ok := flush(); ok {
				return *found, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if found, ok := flush(); ok {
		return *found, nil
	}
	if lastResp != nil {
		return *lastResp, nil
	}
	return rpcResponse{}, fmt.Errorf("no json-rpc response found in mcp sse stream")
}

// --- Legacy HTTP+SSE transport (MCP 2024-11-05) ---

type legacySSE struct {
	parent   *httpTransport
	endpoint string
	cancel   context.CancelFunc
	respBody io.ReadCloser

	mu      sync.Mutex
	pending map[string]chan rpcResponse
	closed  bool
}

func (t *httpTransport) openLegacySSE(ctx context.Context) (*legacySSE, error) {
	sseCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, t.baseURL, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	t.applyHeaders(req)

	resp, err := t.sseClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("mcp sse connect %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	l := &legacySSE{
		parent:   t,
		cancel:   cancel,
		respBody: resp.Body,
		pending:  make(map[string]chan rpcResponse),
	}

	endpointCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go l.readLoop(resp.Body, endpointCh, errCh)

	select {
	case ep := <-endpointCh:
		resolved, err := resolveURL(t.baseURL, ep)
		if err != nil {
			_ = l.Close()
			return nil, err
		}
		l.endpoint = resolved
		t.mu.Lock()
		t.legacy = l
		t.mu.Unlock()
		return l, nil
	case err := <-errCh:
		_ = l.Close()
		return nil, err
	case <-ctx.Done():
		_ = l.Close()
		return nil, ctx.Err()
	}
}

func (l *legacySSE) readLoop(body io.Reader, endpointCh chan<- string, errCh chan<- error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 16<<20)
	var eventName string
	var dataLines []string
	sentEndpoint := false

	dispatch := func() {
		if len(dataLines) == 0 {
			eventName = ""
			return
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		ev := strings.TrimSpace(eventName)
		eventName = ""
		dataLines = nil

		if ev == "endpoint" && !sentEndpoint && payload != "" {
			sentEndpoint = true
			endpointCh <- payload
			return
		}
		if payload != "" && payload[0] == '{' {
			var r rpcResponse
			if json.Unmarshal([]byte(payload), &r) == nil {
				if key, ok := parseIDKey(r.ID); ok {
					l.deliver(key, r)
				}
			}
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	dispatch()

	if !sentEndpoint {
		errCh <- fmt.Errorf("mcp sse stream closed before sending endpoint event")
	}
	l.mu.Lock()
	l.closed = true
	for k, ch := range l.pending {
		close(ch)
		delete(l.pending, k)
	}
	l.mu.Unlock()
}

func (l *legacySSE) deliver(key string, r rpcResponse) {
	l.mu.Lock()
	ch, ok := l.pending[key]
	if ok {
		delete(l.pending, key)
	}
	l.mu.Unlock()
	if ok {
		ch <- r
		close(ch)
	}
}

func (l *legacySSE) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := l.parent.nextID.Add(1)
	key := "n:" + strconv.FormatInt(id, 10)
	ch := make(chan rpcResponse, 1)

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, errTransportClosed
	}
	l.pending[key] = ch
	l.mu.Unlock()

	raw, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		l.removePending(key)
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.endpoint, bytes.NewReader(raw))
	if err != nil {
		l.removePending(key)
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	l.parent.applyHeaders(req)

	resp, err := l.parent.httpClient.Do(req)
	if err != nil {
		l.removePending(key)
		return nil, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		l.removePending(key)
		return nil, fmt.Errorf("mcp sse post %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// Some servers also return JSON-RPC directly in POST response body.
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var direct rpcResponse
		if json.Unmarshal(trimmed, &direct) == nil && (len(direct.Result) > 0 || direct.Error != nil) {
			l.removePending(key)
			if direct.Error != nil {
				return nil, direct.Error
			}
			return direct.Result, nil
		}
	}

	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errTransportClosed
		}
		if r.Error != nil {
			return nil, r.Error
		}
		return r.Result, nil
	case <-ctx.Done():
		l.removePending(key)
		return nil, ctx.Err()
	}
}

func (l *legacySSE) Notify(ctx context.Context, method string, params any) error {
	raw, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	l.parent.applyHeaders(req)
	resp, err := l.parent.httpClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (l *legacySSE) removePending(key string) {
	l.mu.Lock()
	delete(l.pending, key)
	l.mu.Unlock()
}

func (l *legacySSE) Close() error {
	l.cancel()
	if l.respBody != nil {
		return l.respBody.Close()
	}
	return nil
}

func resolveURL(base, rel string) (string, error) {
	bu, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	ru, err := url.Parse(strings.TrimSpace(rel))
	if err != nil {
		return "", err
	}
	return bu.ResolveReference(ru).String(), nil
}
