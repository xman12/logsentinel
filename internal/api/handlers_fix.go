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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	fail := func(msg string) {
		s.logger.Error("incident fix failed", "incident", incidentID, "err", msg)
		_, _ = s.store.SetIncidentFix(context.Background(), incidentID, model.IncidentFix{
			Status: "error",
			Error:  msg,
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
	provider, err := llm.NewProviderFromProfile(profile)
	if err != nil {
		fail(err.Error())
		return
	}

	target, choice := s.chooseFixTarget(ctx, provider, profile, project, inc)
	if choice.Calls > 0 {
		s.recordFixUsage(ctx, project, profile, inc.ID, fixagent.Outcome{Usage: choice.Usage, Calls: choice.Calls})
	}
	editProfile, editProvider := s.fixEditor(ctx, profile, provider, target)

	checkout, err := s.repos.BeginFixBranch(ctx, target.ID, target.GitLabRepoURL, target.GitLabToken, target.GitBranch, fixBranchName(inc.ID))
	if err != nil {
		fail(err.Error())
		return
	}
	deleteBranch := true
	defer func() {
		checkout.Cleanup(context.Background(), deleteBranch)
	}()

	note := fmt.Sprintf("Create the fix in repository %s (%s).", target.Name, target.GitLabRepoURL)
	if target.ID != project.ID {
		note = fmt.Sprintf("The log was emitted by %q. This checkout is %q (%s). Change the code here, not in the logging service.", project.Name, target.Name, target.GitLabRepoURL)
	}
	outcome, err := fixagent.Run(ctx, editProvider, editProfile, checkout.Handle(), inc, note)
	if err != nil {
		fail(err.Error())
		return
	}
	s.recordFixUsage(ctx, target, editProfile, inc.ID, outcome)

	summary := strings.TrimSpace(outcome.Summary)
	if summary == "" {
		summary = "Агент подготовил исправление."
	}
	summary = fmt.Sprintf("Ветка в проекте «%s»: %s\n\n%s", target.Name, choice.Reason, summary)
	message := fmt.Sprintf("fix: %s\n\nLogSentinel incident %s", firstLine(summary), inc.ID)
	sha, empty, err := checkout.Commit(ctx, message)
	if err != nil {
		fail(err.Error())
		return
	}
	if empty {
		fail("Агент не изменил файлы. " + summary)
		return
	}

	fixURL := ""
	if checkout.Pushes() {
		if err := checkout.Push(ctx); err != nil {
			summary += "\n\nВетка создана в клоне, но push не удался: " + err.Error()
		} else {
			fixURL = checkout.BranchURL()
		}
	}

	deleteBranch = false
	_, err = s.store.SetIncidentFix(ctx, inc.ID, model.IncidentFix{
		Status:  "done",
		Branch:  checkout.Branch,
		Commit:  sha,
		Summary: summary,
		URL:     fixURL,
	})
	if err != nil {
		s.logger.Error("save incident fix result", "incident", incidentID, "err", err)
	}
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
