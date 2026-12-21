package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Codex models are served by the Responses API, not Chat Completions.
func usesResponsesAPI(model string) bool {
	return strings.Contains(strings.ToLower(model), "codex")
}

func (p *OpenAICompatProvider) chatResponses(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	payload := map[string]any{
		"model": p.model,
		"input": responsesInput(req.Messages),
	}
	if req.MaxTokens > 0 {
		payload["max_output_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, tool := range req.Tools {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        tool.Name,
				"description": tool.Description,
				"parameters":  SanitizeToolSchema(tool.Parameters),
			})
		}
		payload["tools"] = tools
		if req.ToolChoice != "" {
			payload["tool_choice"] = req.ToolChoice
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("marshal responses req: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/responses", bytes.NewReader(body))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("new request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("responses call: %w", err)
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := strings.TrimSpace(string(respBytes))
		if len(preview) > 500 {
			preview = preview[:500] + "..."
		}
		return ChatResponse{}, fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, preview)
	}

	var parsed responsesBody
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return ChatResponse{}, fmt.Errorf("decode responses body: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return ChatResponse{}, fmt.Errorf("LLM error: %s", parsed.Error.Message)
	}
	out := ChatResponse{Model: parsed.Model, StopReason: parsed.stopReason()}
	if out.Model == "" {
		out.Model = p.model
	}
	var text strings.Builder
	for _, item := range parsed.Output {
		switch item.Type {
		case "message", "":
			for _, part := range item.Content {
				if part.Text != "" {
					if text.Len() > 0 {
						text.WriteByte('\n')
					}
					text.WriteString(part.Text)
				}
			}
		case "function_call":
			args := strings.TrimSpace(item.Arguments)
			if args == "" {
				args = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        item.CallID,
				Name:      item.Name,
				Arguments: json.RawMessage(args),
			})
		}
	}
	out.Content = text.String()
	if parsed.Usage != nil {
		out.Usage = Usage{
			PromptTokens:     parsed.Usage.InputTokens,
			CompletionTokens: parsed.Usage.OutputTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		}
		if out.Usage.TotalTokens == 0 {
			out.Usage.TotalTokens = out.Usage.PromptTokens + out.Usage.CompletionTokens
		}
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		if out.StopReason != "" {
			return out, nil
		}
		return ChatResponse{}, fmt.Errorf("LLM returned an empty response")
	}
	return out, nil
}

func responsesInput(messages []Message) []any {
	input := make([]any, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case RoleTool:
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": msg.ToolCallID,
				"output":  msg.Content,
			})
		case RoleAssistant:
			if strings.TrimSpace(msg.Content) != "" || len(msg.ToolCalls) == 0 {
				input = append(input, map[string]string{
					"role":    "assistant",
					"content": msg.Content,
				})
			}
			for _, call := range msg.ToolCalls {
				args := strings.TrimSpace(string(call.Arguments))
				if args == "" {
					args = "{}"
				}
				input = append(input, map[string]any{
					"type":      "function_call",
					"call_id":   call.ID,
					"name":      call.Name,
					"arguments": args,
				})
			}
		default:
			role := string(msg.Role)
			if role == "" {
				role = "user"
			}
			input = append(input, map[string]string{
				"role":    role,
				"content": msg.Content,
			})
		}
	}
	return input
}

func (b responsesBody) stopReason() string {
	if b.IncompleteDetails != nil && strings.TrimSpace(b.IncompleteDetails.Reason) != "" {
		return b.IncompleteDetails.Reason
	}
	if b.Status == "incomplete" {
		return "incomplete"
	}
	return ""
}

type responsesBody struct {
	Model             string `json:"model"`
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		CallID    string `json:"call_id"`
		Arguments string `json:"arguments"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}
