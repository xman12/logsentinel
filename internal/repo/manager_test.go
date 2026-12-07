package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsLocalPath(t *testing.T) {
	if !IsLocalPath("/repos/my-service") || !IsLocalPath("~/code/app") || !IsLocalPath("file:///tmp/app") {
		t.Fatalf("expected local paths to be detected")
	}
	if IsLocalPath("https://gitlab.com/group/app.git") || IsLocalPath("git@gitlab.com:group/app.git") {
		t.Fatalf("expected remote URLs not to be treated as local paths")
	}
}

func TestLocalFolderWithoutGit(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "internal"), 0o755); err != nil {
		t.Fatal(err)
	}
	code := "package main\n\nfunc HandleOrder() {\n\t// unique_error_marker_42\n}\n"
	if err := os.WriteFile(filepath.Join(tmp, "internal", "order.go"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(t.TempDir())
	ctx := context.Background()

	dir, err := mgr.Sync(ctx, "p1", tmp, "", "main")
	if err != nil || dir != tmp {
		t.Fatalf("Sync local path failed: dir=%s err=%v", dir, err)
	}

	msg, err := mgr.TestAccess(ctx, tmp, "", "")
	if err != nil || !strings.Contains(msg, "Локальная папка доступна") {
		t.Fatalf("TestAccess local path failed: msg=%q err=%v", msg, err)
	}

	h := mgr.OpenHandle("p1", tmp, "")
	found, err := h.SearchCode(ctx, "unique_error_marker_42", "", 10)
	if err != nil || !strings.Contains(found, "internal/order.go:4:") {
		t.Fatalf("fallback search failed: found=%q err=%v", found, err)
	}

	files, err := h.ListFiles(ctx, "", 20)
	if err != nil || !strings.Contains(files, "internal/order.go") {
		t.Fatalf("fallback list files failed: files=%q err=%v", files, err)
	}

	content, err := h.ReadFile("internal/order.go", 1, 10)
	if err != nil || !strings.Contains(content, "HandleOrder") {
		t.Fatalf("ReadFile failed: content=%q err=%v", content, err)
	}
}
