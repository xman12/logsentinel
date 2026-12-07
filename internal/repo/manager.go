package repo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Manager struct {
	baseDir string
	mu      sync.Mutex
	locks   map[string]*sync.Mutex
}

func NewManager(baseDir string) *Manager {
	return &Manager{
		baseDir: baseDir,
		locks:   make(map[string]*sync.Mutex),
	}
}

func (m *Manager) projectLock(projectID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[projectID]
	if !ok {
		l = &sync.Mutex{}
		m.locks[projectID] = l
	}
	return l
}

func (m *Manager) RepoPath(projectID string) string {
	return filepath.Join(m.baseDir, projectID)
}

// Sync clones the GitLab repository if missing or fetches the latest commit on the target branch.
// Auth is passed via ephemeral git -c http.extraHeader so the token is never written to .git/config.
func (m *Manager) Sync(ctx context.Context, projectID, repoURL, token, branch string) (string, error) {
	if strings.TrimSpace(repoURL) == "" {
		return "", errors.New("gitlab_repo_url is empty")
	}
	if branch == "" {
		branch = "main"
	}

	lock := m.projectLock(projectID)
	lock.Lock()
	defer lock.Unlock()

	if err := os.MkdirAll(m.baseDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir repos dir: %w", err)
	}

	dir := m.RepoPath(projectID)
	cleanURL := normalizeGitLabURL(repoURL)
	authArgs := gitAuthArgs(token)

	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		_ = os.RemoveAll(dir)
		args := append([]string{}, authArgs...)
		args = append(args, "clone", "--depth", "50", "--branch", branch, "--single-branch", cleanURL, dir)
		if _, err := runGit(ctx, "", token, args...); err != nil {
			// Fallback: clone default branch if specified branch didn't exist or remote didn't allow single-branch
			args2 := append([]string{}, authArgs...)
			args2 = append(args2, "clone", "--depth", "50", cleanURL, dir)
			if _, err2 := runGit(ctx, "", token, args2...); err2 != nil {
				return "", fmt.Errorf("git clone failed: %w", err)
			}
		}
	} else {
		// Ensure origin URL matches latest project config
		_, _ = runGit(ctx, dir, token, "remote", "set-url", "origin", cleanURL)
		fetchArgs := append([]string{}, authArgs...)
		fetchArgs = append(fetchArgs, "fetch", "--depth", "50", "origin", branch)
		if _, err := runGit(ctx, dir, token, fetchArgs...); err != nil {
			return "", fmt.Errorf("git fetch failed: %w", err)
		}
		if _, err := runGit(ctx, dir, token, "checkout", "-B", branch, "FETCH_HEAD"); err != nil {
			return "", fmt.Errorf("git checkout failed: %w", err)
		}
	}

	sha, err := runGit(ctx, dir, token, "rev-parse", "--short", "HEAD")
	if err != nil {
		return dir, nil
	}
	_ = sha
	return dir, nil
}

// TestAccess verifies that GitLab repository is reachable with the provided token using git ls-remote.
func (m *Manager) TestAccess(ctx context.Context, repoURL, token, branch string) error {
	cleanURL := normalizeGitLabURL(repoURL)
	args := append(gitAuthArgs(token), "ls-remote", "--heads", cleanURL)
	if branch != "" {
		args = append(args, branch)
	}
	_, err := runGit(ctx, "", token, args...)
	return err
}

// Handle gives read-only inspection tools scoped to a synced repository directory.
type Handle struct {
	Dir        string
	RepoWebURL string
	Branch     string
}

func (m *Manager) OpenHandle(projectID, repoURL, branch string) *Handle {
	if branch == "" {
		branch = "main"
	}
	return &Handle{
		Dir:        m.RepoPath(projectID),
		RepoWebURL: toWebURL(repoURL),
		Branch:     branch,
	}
}

// BuildGitLabFileURL builds a clickable GitLab blob URL for a file and optional line range.
func (h *Handle) BuildGitLabFileURL(filePath string, startLine, endLine int) string {
	if h.RepoWebURL == "" || filePath == "" {
		return ""
	}
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filePath)), "/")
	u := fmt.Sprintf("%s/-/blob/%s/%s", h.RepoWebURL, url.PathEscape(h.Branch), clean)
	if startLine > 0 {
		if endLine > startLine {
			u += fmt.Sprintf("#L%d-%d", startLine, endLine)
		} else {
			u += fmt.Sprintf("#L%d", startLine)
		}
	}
	return u
}

func (h *Handle) SearchCode(ctx context.Context, query string, pathFilter string, maxResults int) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("empty search query")
	}
	if maxResults <= 0 || maxResults > 60 {
		maxResults = 30
	}

	args := []string{"grep", "-n", "-I", "--max-count", "5", "-i", "-F", "--", query}
	if pathFilter != "" {
		safe, err := h.safeRelPath(pathFilter)
		if err == nil && safe != "." {
			args = append(args, safe)
		}
	}

	out, err := runGit(ctx, h.Dir, "", args...)
	if err != nil {
		// git grep exits with code 1 when no matches are found
		if strings.Contains(err.Error(), "exit status 1") {
			return "No matches found.", nil
		}
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > maxResults {
		lines = append(lines[:maxResults], fmt.Sprintf("... (%d more matches truncated)", len(lines)-maxResults))
	}
	return strings.Join(lines, "\n"), nil
}

func (h *Handle) ListFiles(ctx context.Context, prefix string, maxFiles int) (string, error) {
	if maxFiles <= 0 || maxFiles > 200 {
		maxFiles = 100
	}
	args := []string{"ls-files"}
	if prefix != "" {
		safe, err := h.safeRelPath(prefix)
		if err == nil && safe != "." {
			args = append(args, safe)
		}
	}
	out, err := runGit(ctx, h.Dir, "", args...)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return "No files found.", nil
	}
	if len(lines) > maxFiles {
		lines = append(lines[:maxFiles], fmt.Sprintf("... (%d more files truncated)", len(lines)-maxFiles))
	}
	return strings.Join(lines, "\n"), nil
}

func (h *Handle) ReadFile(filePath string, startLine, endLine int) (string, error) {
	rel, err := h.safeRelPath(filePath)
	if err != nil {
		return "", err
	}
	full := filepath.Join(h.Dir, rel)
	f, err := os.Open(full)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", rel, err)
	}
	defer f.Close()

	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 || endLine < startLine {
		endLine = startLine + 149
	}
	if endLine-startLine > 250 {
		endLine = startLine + 250
	}

	var b strings.Builder
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	written := 0
	for sc.Scan() {
		lineNo++
		if lineNo < startLine {
			continue
		}
		if lineNo > endLine {
			break
		}
		fmt.Fprintf(&b, "%5d | %s\n", lineNo, sc.Text())
		written++
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if written == 0 {
		return fmt.Sprintf("File %s has %d lines (requested %d-%d).", rel, lineNo, startLine, endLine), nil
	}
	return fmt.Sprintf("--- %s (lines %d-%d) ---\n%s", rel, startLine, startLine+written-1, b.String()), nil
}

func (h *Handle) GitLog(ctx context.Context, filePath string, limit int) (string, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	args := []string{"log", "-n", strconv.Itoa(limit), "--date=short", "--pretty=format:%h %ad %an: %s"}
	if filePath != "" {
		rel, err := h.safeRelPath(filePath)
		if err != nil {
			return "", err
		}
		args = append(args, "--", rel)
	}
	out, err := runGit(ctx, h.Dir, "", args...)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "No commit history found.", nil
	}
	return out, nil
}

func (h *Handle) safeRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/")
	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", fmt.Errorf("invalid path outside repo: %s", p)
	}
	absRoot, err := filepath.Abs(h.Dir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(filepath.Join(absRoot, clean))
	if err != nil {
		return "", err
	}
	if absTarget != absRoot && !strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repo: %s", p)
	}
	return clean, nil
}

func gitAuthArgs(token string) []string {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("oauth2:" + token))
	return []string{"-c", "http.extraHeader=Authorization: Basic " + b64}
}

func normalizeGitLabURL(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimRight(u, "/")
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		if !strings.HasSuffix(u, ".git") {
			u += ".git"
		}
	}
	return u
}

func toWebURL(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, ".git")
	if strings.HasPrefix(u, "git@") {
		// git@gitlab.com:group/project -> https://gitlab.com/group/project
		trimmed := strings.TrimPrefix(u, "git@")
		if idx := strings.Index(trimmed, ":"); idx > 0 {
			u = "https://" + trimmed[:idx] + "/" + trimmed[idx+1:]
		}
	}
	return u
}

func runGit(ctx context.Context, dir, secretToMask string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if secretToMask != "" {
			msg = strings.ReplaceAll(msg, secretToMask, "***")
		}
		return stdout.String(), fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.String(), nil
}
