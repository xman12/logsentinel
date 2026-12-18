package codex

import (
	"strings"
	"testing"
)

func TestParseDeviceLoginStripsANSI(t *testing.T) {
	text := "\n1. Open this link in your browser and sign in to your account\n \x1b[34mhttps://auth.openai.com/codex/device\x1b[0m\n\n2. Enter this one-time code\n \x1b[34mABCD-1234\x1b[0m\n"
	url, code := ParseDeviceLogin(text)
	if url != "https://auth.openai.com/codex/device" || code != "ABCD-1234" {
		t.Fatalf("url=%q code=%q", url, code)
	}
}

func TestParseExecJSONL(t *testing.T) {
	raw := strings.Join([]string{
		`{"type":"thread.started","thread_id":"t1"}`,
		`{"type":"item.completed","item":{"id":"1","type":"command_execution","command":"rg charge","aggregated_output":"charge.go:10","status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"2","type":"file_change","changes":[{"path":"charge.go","kind":"modify"}],"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"3","type":"agent_message","text":"Поправил сериализацию amount"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":20,"output_tokens":5,"reasoning_output_tokens":2}}`,
		`not json`,
	}, "\n")
	summary, steps, usage, failure := ParseExecJSONL(raw)
	if failure != "" || summary != "Поправил сериализацию amount" {
		t.Fatalf("summary=%q failure=%q", summary, failure)
	}
	if len(steps) != 3 || steps[0].Tool != "command" || steps[1].Tool != "file_change" || steps[2].Tool != "ответ" {
		t.Fatalf("steps %#v", steps)
	}
	if usage.PromptTokens != 20 || usage.CompletionTokens != 7 || usage.TotalTokens != 27 {
		t.Fatalf("usage %#v", usage)
	}
}
