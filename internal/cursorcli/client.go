package cursorcli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

// LoginStatus is the browser-login state shown in the UI. It never includes tokens.
type LoginStatus struct {
	LoggedIn        bool   `json:"logged_in"`
	Pending         bool   `json:"pending"`
	VerificationURL string `json:"verification_url,omitempty"`
	UserCode        string `json:"user_code,omitempty"`
	Detail          string `json:"detail,omitempty"`
	Error           string `json:"error,omitempty"`
}

// Result is one Cursor agent print run.
type Result struct {
	Summary string
	Steps   []model.AgentStep
	Usage   llm.Usage
	Calls   int
}

// Client talks to a local Cursor CLI (`agent`). On macOS the login is the
// keychain session shared with `agent login`. On Linux the session file is
// written under Home.
type Client struct {
	Bin  string
	Home string

	mu    sync.Mutex
	login *loginRun
}

func New(bin, home string) *Client {
	if strings.TrimSpace(bin) == "" {
		bin = "agent"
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

// Begin starts `agent login` and waits until the browser link appears.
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
		return LoginStatus{}, fmt.Errorf("команда %q не найдена. Установите Cursor CLI (`agent`) или задайте LOGSENTINEL_CURSOR_BIN", c.Bin)
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	cmd := c.loginCommand(runCtx)
	cmd.Env = c.env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	case <-time.After(25 * time.Second):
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
	if err != nil && st.LoggedIn {
		st.Error = redact(strings.TrimSpace(string(out)))
		if st.Error == "" {
			st.Error = "Не удалось выйти из Cursor"
		}
	}
	if !st.LoggedIn && st.Detail == "" {
		st.Detail = "Вход не выполнен"
	}
	return st
}

// Edit runs Cursor Agent in dir with permission to change files. The caller commits.
func (c *Client) Edit(ctx context.Context, dir, modelName, prompt string, onStep func([]model.AgentStep)) (Result, error) {
	if _, err := exec.LookPath(c.Bin); err != nil {
		return Result{}, fmt.Errorf("команда %q не найдена. Установите Cursor CLI (`agent`) или задайте LOGSENTINEL_CURSOR_BIN", c.Bin)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	args := []string{
		"-p", "--force", "--sandbox", "disabled",
		"--output-format", "stream-json",
		"--workspace", abs,
		"--approve-mcps",
	}
	if strings.TrimSpace(modelName) != "" {
		args = append(args, "--model", strings.TrimSpace(modelName))
	}
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	cmd.Dir = abs
	cmd.Env = c.env()
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	summary, steps, usage, failure := ParsePrintJSONL(stdout.String() + "\n" + stderr.String())
	if onStep != nil && len(steps) > 0 {
		onStep(steps)
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	if failure != "" {
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("%s", failure)
	}
	if err != nil {
		tail := redact(strings.TrimSpace(stderr.String()))
		if tail == "" {
			tail = err.Error()
		}
		return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, fmt.Errorf("cursor agent: %s", clip(tail, 500))
	}
	return Result{Summary: summary, Steps: steps, Usage: usage, Calls: 1}, nil
}

// loginCommand runs `agent login` on a terminal. A pipe keeps the login link
// inside the CLI buffer until the process exits, so the UI would never show it.
func (c *Client) loginCommand(ctx context.Context) *exec.Cmd {
	if _, err := exec.LookPath("script"); err != nil {
		return exec.CommandContext(ctx, c.Bin, "login")
	}
	if runtime.GOOS == "linux" {
		return exec.CommandContext(ctx, "script", "-q", "-c", strconv.Quote(c.Bin)+" login", "/dev/null")
	}
	return exec.CommandContext(ctx, "script", "-q", "/dev/null", c.Bin, "login")
}

func (c *Client) loginStatus(ctx context.Context) LoginStatus {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := exec.LookPath(c.Bin); err != nil {
		return LoginStatus{Error: fmt.Sprintf("команда %q не найдена", c.Bin)}
	}
	cmd := exec.CommandContext(ctx, c.Bin, "status")
	cmd.Env = c.env()
	out, err := cmd.CombinedOutput()
	st := ParseStatus(string(out))
	if err != nil && st.Error == "" && !st.LoggedIn {
		if st.Detail == "" {
			st.Detail = "Вход не выполнен"
		}
	}
	return st
}

func (c *Client) env() []string {
	env := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		switch {
		case strings.HasPrefix(item, "HOME="),
			strings.HasPrefix(item, "CURSOR_API_KEY="),
			strings.HasPrefix(item, "CURSOR_CONFIG_DIR="),
			strings.HasPrefix(item, "CURSOR_DATA_DIR="),
			strings.HasPrefix(item, "NO_OPEN_BROWSER="):
			continue
		default:
			env = append(env, item)
		}
	}
	configDir := filepath.Join(c.Home, ".cursor")
	env = append(env,
		"HOME="+c.Home,
		"CURSOR_CONFIG_DIR="+configDir,
		"CURSOR_DATA_DIR="+configDir,
		"NO_OPEN_BROWSER=1",
		"NO_COLOR=1",
		"CI=1",
	)
	return env
}

type loginRun struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	ready  chan struct{}

	mu       sync.Mutex
	url      string
	errText  string
	buf      strings.Builder
	exited   bool
	signaled bool
}

func (r *loginRun) consume(src io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			r.mu.Lock()
			r.buf.Write(buf[:n])
			if url := ParseLoginURL(r.buf.String()); url != "" {
				r.url = url
			}
			ready := (r.url != "" || LoggedInText(r.buf.String())) && !r.signaled
			if ready {
				r.signaled = true
			}
			r.mu.Unlock()
			if ready {
				close(r.ready)
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *loginRun) finish(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = true
	if err != nil && !LoggedInText(r.buf.String()) {
		r.errText = clip(redact(err.Error()), 300)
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
	text := r.buf.String()
	st := LoginStatus{
		Pending:         !r.exited && !LoggedInText(text),
		VerificationURL: r.url,
		Error:           r.errText,
	}
	if LoggedInText(text) {
		parsed := ParseStatus(text)
		st.LoggedIn = true
		st.Pending = false
		st.Detail = parsed.Detail
		if st.Detail == "" || st.Detail == "Вход не выполнен" {
			st.Detail = "Вход выполнен"
		}
		st.VerificationURL = ""
		st.Error = ""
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
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
	}
}
