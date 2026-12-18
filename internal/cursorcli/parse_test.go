package cursorcli

import (
	"strings"
	"testing"
)

func TestParseLoginURL(t *testing.T) {
	text := "Authenticating with Cursor...\nOpen a browser and navigate to this link: \x1b[34mhttps://cursor.com/loginDeepControl?challenge=abc&uuid=u&mode=login&redirectTarget=cli\x1b[0m\n"
	url := ParseLoginURL(text)
	if !strings.HasPrefix(url, "https://cursor.com/loginDeepControl?challenge=abc") {
		t.Fatalf("url=%q", url)
	}
}

func TestParseStatus(t *testing.T) {
	out := ParseStatus("Checking authentication status...\n✓ Logged in as dev@example.com\n")
	if !out.LoggedIn || !strings.Contains(out.Detail, "dev@example.com") {
		t.Fatalf("%+v", out)
	}
	out = ParseStatus("Not logged in")
	if out.LoggedIn || out.Detail == "" {
		t.Fatalf("%+v", out)
	}
	out = ParseStatus("Failed to store authentication tokens.\nAccess token: secret-value")
	if strings.Contains(out.Detail, "secret-value") || strings.Contains(out.Error, "secret-value") {
		t.Fatalf("token leaked: %+v", out)
	}
}

func TestParsePrintJSONL(t *testing.T) {
	raw := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s1"}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"tool":{"case":"shellToolCall","value":{"args":{"command":"rg charge"}}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"tool":{"case":"editToolCall","value":{"args":{"path":"charge.go"}}}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Поправил сериализацию amount"}`,
		`not json`,
	}, "\n")
	summary, steps, _, failure := ParsePrintJSONL(raw)
	if failure != "" || summary != "Поправил сериализацию amount" {
		t.Fatalf("summary=%q failure=%q", summary, failure)
	}
	if len(steps) != 2 || steps[0].Tool != "command" || steps[0].Input != "rg charge" || steps[1].Tool != "file_change" || steps[1].Input != "charge.go" {
		t.Fatalf("steps %#v", steps)
	}
}

func TestParsePrintJSONLError(t *testing.T) {
	raw := `{"type":"result","subtype":"error","is_error":true,"result":"Authentication required"}`
	_, _, _, failure := ParsePrintJSONL(raw)
	if failure != "Authentication required" {
		t.Fatalf("failure=%q", failure)
	}
}
