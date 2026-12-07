package api

import (
	"net/http"
	"strings"

	"logsentinel/internal/grafana"
	"logsentinel/internal/model"
)

func (s *Server) handleListMetricDatasources(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	ds, err := client.ListMetricDatasources(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (s *Server) handleImportGrafanaDashboard(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	var req struct {
		DashboardURL string `json:"dashboard_url"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	client := grafana.NewClientFromConnection(conn)
	res, err := client.GetDashboardPanels(r.Context(), req.DashboardURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListMonitors(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if projectID == "" {
		projectID = r.URL.Query().Get("project_id")
	}
	list, err := s.store.ListMetricMonitors(r.Context(), projectID)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateMonitor(w http.ResponseWriter, r *http.Request) {
	var req model.MetricMonitor
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ProjectID = r.PathValue("id")
	if msg := validateMonitor(req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	created, err := s.store.CreateMetricMonitor(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleBatchCreateMonitors(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req struct {
		Monitors []model.MetricMonitor `json:"monitors"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if len(req.Monitors) == 0 {
		writeError(w, http.StatusBadRequest, "monitors array is empty")
		return
	}
	created := make([]model.MetricMonitor, 0, len(req.Monitors))
	for _, m := range req.Monitors {
		m.ProjectID = projectID
		if msg := validateMonitor(m); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		c, err := s.store.CreateMetricMonitor(r.Context(), m)
		if err != nil {
			mapStoreError(w, err)
			return
		}
		created = append(created, c)
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateMonitor(w http.ResponseWriter, r *http.Request) {
	var req model.MetricMonitor
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = r.PathValue("id")
	if msg := validateMonitor(req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	updated, err := s.store.UpdateMetricMonitor(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteMonitor(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteMetricMonitor(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCheckMonitor(w http.ResponseWriter, r *http.Request) {
	analyze := r.URL.Query().Get("analyze") != "false"
	res, err := s.scheduler.CheckMetricMonitor(r.Context(), r.PathValue("id"), analyze)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func validateMonitor(m model.MetricMonitor) string {
	if strings.TrimSpace(m.Name) == "" {
		return "name is required"
	}
	if strings.TrimSpace(m.DatasourceUID) == "" {
		return "datasource_uid is required"
	}
	if strings.TrimSpace(m.PromQLQuery) == "" {
		return "promql_query is required"
	}
	return ""
}
