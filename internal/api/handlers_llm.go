package api

import (
	"net/http"
	"strings"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

func (s *Server) handleListLLMProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListLLMProfiles(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateLLMProfile(w http.ResponseWriter, r *http.Request) {
	var req model.LLMProfile
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Model) == "" {
		writeError(w, http.StatusBadRequest, "name and model are required")
		return
	}
	if req.ProviderType == "" {
		req.ProviderType = model.LLMProviderOpenAICompat
	}
	created, err := s.store.CreateLLMProfile(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	created.APIKey = ""
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateLLMProfile(w http.ResponseWriter, r *http.Request) {
	var req model.LLMProfile
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = r.PathValue("id")
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Model) == "" {
		writeError(w, http.StatusBadRequest, "name and model are required")
		return
	}
	updated, err := s.store.UpdateLLMProfile(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	updated.APIKey = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteLLMProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteLLMProfile(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestLLMDirect(w http.ResponseWriter, r *http.Request) {
	var req model.LLMProfile
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	provider, err := llm.NewProviderFromProfile(req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	reply, err := provider.Test(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reply": reply})
}

func (s *Server) handleTestLLMSaved(w http.ResponseWriter, r *http.Request) {
	prof, err := s.store.GetLLMProfile(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	provider, err := llm.NewProviderFromProfile(prof)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	reply, err := provider.Test(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reply": reply})
}
