package repo

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeginFixBranchLeavesCurrentBranch(t *testing.T) {
	root := t.TempDir()
	gitCmd(t, root, "init", "-b", "main")
	file := filepath.Join(root, "app.txt")
	if err := os.WriteFile(file, []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, root, "add", "app.txt")
	gitCmd(t, root, "commit", "-m", "init")

	mgr := NewManager(t.TempDir())
	ctx := context.Background()
	checkout, err := mgr.BeginFixBranch(ctx, "p1", root, "", "main", "fix/logsentinel-abcd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { checkout.Cleanup(context.Background(), false) })

	if checkout.Branch != "fix/logsentinel-abcd" {
		t.Fatalf("branch: %s", checkout.Branch)
	}
	if err := os.WriteFile(filepath.Join(checkout.Dir, "app.txt"), []byte("version = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, empty, err := checkout.Commit(ctx, "fix: bump version")
	if err != nil || empty || sha == "" {
		t.Fatalf("commit sha=%s empty=%v err=%v", sha, empty, err)
	}

	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != "version = 1\n" {
		t.Fatalf("current checkout changed: %q", original)
	}
	head := strings.TrimSpace(gitCmd(t, root, "rev-parse", "--abbrev-ref", "HEAD"))
	if head != "main" {
		t.Fatalf("HEAD is %s", head)
	}
	fixed := gitCmd(t, root, "show", checkout.Branch+":app.txt")
	if strings.TrimSpace(fixed) != "version = 2" {
		t.Fatalf("branch content: %q", fixed)
	}
	if checkout.Pushes() {
		t.Fatal("local checkout must not be pushed")
	}

	again, err := mgr.BeginFixBranch(ctx, "p1", root, "", "main", "fix/logsentinel-abcd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Cleanup(context.Background(), true) })
	if again.Branch != "fix/logsentinel-abcd-2" {
		t.Fatalf("second branch: %s", again.Branch)
	}
}

func TestExplainFixBranchErrorNamesReadOnlyMount(t *testing.T) {
	err := explainFixBranchError("fix/logsentinel-b0b9eae3", "/repos/navigation-bff", fmt.Errorf("exit status 255: Read-only file system"))
	msg := err.Error()
	if !strings.Contains(msg, "только для чтения") || !strings.Contains(msg, "docker compose up -d") {
		t.Fatal(msg)
	}
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}
