package cursorcli

import (
	"encoding/json"
	"regexp"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

var (
	ansiRE   = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	wrapRE   = regexp.MustCompile(`\n +`)
	loginRE  = regexp.MustCompile(`https://[^\s"'<>]*loginDeepControl[^\s"'<>]*`)
	secretRE = regexp.MustCompile(`(?i)(access token|refresh token|api key)\s*[:=]\s*\S+`)
)

// ParseLoginURL reads the Cursor browser login link from `agent login` output.
func ParseLoginURL(text string) string {
	clean := ansiRE.ReplaceAllString(text, "")
	match := loginRE.FindString(clean)
	return strings.TrimRight(match, ".,)")
}

// ParseStatus reads `agent status` text. It never returns token values.
func ParseStatus(text string) LoginStatus {
	clean := redact(ansiRE.ReplaceAllString(text, ""))
	lower := strings.ToLower(clean)
	switch {
	case strings.Contains(lower, "not logged in"):
		return LoginStatus{Detail: "Вход не выполнен"}
	case strings.Contains(lower, "partially authenticated"):
		return LoginStatus{Error: "Сессия Cursor неполная. Войдите ещё раз."}
	}
	for _, line := range strings.Split(clean, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "✓"))
		line = strings.TrimSpace(line)
		if line == "" || len(line) > 180 {
			continue
		}
		low := strings.ToLower(line)
		if strings.Contains(low, "logged in as") || strings.Contains(low, "login successful") || strings.Contains(low, "logged in (") {
			return LoginStatus{LoggedIn: true, Detail: line}
		}
	}
	if strings.Contains(lower, "logged in") {
		return LoginStatus{LoggedIn: true, Detail: "Вход выполнен"}
	}
	return LoginStatus{Detail: "Вход не выполнен"}
}

// LoggedInText reports whether login output says the browser flow finished.
func LoggedInText(text string) bool {
	lower := strings.ToLower(ansiRE.ReplaceAllString(text, ""))
	return strings.Contains(lower, "logged in as") ||
		strings.Contains(lower, "login successful") ||
		strings.Contains(lower, "authentication tokens stored")
}

// ParsePrintJSONL turns `agent --print --output-format stream-json` into steps and a summary.
func ParsePrintJSONL(text string) (summary string, steps []model.AgentStep, usage llm.Usage, failure string) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var ev printEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "tool_call":
			if ev.Subtype != "completed" {
				continue
			}
			if step, ok := ev.step(); ok {
				steps = append(steps, step)
			}
		case "assistant":
			if text := strings.TrimSpace(ev.assistantText()); text != "" {
				summary = text
			}
		case "result":
			if text := strings.TrimSpace(ev.Result); text != "" {
				summary = text
			}
			if ev.IsError || ev.Subtype == "error" {
				failure = summary
				if failure == "" {
					failure = "Cursor завершился с ошибкой"
				}
			}
		}
	}
	return summary, steps, usage, failure
}

type printEvent struct {
	Type     string          `json:"type"`
	Subtype  string          `json:"subtype"`
	Result   string          `json:"result"`
	IsError  bool            `json:"is_error"`
	ToolCall json.RawMessage `json:"tool_call"`
	Message  struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

func (ev printEvent) assistantText() string {
	var b strings.Builder
	for _, block := range ev.Message.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(strings.TrimSpace(block.Text))
		}
	}
	return b.String()
}

func (ev printEvent) step() (model.AgentStep, bool) {
	name, body := toolName(ev.ToolCall)
	if name == "" {
		return model.AgentStep{}, false
	}
	input := toolInput(body)
	return model.AgentStep{Tool: friendlyTool(name), Input: clip(input, 300)}, true
}

func toolName(raw json.RawMessage) (string, json.RawMessage) {
	if len(raw) == 0 {
		return "", nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return "tool", raw
	}
	if tool, ok := obj["tool"]; ok {
		var wrapped struct {
			Case  string          `json:"case"`
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(tool, &wrapped) == nil && wrapped.Case != "" {
			body := wrapped.Value
			if len(body) == 0 {
				body = tool
			}
			return wrapped.Case, body
		}
	}
	for key, value := range obj {
		low := strings.ToLower(key)
		if strings.Contains(low, "tool") || strings.HasSuffix(low, "call") {
			return key, value
		}
	}
	return "tool", raw
}

func toolInput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	found := findFields(value)
	return strings.Join(found, " ")
}

func findFields(value any) []string {
	switch node := value.(type) {
	case map[string]any:
		var out []string
		for _, key := range []string{"command", "path", "filePath", "targetFile", "relativeWorkspacePath"} {
			if text, ok := node[key].(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, strings.TrimSpace(text))
			}
		}
		if len(out) > 0 {
			return out
		}
		for _, child := range node {
			if next := findFields(child); len(next) > 0 {
				return next
			}
		}
	case []any:
		for _, child := range node {
			if next := findFields(child); len(next) > 0 {
				return next
			}
		}
	}
	return nil
}

func friendlyTool(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "shell"):
		return "command"
	case strings.Contains(low, "edit"), strings.Contains(low, "write"):
		return "file_change"
	case strings.Contains(low, "read"), strings.Contains(low, "grep"), strings.Contains(low, "search"):
		return "read"
	default:
		return strings.TrimSpace(name)
	}
}

func redact(text string) string {
	return secretRE.ReplaceAllString(text, "$1: [redacted]")
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
