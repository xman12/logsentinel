package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type stdioTransport struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	nextID atomic.Int64

	mu      sync.Mutex
	pending map[string]chan rpcResponse
	closed  bool
	exitErr error
	stderr  *ringBuffer
}

func newStdioTransport(command string, args []string, extraEnv map[string]string) (*stdioTransport, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("mcp stdio command is required")
	}
	cmd := exec.Command(command, args...)
	env := os.Environ()
	for k, v := range extraEnv {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdio stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("stdio stdout pipe: %w", err)
	}
	stderrBuf := &ringBuffer{max: 4096}
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start mcp stdio %q: %w", command, err)
	}

	t := &stdioTransport{
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[string]chan rpcResponse),
		stderr:  stderrBuf,
	}

	go t.readLoop(stdout)
	return t, nil
}

func (t *stdioTransport) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 && trimmed[0] == '{' {
				var resp rpcResponse
				if json.Unmarshal(trimmed, &resp) == nil {
					if key, ok := parseIDKey(resp.ID); ok {
						t.deliver(key, resp)
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	waitErr := t.cmd.Wait()
	t.mu.Lock()
	t.closed = true
	if waitErr != nil {
		t.exitErr = waitErr
	} else {
		t.exitErr = errTransportClosed
	}
	for id, ch := range t.pending {
		close(ch)
		delete(t.pending, id)
	}
	t.mu.Unlock()
}

func (t *stdioTransport) deliver(key string, resp rpcResponse) {
	t.mu.Lock()
	ch, ok := t.pending[key]
	if ok {
		delete(t.pending, key)
	}
	t.mu.Unlock()
	if ok {
		ch <- resp
		close(ch)
	}
}

func (t *stdioTransport) writeJSON(payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_, err = t.stdin.Write(raw)
	return err
}

func (t *stdioTransport) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := t.nextID.Add(1)
	key := "n:" + strconv.FormatInt(id, 10)
	ch := make(chan rpcResponse, 1)

	t.mu.Lock()
	if t.closed {
		err := t.closedError()
		t.mu.Unlock()
		return nil, err
	}
	t.pending[key] = ch
	t.mu.Unlock()

	if err := t.writeJSON(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}); err != nil {
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
		return nil, fmt.Errorf("write mcp stdio request: %w", err)
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, t.closedError()
		}
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-ctx.Done():
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (t *stdioTransport) Notify(_ context.Context, method string, params any) error {
	return t.writeJSON(rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}

func (t *stdioTransport) closedError() error {
	stderr := strings.TrimSpace(t.stderr.String())
	if stderr != "" {
		return fmt.Errorf("mcp stdio process exited: %s", stderr)
	}
	if t.exitErr != nil {
		return fmt.Errorf("mcp stdio process exited: %w", t.exitErr)
	}
	return errTransportClosed
}

func (t *stdioTransport) Close() error {
	t.mu.Lock()
	wasClosed := t.closed
	t.closed = true
	t.mu.Unlock()
	_ = t.stdin.Close()
	if !wasClosed && t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	return nil
}

type ringBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf.Write(p)
	if r.buf.Len() > r.max {
		excess := r.buf.Len() - r.max
		_ = r.buf.Next(excess)
	}
	return len(p), nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}
