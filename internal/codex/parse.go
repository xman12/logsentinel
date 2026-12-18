package codex

import (
	"encoding/json"
	"regexp"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

var (
	ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	urlRE  = regexp.MustCompile(`https://[^\s]+`)
	codeRE = regexp.MustCompile(`^[A-Z0-9]{4,10}(?:-[A-Z0-9]{4,10})+$`)
)

// ParseDeviceLogin reads the link and one-time code from `codex login --device-auth`.
func ParseDeviceLogin(text string) (verificationURL, userCode string) {
	clean := ansiRE.ReplaceAllString(text, "")
	if match := urlRE.FindString(clean); match != "" {
		verificationURL = strings.TrimRight(match, ".,)")
	}
	for _, line := range strings.Split(clean, "\n") {
		line = strings.TrimSpace(line)
		if codeRE.MatchString(line) {
			userCode = line
		}
	}
	return verificationURL, userCode
}

// ParseExecJSONL turns Codex `--json` events into steps, a summary, and token usage.
func ParseExecJSONL(text string) (summary string, steps []model.AgentStep, usage llm.Usage, failure string) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var ev execEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "item.completed":
			step, text, ok := ev.step()
			if text != "" {
				summary = text
			}
			if ok {
				steps = append(steps, step)
			}
		case "turn.completed":
			if ev.Usage != nil {
				usage.PromptTokens += ev.Usage.InputTokens
				usage.CompletionTokens += ev.Usage.OutputTokens + ev.Usage.ReasoningOutputTokens
				usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			}
		case "turn.failed", "error":
			msg := strings.TrimSpace(ev.Message)
			if ev.Error != nil && strings.TrimSpace(ev.Error.Message) != "" {
				msg = strings.TrimSpace(ev.Error.Message)
			}
			if msg != "" {
				failure = msg
			}
		}
	}
	return summary, steps, usage, failure
}

type execEvent struct {
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Item    json.RawMessage `json:"item"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *struct {
		InputTokens           int `json:"input_tokens"`
		OutputTokens          int `json:"output_tokens"`
		ReasoningOutputTokens int `json:"reasoning_output_tokens"`
	} `json:"usage"`
}

func (ev execEvent) step() (model.AgentStep, string, bool) {
	if len(ev.Item) == 0 {
		return model.AgentStep{}, "", false
	}
	var item struct {
		Type             string `json:"type"`
		Text             string `json:"text"`
		Command          string `json:"command"`
		AggregatedOutput string `json:"aggregated_output"`
		Changes          []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
	}
	if json.Unmarshal(ev.Item, &item) != nil {
		return model.AgentStep{}, "", false
	}
	switch item.Type {
	case "agent_message", "assistant_message":
		text := strings.TrimSpace(item.Text)
		if text == "" {
			return model.AgentStep{}, "", false
		}
		return model.AgentStep{Tool: "ответ", OutputPreview: clip(text, 700)}, text, true
	case "command_execution":
		return model.AgentStep{
			Tool:          "command",
			Input:         clip(item.Command, 180),
			OutputPreview: clip(item.AggregatedOutput, 500),
		}, "", true
	case "file_change":
		parts := make([]string, 0, len(item.Changes))
		for _, change := range item.Changes {
			if change.Path == "" {
				continue
			}
			parts = append(parts, change.Kind+" "+change.Path)
		}
		return model.AgentStep{Tool: "file_change", Input: clip(strings.Join(parts, ", "), 300)}, "", true
	case "reasoning":
		text := strings.TrimSpace(item.Text)
		if text == "" {
			return model.AgentStep{}, "", false
		}
		return model.AgentStep{Tool: "мысль", OutputPreview: clip(text, 500)}, "", true
	default:
		return model.AgentStep{}, "", false
	}
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
