package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/fixagent"
	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

func (s *Server) handleStartIncidentFix(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, loaded := s.fixRuns.LoadOrStore(id, struct{}{}); loaded {
		writeError(w, http.StatusConflict, "Исправление этого инцидента уже выполняется")
		return
	}

	inc, err := s.store.GetIncident(r.Context(), id)
	if err != nil {
		s.fixRuns.Delete(id)
		mapStoreError(w, err)
		return
	}
	if strings.TrimSpace(inc.ProjectID) == "" {
		s.fixRuns.Delete(id)
		writeError(w, http.StatusBadRequest, "У инцидента нет проекта с репозиторием")
		return
	}

	running, err := s.store.SetIncidentFix(r.Context(), id, model.IncidentFix{Status: "running"})
	if err != nil {
		s.fixRuns.Delete(id)
		mapStoreError(w, err)
		return
	}

	go s.executeIncidentFix(id)
	writeJSON(w, http.StatusAccepted, running)
}

func (s *Server) executeIncidentFix(incidentID string) {
	defer s.fixRuns.Delete(incidentID)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()

	var (
		branch   string
		decision string
		steps    []model.AgentStep
	)
	publish := func(statusLine string) {
		_, _ = s.store.SetIncidentFix(context.Background(), incidentID, model.IncidentFix{
			Status:  "running",
			Branch:  branch,
			Summary: formatFixLog(decision, branch, steps, statusLine),
		})
	}
	fail := func(msg string) {
		s.logger.Error("incident fix failed", "incident", incidentID, "err", msg)
		_, _ = s.store.SetIncidentFix(context.Background(), incidentID, model.IncidentFix{
			Status:  "error",
			Branch:  branch,
			Summary: formatFixLog(decision, branch, steps, ""),
			Error:   msg,
		})
	}

	inc, err := s.store.GetIncident(ctx, incidentID)
	if err != nil {
		fail(err.Error())
		return
	}
	project, err := s.store.GetProject(ctx, inc.ProjectID, true)
	if err != nil {
		fail(err.Error())
		return
	}
	profileID := strings.TrimSpace(project.FixLLMProfileID)
	if profileID == "" {
		profileID = project.LLMProfileID
	}
	profile, err := s.store.GetLLMProfile(ctx, profileID, true)
	if err != nil {
		if project.FixLLMProfileID != "" {
			fail("профиль LLM для исправления не найден: " + err.Error())
		} else {
			fail("у проекта нет профиля LLM: " + err.Error())
		}
		return
	}
	var provider llm.Provider
	if !profile.ProviderType.IsCLI() {
		provider, err = llm.NewProviderFromProfile(profile)
		if err != nil {
			fail(err.Error())
			return
		}
	}

	publish("Смотрю разбор причины и выбираю репозиторий")
	target, choice := s.chooseForFix(ctx, provider, profile, project, inc)
	if choice.Calls > 0 {
		s.recordFixUsage(ctx, project, profile, inc.ID, fixagent.Outcome{Usage: choice.Usage, Calls: choice.Calls})
	}
	editProfile, editProvider := s.fixEditor(ctx, profile, provider, target)
	decision = fmt.Sprintf("Репозиторий «%s»: %s", target.Name, choice.Reason)
	publish("Создаю ветку")

	checkout, err := s.repos.BeginFixBranch(ctx, target.ID, target.GitLabRepoURL, target.GitLabToken, target.GitBranch, fixBranchName(inc.ID))
	if err != nil {
		fail(err.Error())
		return
	}
	deleteBranch := true
	defer func() {
		checkout.Cleanup(context.Background(), deleteBranch)
	}()

	branch = checkout.Branch
	publish("Агент читает код и готовит правку")
	note := fmt.Sprintf("The root cause analysis already decided the defect belongs in %s (%s). Follow that analysis. Edit this checkout.", target.Name, target.GitLabRepoURL)
	if target.ID != project.ID {
		note = fmt.Sprintf("The log was emitted by %q, but the root cause analysis says the defect belongs in %q (%s). Follow the root cause. Change the code in this checkout, not in the logging service.", project.Name, target.Name, target.GitLabRepoURL)
	}
	var outcome fixagent.Outcome
	if editProfile.ProviderType == model.LLMProviderCodexCLI {
		if s.codex == nil {
			fail("Codex CLI не настроен")
			return
		}
		publish("Codex читает репозиторий и готовит правку")
		result, runErr := s.codex.Edit(ctx, checkout.Dir, editProfile.Model, fixagent.CodexPrompt(editProfile, inc, note), func(next []model.AgentStep) {
			steps = next
			publish("Codex выполняет шаг " + fmt.Sprint(len(steps)))
		})
		outcome = fixagent.Outcome{Summary: result.Summary, Usage: result.Usage, Calls: result.Calls}
		err = runErr
	} else if editProfile.ProviderType == model.LLMProviderCursorCLI {
		if s.cursor == nil {
			fail("Cursor CLI не настроен")
			return
		}
		publish("Cursor читает репозиторий и готовит правку")
		result, runErr := s.cursor.Edit(ctx, checkout.Dir, editProfile.Model, fixagent.CodexPrompt(editProfile, inc, note), func(next []model.AgentStep) {
			steps = next
			publish("Cursor выполняет шаг " + fmt.Sprint(len(steps)))
		})
		outcome = fixagent.Outcome{Summary: result.Summary, Usage: result.Usage, Calls: result.Calls}
		err = runErr
	} else {
		if editProvider == nil {
			editProvider, err = llm.NewProviderFromProfile(editProfile)
			if err != nil {
				fail(err.Error())
				return
			}
		}
		outcome, err = fixagent.Run(ctx, editProvider, editProfile, checkout.Handle(), inc, note, func(next []model.AgentStep) {
			steps = next
			publish("Агент выполняет шаг " + fmt.Sprint(len(steps)))
		})
	}
	if err != nil {
		fail(err.Error())
		return
	}
	s.recordFixUsage(ctx, target, editProfile, inc.ID, outcome)

	summary := strings.TrimSpace(outcome.Summary)
	message := fmt.Sprintf("fix: %s\n\nLogSentinel incident %s", firstLine(summary), inc.ID)
	sha, empty, err := checkout.Commit(ctx, message)
	if err != nil {
		fail(err.Error())
		return
	}
	if empty {
		if summary != "" {
			decision += "\n\n" + summary
		}
		fail(noEditReason(summary, steps))
		return
	}
	if summary == "" {
		summary = "Агент подготовил исправление."
	}
	decision = decision + "\n\n" + summary

	fixURL := ""
	if checkout.Pushes() {
		if err := checkout.Push(ctx); err != nil {
			decision += "\n\nВетка создана в клоне, но push не удался: " + err.Error()
		} else {
			fixURL = checkout.BranchURL()
		}
	}

	deleteBranch = false
	_, err = s.store.SetIncidentFix(ctx, inc.ID, model.IncidentFix{
		Status:  "done",
		Branch:  checkout.Branch,
		Commit:  sha,
		Summary: formatFixLog(decision, branch, steps, ""),
		URL:     fixURL,
	})
	if err != nil {
		s.logger.Error("save incident fix result", "incident", incidentID, "err", err)
	}
}

func (s *Server) chooseForFix(ctx context.Context, provider llm.Provider, profile model.LLMProfile, source model.Project, inc model.Incident) (model.Project, fixagent.Choice) {
	if provider != nil {
		return s.chooseFixTarget(ctx, provider, profile, source, inc)
	}
	if source.LLMProfileID != "" && source.LLMProfileID != profile.ID {
		other, err := s.store.GetLLMProfile(ctx, source.LLMProfileID, true)
		if err == nil && !other.ProviderType.IsCLI() {
			if chat, err := llm.NewProviderFromProfile(other); err == nil {
				return s.chooseFixTarget(ctx, chat, other, source, inc)
			}
		}
	}
	projects, err := s.store.ListProjects(ctx)
	fallback := fixagent.Choice{ProjectID: source.ID, Reason: "правка в проекте с логом"}
	if err != nil {
		return source, fallback
	}
	candidates := fixTargets(projects, source)
	repos := make([]fixagent.RepoCandidate, 0, len(candidates))
	for _, p := range candidates {
		repos = append(repos, fixagent.RepoCandidate{ID: p.ID, Name: p.Name, Repo: p.GitLabRepoURL, Query: p.LogQLQuery})
	}
	return s.resolveFixChoice(ctx, source, fixagent.ChooseByCause(inc, repos, source.ID))
}

func (s *Server) resolveFixChoice(ctx context.Context, source model.Project, choice fixagent.Choice) (model.Project, fixagent.Choice) {
	if choice.ProjectID == "" || choice.ProjectID == source.ID {
		if choice.ProjectID == "" {
			choice.ProjectID = source.ID
		}
		if strings.TrimSpace(choice.Reason) == "" {
			choice.Reason = "правка в проекте с логом"
		}
		return source, choice
	}
	target, err := s.store.GetProject(ctx, choice.ProjectID, true)
	if err != nil || strings.TrimSpace(target.GitLabRepoURL) == "" {
		return source, fixagent.Choice{
			ProjectID: source.ID,
			Reason:    "выбранный проект недоступен, правка в проекте с логом",
			Usage:     choice.Usage,
			Calls:     choice.Calls,
		}
	}
	return target, choice
}

func (s *Server) chooseFixTarget(ctx context.Context, provider llm.Provider, profile model.LLMProfile, source model.Project, inc model.Incident) (model.Project, fixagent.Choice) {
	fallback := fixagent.Choice{ProjectID: source.ID, Reason: "правка в проекте с логом"}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		fallback.Reason = "не удалось загрузить связанные проекты, правка в проекте с логом"
		return source, fallback
	}
	candidates := fixTargets(projects, source)
	repos := make([]fixagent.RepoCandidate, 0, len(candidates))
	for _, p := range candidates {
		repos = append(repos, fixagent.RepoCandidate{ID: p.ID, Name: p.Name, Repo: p.GitLabRepoURL, Query: p.LogQLQuery})
	}
	choice, err := fixagent.ChooseProject(ctx, provider, profile, inc, repos, source.ID)
	if err != nil {
		fallback.Reason = "не удалось выбрать репозиторий, правка в проекте с логом: " + err.Error()
		return source, fallback
	}
	if choice.ProjectID == source.ID {
		return source, choice
	}
	target, err := s.store.GetProject(ctx, choice.ProjectID, true)
	if err != nil || strings.TrimSpace(target.GitLabRepoURL) == "" {
		fallback.Reason = "выбранный проект недоступен, правка в проекте с логом"
		fallback.Usage = choice.Usage
		fallback.Calls = choice.Calls
		return source, fallback
	}
	return target, choice
}

func (s *Server) fixEditor(ctx context.Context, fallback model.LLMProfile, fallbackProvider llm.Provider, target model.Project) (model.LLMProfile, llm.Provider) {
	id := strings.TrimSpace(target.FixLLMProfileID)
	if id == "" || id == fallback.ID {
		return fallback, fallbackProvider
	}
	profile, err := s.store.GetLLMProfile(ctx, id, true)
	if err != nil {
		return fallback, fallbackProvider
	}
	if profile.ProviderType.IsCLI() {
		return profile, nil
	}
	provider, err := llm.NewProviderFromProfile(profile)
	if err != nil {
		return fallback, fallbackProvider
	}
	return profile, provider
}

func fixTargets(all []model.Project, source model.Project) []model.Project {
	want := map[string]struct{}{source.ID: {}}
	for _, id := range source.RelatedProjectIDs {
		want[strings.TrimSpace(id)] = struct{}{}
	}
	for _, p := range all {
		for _, id := range p.RelatedProjectIDs {
			if strings.TrimSpace(id) == source.ID {
				want[p.ID] = struct{}{}
			}
		}
	}
	out := []model.Project{source}
	for _, p := range all {
		if p.ID == source.ID {
			continue
		}
		if _, ok := want[p.ID]; !ok || strings.TrimSpace(p.GitLabRepoURL) == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (s *Server) recordFixUsage(ctx context.Context, project model.Project, profile model.LLMProfile, incidentID string, outcome fixagent.Outcome) {
	if outcome.Calls <= 0 && outcome.Usage.TotalTokens == 0 {
		return
	}
	modelName := profile.Model
	if modelName == "" {
		modelName = "unknown"
	}
	_, err := s.store.RecordLLMUsage(ctx, model.LLMUsageEvent{
		ProjectID:        project.ID,
		IncidentID:       incidentID,
		LLMProfileID:     profile.ID,
		Model:            modelName,
		ProviderType:     string(profile.ProviderType),
		IsLocal:          profile.IsLocal,
		Purpose:          "fix",
		PromptTokens:     outcome.Usage.PromptTokens,
		CompletionTokens: outcome.Usage.CompletionTokens,
		TotalTokens:      outcome.Usage.TotalTokens,
		Calls:            outcome.Calls,
		Estimated:        outcome.Usage.Estimated,
	})
	if err != nil {
		s.logger.Warn("record fix usage", "err", err)
	}
}

// noEditReason explains an empty commit: a failed edit, a missing edit, or the
// agent's own finish text. The generic line alone does not say what failed.
func noEditReason(summary string, steps []model.AgentStep) string {
	var failures []string
	var edits, applied int
	var last string
	for _, st := range steps {
		preview := strings.TrimSpace(st.OutputPreview)
		if preview != "" {
			last = st.Tool + ": " + firstLine(preview)
		}
		if st.Tool != "replace_in_file" && st.Tool != "write_file" {
			continue
		}
		edits++
		if strings.HasPrefix(preview, "Error:") {
			failures = append(failures, strings.TrimSpace(strings.TrimPrefix(preview, "Error:")))
			continue
		}
		if preview != "" {
			applied++
		}
	}
	var b strings.Builder
	b.WriteString("Агент не изменил файлы.")
	switch {
	case len(failures) > 0:
		b.WriteString(" Правка не применилась:")
		start := 0
		if len(failures) > 3 {
			start = len(failures) - 3
		}
		for _, failure := range failures[start:] {
			b.WriteString("\n• ")
			b.WriteString(firstLine(failure))
		}
	case edits > 0 && applied > 0:
		b.WriteString(" Инструменты сообщили об успехе, но git не видит изменений.")
	default:
		b.WriteString(" Агент не вызвал правку файла.")
	}
	if reason := strings.TrimSpace(summary); reason != "" {
		b.WriteString("\n")
		b.WriteString(clipText(reason, 500))
	} else if last != "" && len(failures) == 0 {
		b.WriteString("\nПоследний шаг: ")
		b.WriteString(last)
	}
	return b.String()
}

func clipText(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}

func formatFixLog(decision, branch string, steps []model.AgentStep, statusLine string) string {
	var b strings.Builder
	if line := strings.TrimSpace(statusLine); line != "" {
		fmt.Fprintf(&b, "Сейчас: %s\n", line)
	}
	if branch != "" {
		fmt.Fprintf(&b, "Ветка: %s\n", branch)
	}
	if text := strings.TrimSpace(decision); text != "" {
		b.WriteString(text)
		b.WriteString("\n")
	}
	if len(steps) > 0 {
		b.WriteString("\nХод агента:\n")
		for i, st := range steps {
			fmt.Fprintf(&b, "%d. %s", i+1, st.Tool)
			if input := strings.TrimSpace(st.Input); input != "" {
				fmt.Fprintf(&b, " %s", input)
			}
			b.WriteString("\n")
			if preview := strings.TrimSpace(st.OutputPreview); preview != "" {
				fmt.Fprintf(&b, "%s\n", preview)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func fixBranchName(incidentID string) string {
	id := strings.ReplaceAll(strings.TrimSpace(incidentID), "-", "")
	if len(id) > 8 {
		id = id[:8]
	}
	if id == "" {
		id = "incident"
	}
	return "fix/logsentinel-" + id
}

func firstLine(s string) string {
	text := strings.TrimSpace(s)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	runes := []rune(text)
	if len(runes) > 72 {
		text = string(runes[:72])
	}
	if text == "" {
		return "incident fix"
	}
	return text
}
