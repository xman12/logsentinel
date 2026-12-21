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

// ChooseByCause picks a repository from the root-cause text when no chat model
// is available, for example a Codex CLI profile.
func ChooseByCause(inc model.Incident, candidates []RepoCandidate, fallbackID string) Choice {
	if len(candidates) == 0 {
		return Choice{}
	}
	if fallbackID == "" {
		fallbackID = candidates[0].ID
	}
	if len(candidates) == 1 {
		return Choice{ProjectID: candidates[0].ID, Reason: "других связанных репозиториев нет"}
	}
	id, reason := alignChoiceWithCause(authorityText(inc), candidates, fallbackID, "правка в проекте с логом")
	if id == "" {
		id = fallbackID
	}
	if strings.TrimSpace(reason) == "" {
		reason = "правка в проекте с логом"
	}
	return Choice{ProjectID: id, Reason: reason}
}

// CodexPrompt is the task given to `codex exec` inside the fix worktree.
func CodexPrompt(profile model.LLMProfile, inc model.Incident, repoNote string) string {
	return userPrompt(profile, inc, repoNote) + `

You are already in the repository checkout that should be changed.
Edit the files needed for this incident. Do not commit, do not push, and do not change git config.
When the edit is ready, reply with a short Russian summary of what changed.
If you cannot fix it safely, do not change files and explain why in Russian.`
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
	req, _ := llm.FitRequest(llm.ChatRequest{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: chooseSystemPrompt},
			{Role: llm.RoleUser, Content: chooseUserPrompt(profile, inc, candidates)},
		},
		Temperature: 0,
		MaxTokens:   400,
	}, llm.EffectiveContextWindow(profile))
	resp, err := provider.Chat(ctx, req)
	if err != nil {
		return Choice{}, err
	}
	id, reason := parseChoice(resp.Content, candidates, fallbackID)
	id, reason = alignChoiceWithCause(authorityText(inc), candidates, id, reason)
	return Choice{
		ProjectID: id,
		Reason:    reason,
		Usage:     resp.Usage,
		Calls:     1,
	}, nil
}

const chooseSystemPrompt = `You choose which repository a coding agent should patch.
The "Root cause" section is the finished investigation and decides which service owns the defect.
Follow it even when the log, a stack frame, or a class name also exists in the service that emitted the log.
Do not choose the logging repository only because a mentioned type is implemented there.
If the root cause says the defect is in another candidate, choose that candidate.
Pick exactly one candidate id. Reply with JSON only: {"project_id":"...","reason":"..."}.
The reason is one Russian sentence that quotes the owning service from the root cause.`

func chooseUserPrompt(profile model.LLMProfile, inc model.Incident, candidates []RepoCandidate) string {
	logText := inc.RawLog
	if profile.ScrubPII {
		logText = scrubber.Scrub(logText)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Log project (this only shows where the line was written): %s\nSeverity: %s\nSummary: %s\n\n", inc.ProjectName, inc.Severity, strings.TrimSpace(inc.Summary))
	b.WriteString("Root cause (primary source — choose the repository this analysis names):\n")
	if cause := strings.TrimSpace(inc.RootCause); cause != "" {
		b.WriteString(truncate(cause, 8000))
	} else {
		b.WriteString("(empty)")
	}
	b.WriteString("\n")
	if len(inc.RecommendedActions) > 0 {
		b.WriteString("\nRecommended actions:\n")
		for _, act := range inc.RecommendedActions {
			act = strings.TrimSpace(act)
			if act != "" {
				fmt.Fprintf(&b, "- %s\n", truncate(act, 500))
			}
		}
	}
	if logText != "" {
		fmt.Fprintf(&b, "\nLog (secondary, do not let a class name here override the root cause):\n%s\n", truncate(logText, 2000))
	}
	b.WriteString("\nCandidates:\n")
	for _, c := range candidates {
		fmt.Fprintf(&b, "- id: %s\n  name: %s\n  repo: %s\n  logs: %s\n", c.ID, c.Name, c.Repo, c.Query)
	}
	return b.String()
}

func authorityText(inc model.Incident) string {
	var b strings.Builder
	b.WriteString(inc.RootCause)
	for _, act := range inc.RecommendedActions {
		b.WriteString("\n")
		b.WriteString(act)
	}
	return b.String()
}

// alignChoiceWithCause keeps the model choice unless the investigation names
// another candidate more often than the chosen one.
func alignChoiceWithCause(cause string, candidates []RepoCandidate, chosenID, chosenReason string) (string, string) {
	folded := strings.ToLower(cause)
	bestID, bestName := "", ""
	best, chosenScore, ties := 0, 0, 0
	for _, c := range candidates {
		n := candidateHits(folded, c)
		if c.ID == chosenID {
			chosenScore = n
		}
		if n > best {
			best, bestID, bestName, ties = n, c.ID, c.Name, 1
		} else if n == best && n > 0 {
			ties++
		}
	}
	if best == 0 || ties != 1 || bestID == chosenID || best <= chosenScore {
		return chosenID, chosenReason
	}
	reason := fmt.Sprintf("Разбор причины указывает на «%s»", bestName)
	if chosenReason != "" {
		reason += ". Модель сначала выбрала другой репозиторий: " + chosenReason
	}
	return bestID, reason
}

func candidateHits(folded string, c RepoCandidate) int {
	n := countToken(folded, c.Name)
	if base := repoBase(c.Repo); base != "" && !strings.EqualFold(base, c.Name) {
		n += countToken(folded, base)
	}
	return n
}

func repoBase(repo string) string {
	repo = strings.TrimSpace(repo)
	repo = strings.TrimSuffix(repo, ".git")
	repo = strings.TrimRight(repo, "/")
	if i := strings.LastIndexAny(repo, "/\\"); i >= 0 {
		repo = repo[i+1:]
	}
	return repo
}

func countToken(hay, needle string) int {
	needle = strings.ToLower(strings.TrimSpace(needle))
	if len([]rune(needle)) < 4 {
		return 0
	}
	n := 0
	from := 0
	for {
		i := strings.Index(hay[from:], needle)
		if i < 0 {
			break
		}
		i += from
		end := i + len(needle)
		if leftEdge(hay, i) && rightEdge(hay, end) {
			n++
		}
		from = end
	}
	return n
}

func leftEdge(s string, i int) bool {
	if i <= 0 {
		return true
	}
	return !isNameByte(s[i-1])
}

func rightEdge(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	return !isNameByte(s[i])
}

func isNameByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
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
