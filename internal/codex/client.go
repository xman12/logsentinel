package codex

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

// LoginStatus is the device-login state shown in the UI. It never includes tokens.
type LoginStatus struct {
	LoggedIn        bool   `json:"logged_in"`
	Pending         bool   `json:"pending"`
	VerificationURL string `json:"verification_url,omitempty"`
	UserCode        string `json:"user_code,omitempty"`
	Detail          string `json:"detail,omitempty"`
	Error           string `json:"error,omitempty"`
}

// Result is one Codex exec run.
type Result struct {
	Summary string
	Steps   []model.AgentStep
	Usage   llm.Usage
	Calls   int
}

// Client talks to a local Codex CLI. Credentials stay in Home (CODEX_HOME).
type Client struct {
	Bin  string
	Home string

	mu    sync.Mutex
	login *loginRun
}

func New(bin, home string) *Client {
	if strings.TrimSpace(bin) == "" {
		bin = "codex"
	}
	return &Client{Bin: bin, Home: home}
}

func (c *Client) Status(ctx context.Context) LoginStatus {
	c.mu.Lock()
	run := c.login
	c.mu.Unlock()
	if run != nil && !run.finished() {
		return run.snapshot()
	}
	return c.loginStatus(ctx)
}

func (c *Client) resolveBin() (string, error) {
	if path, err := exec.LookPath(c.Bin); err == nil {
		return path, nil
	}
	if !strings.Contains(c.Bin, "/") {
		home, _ := os.UserHomeDir()
		dirs := []string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			"/opt/homebrew/bin",
			"/usr/local/bin",
		}
		for _, dir := range dirs {
			if dir == "" || strings.HasPrefix(dir, "/.") {
				continue
			}
			cand := filepath.Join(dir, c.Bin)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return cand, nil
			}
		}
	}
	return "", fmt.Errorf("команда %q не найдена. Установите Codex CLI (`npm i -g @openai/codex`) в окружении, где запущен LogSentinel (если сервис в Docker — запустите локально или добавьте CLI в образ), или задайте LOGSENTINEL_CODEX_BIN", c.Bin)
}

// Begin starts `codex login --device-auth` and waits until the link and code appear.
func (c *Client) Begin(ctx context.Context) (LoginStatus, error) {
	if err := os.MkdirAll(c.Home, 0o700); err != nil {
		return LoginStatus{}, err
	}
	if st := c.loginStatus(ctx); st.LoggedIn {
		return st, nil
	}
	c.mu.Lock()
	if c.login != nil && !c.login.finished() {
		st := c.login.snapshot()
		c.mu.Unlock()
		return st, nil
	}
	binPath, err := c.resolveBin()
	if err != nil {
		c.mu.Unlock()
		return LoginStatus{}, err
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	cmd := exec.CommandContext(runCtx, binPath, "login", "--device-auth")
	cmd.Env = c.env()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		c.mu.Unlock()
		return LoginStatus{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		c.mu.Unlock()
		return LoginStatus{}, err
	}
	run := &loginRun{cancel: cancel, ready: make(chan struct{})}
	c.login = run
	if err := cmd.Start(); err != nil {
		cancel()
		c.login = nil
		c.mu.Unlock()
		return LoginStatus{}, err
	}
	run.cmd = cmd
	c.mu.Unlock()

	go run.consume(stdout)
	go run.consume(stderr)
	go func() {
		err := cmd.Wait()
		run.finish(err)
		cancel()
	}()

	select {
	case <-run.ready:
	case <-time.After(20 * time.Second):
	case <-ctx.Done():
	}
	return run.snapshot(), nil
}

func (c *Client) Logout(ctx context.Context) LoginStatus {
	c.mu.Lock()
	run := c.login
	c.login = nil
	c.mu.Unlock()
	if run != nil {
		run.stop()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	binPath, err := c.resolveBin()
	if err != nil {
		return LoginStatus{Error: err.Error()}
	}
	cmd := exec.CommandContext(ctx, binPath, "logout")
	cmd.Env = c.env()
	out, err := cmd.CombinedOutput()
	st := c.loginStatus(ctx)
	if err != nil && st.Error == "" {
		st.Error = strings.TrimSpace(string(out))
		if st.Error == "" {
			st.Error = err.Error()
		}
	}
	return st
}

// Edit runs Codex in dir with permission to change files. The caller commits.
func (c *Client) Edit(ctx context.Context, dir, modelName, prompt string, onStep func([]model.AgentStep)) (Result, error) {
	return c.exec(ctx, dir, modelName, prompt, "workspace-write", "", "", onStep)
}

// Investigate runs Codex in read-only sandbox mode with an ephemeral MCP bridge
// exposing LogSentinel's tools (product MCP servers, Loki, Jaeger, Prometheus, related repos).
func (c *Client) Investigate(ctx context.Context, dir, modelName, prompt, mcpURL, mcpToken string, onStep func([]model.AgentStep)) (Result, error) {
	if strings.TrimSpace(dir) == "" {
		tmpWork, err := os.MkdirTemp("", "logsentinel-codex-work-*")
		if err != nil {
			return Result{}, err
		}
		defer os.RemoveAll(tmpWork)
		dir = tmpWork
	}
	return c.exec(ctx, dir, modelName, prompt, "read-only", mcpURL, mcpToken, onStep)
}

func (c *Client) exec(ctx context.Context, dir, modelName, prompt, sandbox, mcpURL, mcpToken string, onStep func([]model.AgentStep)) (Result, error) {
	binPath, err := c.resolveBin()
	if err != nil {
		return Result{}, err
	}
	args := []string{
		"exec", "--json", "--ephemeral", "--skip-git-repo-check",
		"--sandbox", sandbox, "--color", "never",
		"--cd", dir,
	}
	if strings.TrimSpace(mcpURL) != "" {
		args = append(args,
			"-c", fmt.Sprintf("mcp_servers.logsentinel.url=%q", mcpURL),
			"-c", `mcp_servers.logsentinel.bearer_token_env_var="LOGSENTINEL_MCP_TOKEN"`,
		)
	}
	if strings.TrimSpace(modelName) != "" {
		args = append(args, "--model", strings.TrimSpace(modelName))
	}
	args = append(args, "-")
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = dir
	env := c.env()
	if strings.TrimSpace(mcpToken) != "" {
		env = append(env, "LOGSENTINEL_MCP_TOKEN="+mcpToken)
	}
	cmd.Env = env
	cmd.Stdin = strings.NewReader(prompt)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("start codex exec: %w", err)
	}

	var allOut strings.Builder
	var liveSteps []model.AgentStep
	sc := bufio.NewScanner(stdoutPipe)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		allOut.WriteString(line)
		allOut.WriteByte('\n')
		if onStep != nil {
			_, stepDelta, _, _ := ParseExecJSONL(line)
			if len(stepDelta) > 0 {
				liveSteps = append(liveSteps, stepDelta...)
				cp := make([]model.AgentStep, len(liveSteps))
				copy(cp, liveSteps)
				onStep(cp)
			}
		}
	}

	waitErr := cmd.Wait()
	summary, steps, usage, failure := ParseExecJSONL(allOut.String() + "\n" + stderr.String())
	if onStep != nil && len(steps) > 0 && len(liveSteps) == 0 {
		onStep(steps)
	}
	if failure != "" {
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("%s", failure)
	}
	if waitErr != nil {
		tail := strings.TrimSpace(stderr.String())
		if tail == "" {
			tail = waitErr.Error()
		}
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("codex exec: %s", clip(tail, 500))
	}
	return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, nil
}

func (c *Client) loginStatus(ctx context.Context) LoginStatus {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	binPath, err := c.resolveBin()
	if err != nil {
		return LoginStatus{Error: err.Error()}
	}
	if strings.TrimSpace(c.Home) != "" {
		_ = os.MkdirAll(c.Home, 0o700)
	}
	cmd := exec.CommandContext(ctx, binPath, "login", "status")
	cmd.Env = c.env()
	out, err := cmd.CombinedOutput()
	detail := safeStatus(string(out))
	if err != nil {
		if detail == "" {
			detail = "Вход не выполнен"
		}
		return LoginStatus{Detail: detail}
	}
	return LoginStatus{LoggedIn: true, Detail: detail}
}

func (c *Client) env() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "CODEX_HOME=") {
			continue
		}
		env = append(env, item)
	}
	env = append(env, "CODEX_HOME="+c.Home, "NO_COLOR=1")
	return env
}

func safeStatus(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "sk-") || len(line) > 180 {
			continue
		}
		return line
	}
	return ""
}

type loginRun struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	ready  chan struct{}

	mu       sync.Mutex
	url      string
	code     string
	errText  string
	buf      strings.Builder
	exited   bool
	signaled bool
}

func (r *loginRun) consume(src io.Reader) {
	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		r.mu.Lock()
		r.buf.WriteString(sc.Text())
		r.buf.WriteByte('\n')
		url, code := ParseDeviceLogin(r.buf.String())
		if url != "" {
			r.url = url
		}
		if code != "" {
			r.code = code
		}
		ready := r.url != "" && r.code != "" && !r.signaled
		if ready {
			r.signaled = true
		}
		r.mu.Unlock()
		if ready {
			close(r.ready)
		}
	}
}

func (r *loginRun) finish(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = true
	if err != nil {
		r.errText = strings.TrimSpace(err.Error())
	}
	if !r.signaled {
		r.signaled = true
		close(r.ready)
	}
}

func (r *loginRun) finished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exited
}

func (r *loginRun) snapshot() LoginStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := LoginStatus{
		Pending:         !r.exited,
		VerificationURL: r.url,
		UserCode:        r.code,
		Error:           r.errText,
	}
	if strings.Contains(r.buf.String(), "Successfully logged in") {
		st.LoggedIn = true
		st.Pending = false
		st.Detail = "Logged in using ChatGPT"
		st.VerificationURL = ""
		st.UserCode = ""
	}
	return st
}

func (r *loginRun) stop() {
	r.mu.Lock()
	cmd := r.cmd
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
