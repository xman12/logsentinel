package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEditParsesFakeCLI(t *testing.T) {
	bin := writeFakeCodex(t, `#!/bin/sh
if [ "$1" = "exec" ]; then
  cat >/dev/null
  printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"Готово"}}'
  printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":1,"reasoning_output_tokens":0}}'
  exit 0
fi
echo "unexpected $*" >&2
exit 1
`)
	dir := t.TempDir()
	result, err := New(bin, t.TempDir()).Edit(context.Background(), dir, "gpt-5.3-codex", "fix it", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary != "Готово" || result.Usage.TotalTokens != 4 {
		t.Fatalf("%+v", result)
	}
}

func TestBeginDeviceLogin(t *testing.T) {
	bin := writeFakeCodex(t, `#!/bin/sh
if [ "$1" = "login" ] && [ "$2" = "status" ]; then
  echo "Not logged in" >&2
  exit 1
fi
if [ "$1" = "login" ] && [ "$2" = "--device-auth" ]; then
  echo "https://auth.openai.com/codex/device"
  echo "ABCD-1234"
  sleep 30
  exit 0
fi
exit 1
`)
	client := New(bin, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.VerificationURL != "https://auth.openai.com/codex/device" || st.UserCode != "ABCD-1234" || !st.Pending {
		t.Fatalf("%+v", st)
	}
	client.mu.Lock()
	run := client.login
	client.mu.Unlock()
	if run != nil {
		run.stop()
	}
}

func writeFakeCodex(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(script, "#!") {
		t.Fatal("script")
	}
	return path
}
