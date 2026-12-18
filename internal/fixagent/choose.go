package fixagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/scrubber"
)

// RepoCandidate is a repository that may own the code behind an incident.
type RepoCandidate struct {
	ID    string
	Name  string
	Repo  string
	Query string
}

// Choice is the repository the fix branch should be created in.
type Choice struct {
	ProjectID string
	Reason    string
	Usage     llm.Usage
	Calls     int
}

// ChooseProject picks the repository to edit. A single candidate is returned
// without a model call. An unusable model answer falls back to fallbackID.
func ChooseProject(ctx context.Context, provider llm.Provider, profile model.LLMProfile, inc model.Incident, candidates []RepoCandidate, fallbackID string) (Choice, error) {
	if len(candidates) == 0 {
		return Choice{}, fmt.Errorf("нет репозитория для исправления")
	}
	if fallbackID == "" {
		fallbackID = candidates[0].ID
	}
	if len(candidates) == 1 {
		return Choice{ProjectID: candidates[0].ID, Reason: "других связанных репозиториев нет"}, nil
	}
	resp, err := provider.Chat(ctx, llm.ChatRequest{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: chooseSystemPrompt},
			{Role: llm.RoleUser, Content: chooseUserPrompt(profile, inc, candidates)},
		},
		Temperature: 0,
		MaxTokens:   400,
	})
	if err != nil {
		return Choice{}, err
	}
	id, reason := parseChoice(resp.Content, candidates, fallbackID)
	return Choice{
		ProjectID: id,
		Reason:    reason,
		Usage:     resp.Usage,
		Calls:     1,
	}, nil
}

const chooseSystemPrompt = `You choose which repository a coding agent should patch.
The log may come from one service while the bug is in another service it calls.
Pick exactly one candidate id. Reply with JSON only: {"project_id":"...","reason":"..."}.
The reason is one Russian sentence explaining why that repository owns the fix.`

func chooseUserPrompt(profile model.LLMProfile, inc model.Incident, candidates []RepoCandidate) string {
	logText := inc.RawLog
	if profile.ScrubPII {
		logText = scrubber.Scrub(logText)
	}
	logText = truncate(logText, 4000)
	var b strings.Builder
	fmt.Fprintf(&b, "Log project: %s\nSeverity: %s\nSummary: %s\n", inc.ProjectName, inc.Severity, strings.TrimSpace(inc.Summary))
	if cause := strings.TrimSpace(inc.RootCause); cause != "" {
		fmt.Fprintf(&b, "Root cause:\n%s\n", truncate(cause, 1500))
	}
	if logText != "" {
		fmt.Fprintf(&b, "\nLog:\n%s\n", logText)
	}
	b.WriteString("\nCandidates:\n")
	for _, c := range candidates {
		fmt.Fprintf(&b, "- id: %s\n  name: %s\n  repo: %s\n  logs: %s\n", c.ID, c.Name, c.Repo, c.Query)
	}
	return b.String()
}

func parseChoice(content string, candidates []RepoCandidate, fallbackID string) (string, string) {
	allowed := map[string]struct{}{}
	for _, c := range candidates {
		allowed[c.ID] = struct{}{}
	}
	raw := strings.TrimSpace(content)
	if i := strings.Index(raw, "{"); i >= 0 {
		if j := strings.LastIndex(raw, "}"); j > i {
			raw = raw[i : j+1]
		}
	}
	var parsed struct {
		ProjectID string `json:"project_id"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fallbackID, "модель не выбрала репозиторий, правка в проекте с логом"
	}
	if _, ok := allowed[parsed.ProjectID]; !ok {
		return fallbackID, "модель указала неизвестный проект, правка в проекте с логом"
	}
	reason := strings.TrimSpace(parsed.Reason)
	if reason == "" {
		reason = "выбран по тексту инцидента"
	}
	return parsed.ProjectID, reason
}
