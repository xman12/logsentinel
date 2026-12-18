package cursorcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEditParsesFakeCLI(t *testing.T) {
	bin := writeFakeAgent(t, `#!/bin/sh
cat >/dev/null
printf '%s\n' '{"type":"tool_call","subtype":"completed","tool_call":{"tool":{"case":"shellToolCall","value":{"args":{"command":"rg charge"}}}}}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"Готово"}'
`)
	result, err := New(bin, t.TempDir()).Edit(context.Background(), t.TempDir(), "composer-2.5", "fix it", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary != "Готово" || result.Calls != 1 || len(result.Steps) != 1 {
		t.Fatalf("%+v", result)
	}
}

func TestBeginLoginLink(t *testing.T) {
	bin := writeFakeAgent(t, `#!/bin/sh
if [ "$1" = "status" ]; then
  echo "Not logged in"
  exit 0
fi
if [ "$1" = "login" ]; then
  echo "Open this link: https://cursor.com/loginDeepControl?challenge=abc&uuid=u&mode=login"
  sleep 30
  exit 0
fi
echo "unexpected $*" >&2
exit 1
`)
	client := New(bin, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Pending || !strings.Contains(st.VerificationURL, "loginDeepControl") {
		t.Fatalf("%+v", st)
	}
	client.mu.Lock()
	run := client.login
	client.mu.Unlock()
	if run != nil {
		run.stop()
	}
}

func TestEditStripsAPIKeyFromEnv(t *testing.T) {
	bin := writeFakeAgent(t, `#!/bin/sh
if [ -n "$CURSOR_API_KEY" ]; then
  echo "key leaked" >&2
  exit 1
fi
if [ "$HOME" = "" ]; then
  echo "home missing" >&2
  exit 1
fi
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"ok"}'
`)
	t.Setenv("CURSOR_API_KEY", "cursor_test_secret")
	result, err := New(bin, t.TempDir()).Edit(context.Background(), t.TempDir(), "", "fix it", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary != "ok" {
		t.Fatalf("%+v", result)
	}
}

func writeFakeAgent(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
