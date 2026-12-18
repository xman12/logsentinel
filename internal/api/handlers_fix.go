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

	checkout, err := s.repos.BeginFixBranch(ctx, project.ID, project.GitLabRepoURL, project.GitLabToken, project.GitBranch, fixBranchName(inc.ID))
	if err != nil {
		fail(err.Error())
		return
	}
	deleteBranch := true
	defer func() {
		checkout.Cleanup(context.Background(), deleteBranch)
	}()

	outcome, err := fixagent.Run(ctx, provider, profile, checkout.Handle(), inc)
	if err != nil {
		fail(err.Error())
		return
	}
	s.recordFixUsage(ctx, project, profile, inc.ID, outcome)

	summary := strings.TrimSpace(outcome.Summary)
	if summary == "" {
		summary = "Агент подготовил исправление."
	}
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
