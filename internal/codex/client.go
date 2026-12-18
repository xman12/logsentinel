package codex

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	if _, err := exec.LookPath(c.Bin); err != nil {
		c.mu.Unlock()
		return LoginStatus{}, fmt.Errorf("команда %q не найдена. Установите Codex CLI или задайте LOGSENTINEL_CODEX_BIN", c.Bin)
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	cmd := exec.CommandContext(runCtx, c.Bin, "login", "--device-auth")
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
	cmd := exec.CommandContext(ctx, c.Bin, "logout")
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
	return c.exec(ctx, dir, modelName, prompt, "workspace-write", onStep)
}

func (c *Client) exec(ctx context.Context, dir, modelName, prompt, sandbox string, onStep func([]model.AgentStep)) (Result, error) {
	if _, err := exec.LookPath(c.Bin); err != nil {
		return Result{}, fmt.Errorf("команда %q не найдена. Установите Codex CLI или задайте LOGSENTINEL_CODEX_BIN", c.Bin)
	}
	args := []string{
		"exec", "--json", "--ephemeral", "--skip-git-repo-check",
		"--sandbox", sandbox, "--color", "never",
		"--cd", dir,
	}
	if strings.TrimSpace(modelName) != "" {
		args = append(args, "--model", strings.TrimSpace(modelName))
	}
	args = append(args, "-")
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	cmd.Dir = dir
	cmd.Env = c.env()
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	summary, steps, usage, failure := ParseExecJSONL(stdout.String() + "\n" + stderr.String())
	if onStep != nil && len(steps) > 0 {
		onStep(steps)
	}
	if failure != "" {
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("%s", failure)
	}
	if err != nil {
		tail := strings.TrimSpace(stderr.String())
		if tail == "" {
			tail = err.Error()
		}
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("codex exec: %s", clip(tail, 500))
	}
	return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, nil
}

func (c *Client) loginStatus(ctx context.Context) LoginStatus {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := exec.LookPath(c.Bin); err != nil {
		return LoginStatus{Error: fmt.Sprintf("команда %q не найдена", c.Bin)}
	}
	cmd := exec.CommandContext(ctx, c.Bin, "login", "status")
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
