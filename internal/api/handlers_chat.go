package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/investigator"
	"logsentinel/internal/model"
)

func (s *Server) handleListChatSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.store.ListChatSessions(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	for i := range sessions {
		if sessions[i].Status == "running" {
			if _, active := s.chatRuns.Load(sessions[i].ID); !active {
				_ = s.store.SetChatSessionState(r.Context(), sessions[i].ID, "idle", "", nil, "")
				sessions[i].Status = "idle"
				sessions[i].StatusText = ""
				sessions[i].LiveSteps = []model.AgentStep{}
			}
		}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleCreateChatSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title           string   `json:"title"`
		ProjectID       string   `json:"project_id"`
		ExtraProjectIDs []string `json:"extra_project_ids"`
		LLMProfileID    string   `json:"llm_profile_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	if req.ProjectID == "" {
		writeError(w, http.StatusBadRequest, "project_id is required")
		return
	}
	project, err := s.store.GetProject(r.Context(), req.ProjectID, false)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	profileID := strings.TrimSpace(req.LLMProfileID)
	if profileID == "" {
		profileID = project.LLMProfileID
	}
	if profileID != "" {
		if _, err := s.store.GetLLMProfile(r.Context(), profileID, false); err != nil {
			writeError(w, http.StatusBadRequest, "профиль LLM не найден")
			return
		}
	}
	if !s.relatedProjectsExist(w, r, project.ID, req.ExtraProjectIDs) {
		return
	}

	created, err := s.store.CreateChatSession(r.Context(), model.ChatSession{
		Title:           req.Title,
		ProjectID:       project.ID,
		ExtraProjectIDs: req.ExtraProjectIDs,
		LLMProfileID:    profileID,
	})
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.ChatSessionDetail{
		ChatSession: created,
		Messages:    []model.ChatMessage{},
	})
}

func (s *Server) handleGetChatSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	detail, err := s.store.GetChatSessionDetail(r.Context(), id)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	if detail.Status == "running" {
		if _, active := s.chatRuns.Load(id); !active {
			_ = s.store.SetChatSessionState(r.Context(), id, "idle", "", nil, "")
			detail.Status = "idle"
			detail.StatusText = ""
			detail.LiveSteps = []model.AgentStep{}
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleUpdateChatSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Title           string   `json:"title"`
		ProjectID       string   `json:"project_id"`
		ExtraProjectIDs []string `json:"extra_project_ids"`
		LLMProfileID    string   `json:"llm_profile_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.ProjectID) != "" {
		if _, err := s.store.GetProject(r.Context(), req.ProjectID, false); err != nil {
			writeError(w, http.StatusBadRequest, "проект не найден")
			return
		}
	}
	if strings.TrimSpace(req.LLMProfileID) != "" {
		if _, err := s.store.GetLLMProfile(r.Context(), req.LLMProfileID, false); err != nil {
			writeError(w, http.StatusBadRequest, "профиль LLM не найден")
			return
		}
	}
	if req.ExtraProjectIDs != nil && !s.relatedProjectsExist(w, r, req.ProjectID, req.ExtraProjectIDs) {
		return
	}
	updated, err := s.store.UpdateChatSession(r.Context(), id, req.Title, req.ProjectID, req.ExtraProjectIDs, req.LLMProfileID)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteChatSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if val, ok := s.chatRuns.Load(id); ok {
		if cancel, ok := val.(context.CancelFunc); ok {
			cancel()
		}
	}
	if err := s.store.DeleteChatSession(r.Context(), id); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCancelChatSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if val, ok := s.chatRuns.Load(id); ok {
		if cancel, ok := val.(context.CancelFunc); ok {
			cancel()
		}
	}
	_ = s.store.SetChatSessionState(r.Context(), id, "idle", "", nil, "")
	detail, err := s.store.GetChatSessionDetail(r.Context(), id)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleSendChatMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Content      string `json:"content"`
		LLMProfileID string `json:"llm_profile_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, "сообщение не может быть пустым")
		return
	}

	detail, err := s.store.GetChatSessionDetail(r.Context(), id)
	if err != nil {
		mapStoreError(w, err)
		return
	}

	// Optional profile override for this turn (also persisted on session).
	profileID := strings.TrimSpace(req.LLMProfileID)
	if profileID == "" {
		profileID = detail.LLMProfileID
	}
	if profileID == "" {
		if p, err := s.store.GetProject(r.Context(), detail.ProjectID, false); err == nil {
			profileID = p.LLMProfileID
		}
	}
	if profileID == "" {
		writeError(w, http.StatusBadRequest, "выберите профиль LLM для чата")
		return
	}
	profile, err := s.store.GetLLMProfile(r.Context(), profileID, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "профиль LLM не найден: "+err.Error())
		return
	}
	if profileID != detail.LLMProfileID {
		_, _ = s.store.UpdateChatSession(r.Context(), id, "", "", nil, profileID)
		detail.LLMProfileID = profileID
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	if _, loaded := s.chatRuns.LoadOrStore(id, cancel); loaded {
		cancel()
		writeError(w, http.StatusConflict, "Агент уже выполняет расследование в этом чате")
		return
	}

	// Auto-title session from the first user message.
	if len(detail.Messages) == 0 && (detail.Title == "" || detail.Title == "Новое расследование") {
		_ = s.store.SetChatSessionTitle(r.Context(), id, investigator.BuildAutoTitle(content))
	}

	history := detail.Messages
	if _, err := s.store.AppendChatMessage(r.Context(), model.ChatMessage{
		SessionID: id,
		Role:      "user",
		Content:   content,
	}); err != nil {
		s.chatRuns.Delete(id)
		cancel()
		mapStoreError(w, err)
		return
	}

	if err := s.store.SetChatSessionState(r.Context(), id, "running", "Запускаю расследование…", nil, ""); err != nil {
		s.chatRuns.Delete(id)
		cancel()
		mapStoreError(w, err)
		return
	}

	go s.executeChatTurn(ctx, cancel, detail.ChatSession, history, profile, content)

	updated, err := s.store.GetChatSessionDetail(r.Context(), id)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) executeChatTurn(
	ctx context.Context,
	cancel context.CancelFunc,
	sess model.ChatSession,
	history []model.ChatMessage,
	profile model.LLMProfile,
	userContent string,
) {
	defer func() {
		cancel()
		s.chatRuns.Delete(sess.ID)
	}()

	onStep := func(steps []model.AgentStep, statusText string) {
		_ = s.store.SetChatSessionState(context.Background(), sess.ID, "running", statusText, steps, "")
	}

	out, err := investigator.Run(ctx, investigator.RunInput{
		Store:     s.store,
		Repos:     s.repos,
		Codex:     s.codex,
		Cursor:    s.cursor,
		Session:   sess,
		History:   history,
		Profile:   profile,
		UserInput: userContent,
		OnStep:    onStep,
	})

	if out.Usage.TotalTokens > 0 || out.Calls > 0 {
		_, _ = s.store.RecordLLMUsage(context.Background(), model.LLMUsageEvent{
			ProjectID:        sess.ProjectID,
			LLMProfileID:     profile.ID,
			Model:            out.ModelUsed,
			ProviderType:     string(profile.ProviderType),
			IsLocal:          profile.IsLocal,
			Purpose:          "investigation_chat",
			PromptTokens:     out.Usage.PromptTokens,
			CompletionTokens: out.Usage.CompletionTokens,
			TotalTokens:      out.Usage.TotalTokens,
			Calls:            out.Calls,
			Estimated:        out.Usage.Estimated,
		})
	}

	if err != nil {
		if errors.Is(err, context.Canceled) {
			_, _ = s.store.AppendChatMessage(context.Background(), model.ChatMessage{
				SessionID:        sess.ID,
				Role:             "assistant",
				Content:          "Расследование остановлено пользователем.",
				Steps:            out.Steps,
				ModelUsed:        out.ModelUsed,
				PromptTokens:     out.Usage.PromptTokens,
				CompletionTokens: out.Usage.CompletionTokens,
				TotalTokens:      out.Usage.TotalTokens,
				Calls:            out.Calls,
				TokensEstimated:  out.Usage.Estimated,
			})
			_ = s.store.SetChatSessionState(context.Background(), sess.ID, "idle", "", nil, "")
			return
		}
		s.logger.Error("investigation chat failed", "session", sess.ID, "err", err)
		_, _ = s.store.AppendChatMessage(context.Background(), model.ChatMessage{
			SessionID:        sess.ID,
			Role:             "assistant",
			Content:          "Не удалось завершить расследование: " + err.Error(),
			Steps:            out.Steps,
			ModelUsed:        out.ModelUsed,
			PromptTokens:     out.Usage.PromptTokens,
			CompletionTokens: out.Usage.CompletionTokens,
			TotalTokens:      out.Usage.TotalTokens,
			Calls:            out.Calls,
			TokensEstimated:  out.Usage.Estimated,
			Error:            err.Error(),
		})
		_ = s.store.SetChatSessionState(context.Background(), sess.ID, "error", "", nil, err.Error())
		return
	}

	_, _ = s.store.AppendChatMessage(context.Background(), model.ChatMessage{
		SessionID:        sess.ID,
		Role:             "assistant",
		Content:          out.Answer,
		Steps:            out.Steps,
		ModelUsed:        out.ModelUsed,
		PromptTokens:     out.Usage.PromptTokens,
		CompletionTokens: out.Usage.CompletionTokens,
		TotalTokens:      out.Usage.TotalTokens,
		Calls:            out.Calls,
		TokensEstimated:  out.Usage.Estimated,
	})
	_ = s.store.SetChatSessionState(context.Background(), sess.ID, "idle", "", nil, "")
}
