package api

import (
	"net/http"
	"strconv"

	"logsentinel/internal/model"
)

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := model.IncidentFilter{
		ProjectID: q.Get("project_id"),
		Status:    q.Get("status"),
		Severity:  q.Get("severity"),
		Search:    q.Get("search"),
	}
	if v := q.Get("needs_action"); v != "" {
		b := v == "true" || v == "1"
		filter.NeedsAction = &b
	}
	if v := q.Get("limit"); v != "" {
		filter.Limit, _ = strconv.Atoi(v)
	}
	if v := q.Get("offset"); v != "" {
		filter.Offset, _ = strconv.Atoi(v)
	}
	list, err := s.store.ListIncidents(r.Context(), filter)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleIncidentStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetIncidentStats(r.Context(), r.URL.Query().Get("project_id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleGetIncident(w http.ResponseWriter, r *http.Request) {
	inc, err := s.store.GetIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleUpdateIncidentStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status model.IncidentStatus `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	switch req.Status {
	case model.IncidentStatusOpen, model.IncidentStatusIgnored, model.IncidentStatusResolved:
	default:
		writeError(w, http.StatusBadRequest, "status must be open, ignored, or resolved")
		return
	}
	if err := s.store.UpdateIncidentStatus(r.Context(), r.PathValue("id"), req.Status); err != nil {
		mapStoreError(w, err)
		return
	}
	inc, err := s.store.GetIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleReanalyzeIncident(w http.ResponseWriter, r *http.Request) {
	inc, err := s.scheduler.ReanalyzeIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleDeleteIncident(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteIncident(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
