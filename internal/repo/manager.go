package repo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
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

// IsLocalPath returns true when the configured repository reference points to a local directory on disk.
func IsLocalPath(repoRef string) bool {
	s := strings.TrimSpace(repoRef)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "ssh://") || strings.HasPrefix(lower, "git@") {
		return false
	}
	return strings.HasPrefix(s, "/") ||
		strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../") ||
		strings.HasPrefix(s, "~/") ||
		strings.HasPrefix(lower, "file://")
}

// ResolveLocalPath normalizes a local path reference (stripping file:// and expanding ~/).
func ResolveLocalPath(repoRef string) string {
	s := strings.TrimSpace(repoRef)
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		s = s[len("file://"):]
	}
	if strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			s = filepath.Join(home, s[2:])
		}
	}
	return filepath.Clean(s)
}

// Sync clones/fetches remote GitLab repos, or validates read-only access for local directories.
func (m *Manager) Sync(ctx context.Context, projectID, repoURL, token, branch string) (string, error) {
	if strings.TrimSpace(repoURL) == "" {
		return "", errors.New("repository url or local path is empty")
	}

	if IsLocalPath(repoURL) {
		dir := ResolveLocalPath(repoURL)
		info, err := os.Stat(dir)
		if err != nil {
			return "", fmt.Errorf("local repo path not accessible (%s): %w", dir, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("local repo path is not a directory: %s", dir)
		}
		return dir, nil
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
			args2 := append([]string{}, authArgs...)
			args2 = append(args2, "clone", "--depth", "50", cleanURL, dir)
			if _, err2 := runGit(ctx, "", token, args2...); err2 != nil {
				return "", fmt.Errorf("git clone failed: %w", err)
			}
		}
	} else {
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

	return dir, nil
}

// TestAccess verifies either a local folder or a remote GitLab repository.
func (m *Manager) TestAccess(ctx context.Context, repoURL, token, branch string) (string, error) {
	if IsLocalPath(repoURL) {
		dir := ResolveLocalPath(repoURL)
		info, err := os.Stat(dir)
		if err != nil {
			return "", fmt.Errorf("папка недоступна (%s): %w", dir, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("путь не является директорией: %s", dir)
		}
		if out, err := runGit(ctx, dir, "", "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			br := strings.TrimSpace(out)
			return fmt.Sprintf("Локальный git-репозиторий доступен (%s, ветка: %s)", dir, br), nil
		}
		return fmt.Sprintf("Локальная папка доступна (%s, без .git — поиск по файлам работает)", dir), nil
	}

	cleanURL := normalizeGitLabURL(repoURL)
	args := append(gitAuthArgs(token), "ls-remote", "--heads", cleanURL)
	if branch != "" {
		args = append(args, branch)
	}
	if _, err := runGit(ctx, "", token, args...); err != nil {
		return "", err
	}
	return "Доступ к репозиторию GitLab подтверждён!", nil
}

// Handle gives read-only inspection tools scoped to a synced or local repository directory.
type Handle struct {
	Dir        string
	RepoWebURL string
	Branch     string
}

func (m *Manager) OpenHandle(projectID, repoURL, branch string) *Handle {
	if branch == "" {
		branch = "main"
	}
	if IsLocalPath(repoURL) {
		dir := ResolveLocalPath(repoURL)
		webURL := ""
		// Auto-detect GitLab web URL & current branch from local .git if available
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if remote, err := runGit(ctx, dir, "", "remote", "get-url", "origin"); err == nil {
			webURL = toWebURL(strings.TrimSpace(remote))
		}
		if br, err := runGit(ctx, dir, "", "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			trimmed := strings.TrimSpace(br)
			if trimmed != "" && trimmed != "HEAD" {
				branch = trimmed
			}
		}
		return &Handle{
			Dir:        dir,
			RepoWebURL: webURL,
			Branch:     branch,
		}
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

func (h *Handle) hasGitDir() bool {
	_, err := os.Stat(filepath.Join(h.Dir, ".git"))
	return err == nil
}

func (h *Handle) SearchCode(ctx context.Context, query string, pathFilter string, maxResults int) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("empty search query")
	}
	if maxResults <= 0 || maxResults > 60 {
		maxResults = 30
	}
	if !h.hasGitDir() {
		return h.fallbackSearchFiles(query, pathFilter, maxResults)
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
		if strings.Contains(strings.ToLower(err.Error()), "not a git repository") {
			return h.fallbackSearchFiles(query, pathFilter, maxResults)
		}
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
	if !h.hasGitDir() {
		return h.fallbackListFiles(prefix, maxFiles)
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
		if strings.Contains(strings.ToLower(err.Error()), "not a git repository") {
			return h.fallbackListFiles(prefix, maxFiles)
		}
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

var skipWalkDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".venv":        true,
	"__pycache__":  true,
}

func (h *Handle) fallbackSearchFiles(query, pathFilter string, maxResults int) (string, error) {
	root := h.Dir
	if pathFilter != "" {
		if rel, err := h.safeRelPath(pathFilter); err == nil && rel != "." {
			root = filepath.Join(h.Dir, rel)
		}
	}
	lowerQ := strings.ToLower(query)
	matches := make([]string, 0, maxResults)

	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipWalkDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(matches) >= maxResults {
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		rel, _ := filepath.Rel(h.Dir, p)
		sc := bufio.NewScanner(f)
		lineNo := 0
		fileHits := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			if strings.Contains(strings.ToLower(line), lowerQ) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", filepath.ToSlash(rel), lineNo, line))
				fileHits++
				if len(matches) >= maxResults || fileHits >= 5 {
					break
				}
			}
		}
		return nil
	})
	if len(matches) == 0 {
		return "No matches found.", nil
	}
	return strings.Join(matches, "\n"), nil
}

func (h *Handle) fallbackListFiles(prefix string, maxFiles int) (string, error) {
	root := h.Dir
	if prefix != "" {
		if rel, err := h.safeRelPath(prefix); err == nil && rel != "." {
			root = filepath.Join(h.Dir, rel)
		}
	}
	files := make([]string, 0, maxFiles)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipWalkDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(files) >= maxFiles {
			return fs.SkipAll
		}
		rel, _ := filepath.Rel(h.Dir, p)
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if len(files) == 0 {
		return "No files found.", nil
	}
	return strings.Join(files, "\n"), nil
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
		if strings.Contains(strings.ToLower(err.Error()), "not a git repository") {
			return "Git history is not available (local directory has no .git).", nil
		}
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "No commit history found.", nil
	}
	return out, nil
}

// ReplaceInFile replaces the single occurrence of old with new. The match must be unique.
func (h *Handle) ReplaceInFile(filePath, oldText, newText string) (string, error) {
	if strings.TrimSpace(oldText) == "" {
		return "", errors.New("old_string is empty")
	}
	if oldText == newText {
		return "", errors.New("old_string and new_string are identical")
	}
	rel, err := h.safeRelPath(filePath)
	if err != nil {
		return "", err
	}
	full := filepath.Join(h.Dir, rel)
	data, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", rel, err)
	}
	if bytes.Contains(data, []byte{0}) {
		return "", fmt.Errorf("%s looks like a binary file", rel)
	}
	text := string(data)
	count := strings.Count(text, oldText)
	if count == 0 {
		return "", fmt.Errorf("old_string was not found in %s", rel)
	}
	if count > 1 {
		return "", fmt.Errorf("old_string matched %d times in %s; include more context so it is unique", count, rel)
	}
	updated := strings.Replace(text, oldText, newText, 1)
	if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("Updated %s", rel), nil
}

// WriteFile creates or overwrites a text file inside the repository.
func (h *Handle) WriteFile(filePath, content string) (string, error) {
	if len(content) > 256*1024 {
		return "", errors.New("file is larger than 256KB")
	}
	rel, err := h.safeRelPath(filePath)
	if err != nil {
		return "", err
	}
	base := strings.ToLower(filepath.Base(rel))
	switch base {
	case ".env", ".git", "id_rsa", "id_ed25519":
		return "", fmt.Errorf("refusing to write %s", rel)
	}
	if strings.HasPrefix(rel, ".git"+string(filepath.Separator)) || rel == ".git" {
		return "", errors.New("refusing to write inside .git")
	}
	full := filepath.Join(h.Dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("Wrote %s (%d bytes)", rel, len(content)), nil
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
		trimmed := strings.TrimPrefix(u, "git@")
		if idx := strings.Index(trimmed, ":"); idx > 0 {
			u = "https://" + trimmed[:idx] + "/" + trimmed[idx+1:]
		}
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return ""
}

func runGit(ctx context.Context, dir, secretToMask string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	// Passing safe.directory=* prevents "dubious ownership" errors when host dirs are mounted into Docker
	fullArgs := append([]string{"-c", "safe.directory=*"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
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
