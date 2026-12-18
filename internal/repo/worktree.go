package repo

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// FixCheckout is a temporary worktree on a new branch. The repository's current
// branch and working tree are left untouched.
type FixCheckout struct {
	Root   string
	Dir    string
	Branch string
	WebURL string
	token  string
	remote bool
}

// BeginFixBranch creates branch from baseBranch in a new worktree.
// Remote repositories are synced first. Local paths must already be a git checkout.
func (m *Manager) BeginFixBranch(ctx context.Context, projectID, repoURL, token, baseBranch, branch string) (*FixCheckout, error) {
	repoURL = strings.TrimSpace(repoURL)
	if repoURL == "" {
		return nil, fmt.Errorf("у проекта не задан репозиторий")
	}
	branch = sanitizeBranch(branch)
	if branch == "" {
		return nil, fmt.Errorf("пустое имя ветки")
	}
	if baseBranch == "" {
		baseBranch = "main"
	}

	var root string
	remote := !IsLocalPath(repoURL)
	if remote {
		dir, err := m.Sync(ctx, projectID, repoURL, token, baseBranch)
		if err != nil {
			return nil, err
		}
		root = dir
	} else {
		dir := ResolveLocalPath(repoURL)
		top, err := runGit(ctx, dir, "", "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, fmt.Errorf("репозиторий не является git-репозиторием, отдельную ветку создать нельзя: %w", err)
		}
		root = strings.TrimSpace(top)
	}

	start, err := resolveStartPoint(ctx, root, baseBranch)
	if err != nil {
		return nil, err
	}
	branch, err = uniqueBranch(ctx, root, branch)
	if err != nil {
		return nil, err
	}

	workDir := filepath.Join(m.baseDir, "worktrees", projectID, strings.ReplaceAll(branch, "/", "-"))
	if err := os.RemoveAll(workDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(workDir), 0o755); err != nil {
		return nil, err
	}
	if _, err := runGit(ctx, root, token, "worktree", "add", "-b", branch, workDir, start); err != nil {
		return nil, explainFixBranchError(branch, root, err)
	}

	web := ""
	if remoteOut, err := runGit(ctx, root, "", "remote", "get-url", "origin"); err == nil {
		web = toWebURL(strings.TrimSpace(remoteOut))
	}
	return &FixCheckout{
		Root:   root,
		Dir:    workDir,
		Branch: branch,
		WebURL: web,
		token:  token,
		remote: remote,
	}, nil
}

func (c *FixCheckout) Handle() *Handle {
	return &Handle{Dir: c.Dir, RepoWebURL: c.WebURL, Branch: c.Branch}
}

// Commit writes a commit when the worktree has changes.
// empty is true when the agent did not change any files.
func (c *FixCheckout) Commit(ctx context.Context, message string) (sha string, empty bool, err error) {
	status, err := runGit(ctx, c.Dir, "", "status", "--porcelain")
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(status) == "" {
		return "", true, nil
	}
	if _, err := runGit(ctx, c.Dir, "", "add", "-A"); err != nil {
		return "", false, err
	}
	if _, err := runGit(ctx, c.Dir, "",
		"-c", "user.name=LogSentinel",
		"-c", "user.email=logsentinel@localhost",
		"commit", "-m", message,
	); err != nil {
		return "", false, fmt.Errorf("git commit: %w", err)
	}
	out, err := runGit(ctx, c.Dir, "", "rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(out), false, nil
}

// Push publishes the branch. Local checkouts are not pushed: the branch already
// lives in that repository, and pushing would use the user's remote unexpectedly.
func (c *FixCheckout) Push(ctx context.Context) error {
	if !c.remote {
		return nil
	}
	_, err := runGit(ctx, c.Dir, c.token, append(gitAuthArgs(c.token), "push", "-u", "origin", c.Branch)...)
	return err
}

func (c *FixCheckout) BranchURL() string {
	if c.WebURL == "" || c.Branch == "" {
		return ""
	}
	parts := strings.Split(c.Branch, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	escaped := strings.Join(parts, "/")
	if strings.Contains(c.WebURL, "github.com") {
		return c.WebURL + "/tree/" + escaped
	}
	return c.WebURL + "/-/tree/" + escaped
}

func (c *FixCheckout) Pushes() bool {
	return c.remote
}

// Cleanup removes the worktree. deleteBranch also deletes the branch ref.
func (c *FixCheckout) Cleanup(ctx context.Context, deleteBranch bool) {
	_, _ = runGit(ctx, c.Root, "", "worktree", "remove", "--force", c.Dir)
	if _, err := os.Stat(c.Dir); err == nil {
		_ = os.RemoveAll(c.Dir)
		_, _ = runGit(ctx, c.Root, "", "worktree", "prune")
	}
	if deleteBranch && c.Branch != "" {
		_, _ = runGit(ctx, c.Root, "", "branch", "-D", c.Branch)
	}
}

func resolveStartPoint(ctx context.Context, root, baseBranch string) (string, error) {
	if out, err := runGit(ctx, root, "", "rev-parse", "--verify", "--quiet", "refs/heads/"+baseBranch); err == nil {
		if sha := strings.TrimSpace(out); sha != "" {
			return sha, nil
		}
	}
	out, err := runGit(ctx, root, "", "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("в репозитории нет коммита, от которого можно ответвить исправление: %w", err)
	}
	return strings.TrimSpace(out), nil
}

func uniqueBranch(ctx context.Context, root, branch string) (string, error) {
	candidate := branch
	for n := 2; n < 50; n++ {
		_, err := runGit(ctx, root, "", "show-ref", "--verify", "--quiet", "refs/heads/"+candidate)
		if err != nil {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", branch, n)
	}
	return "", fmt.Errorf("слишком много веток с именем %s", branch)
}

func explainFixBranchError(branch, root string, err error) error {
	msg := err.Error()
	if strings.Contains(msg, "Read-only file system") || strings.Contains(strings.ToLower(msg), "read-only") {
		return fmt.Errorf("не удалось создать ветку %s: каталог %s смонтирован только для чтения. Уберите :ro у тома /repos в docker-compose.yml и выполните docker compose up -d. Текущая ветка проекта при этом не переключается: %w", branch, root, err)
	}
	return fmt.Errorf("не удалось создать ветку %s: %w", branch, err)
}

func sanitizeBranch(branch string) string {
	branch = strings.TrimSpace(branch)
	branch = strings.Trim(branch, "/")
	var b strings.Builder
	prevDash := false
	for _, r := range branch {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/' || r == '.'
		if !ok {
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteRune(r)
		prevDash = r == '-'
	}
	return strings.Trim(b.String(), "-/")
}
