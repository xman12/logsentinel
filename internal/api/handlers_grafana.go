package api

import (
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/grafana"
	"logsentinel/internal/model"
)

func (s *Server) handleListGrafana(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListGrafanaConnections(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateGrafana(w http.ResponseWriter, r *http.Request) {
	var req model.GrafanaConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.BaseURL) == "" {
		writeError(w, http.StatusBadRequest, "name and base_url are required")
		return
	}
	if req.AuthType == model.GrafanaAuthBasic && strings.TrimSpace(req.Username) == "" {
		writeError(w, http.StatusBadRequest, "username is required for basic auth")
		return
	}
	created, err := s.store.CreateGrafanaConnection(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	created.APIToken = ""
	created.Password = ""
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateGrafana(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req model.GrafanaConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = id
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.BaseURL) == "" {
		writeError(w, http.StatusBadRequest, "name and base_url are required")
		return
	}
	updated, err := s.store.UpdateGrafanaConnection(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	updated.APIToken = ""
	updated.Password = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteGrafana(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteGrafanaConnection(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestGrafanaDirect(w http.ResponseWriter, r *http.Request) {
	var req model.GrafanaConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	client := grafana.NewClientFromConnection(req)
	ds, err := client.TestConnection(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "loki_datasources": ds})
}

func (s *Server) handleTestGrafanaSaved(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	ds, err := client.TestConnection(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "loki_datasources": ds})
}

func (s *Server) handleListGrafanaDatasources(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	ds, err := client.ListLokiDatasources(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (s *Server) handleListLokiLabels(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	labels, err := client.ListLokiLabels(r.Context(), r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, labels)
}

func (s *Server) handleListLokiLabelValues(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	values, err := client.ListLokiLabelValues(r.Context(), r.PathValue("uid"), r.PathValue("label"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, values)
}

func (s *Server) handlePreviewLokiQuery(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	var req struct {
		LogQL           string `json:"logql"`
		LookbackMinutes int    `json:"lookback_minutes"`
		Limit           int    `json:"limit"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.LogQL) == "" {
		writeError(w, http.StatusBadRequest, "logql is required")
		return
	}
	if req.LookbackMinutes <= 0 {
		req.LookbackMinutes = 60
	}
	if req.Limit <= 0 || req.Limit > 50 {
		req.Limit = 10
	}

	client := grafana.NewClientFromConnection(conn)
	end := time.Now().UTC()
	start := end.Add(-time.Duration(req.LookbackMinutes) * time.Minute)
	entries, err := client.QueryRange(r.Context(), r.PathValue("uid"), req.LogQL, start, end, req.Limit)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(entries), "entries": entries})
}
