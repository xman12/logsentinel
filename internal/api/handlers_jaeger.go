package api

import (
	"net/http"
	"strings"

	"logsentinel/internal/grafana"
	"logsentinel/internal/model"
)

func (s *Server) handleListJaegerDatasources(w http.ResponseWriter, r *http.Request) {
	client, err := s.grafanaClient(r)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	ds, err := client.ListJaegerDatasources(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (s *Server) handleListJaegerServices(w http.ResponseWriter, r *http.Request) {
	client, err := s.grafanaClient(r)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	services, err := client.ListJaegerServices(r.Context(), r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, services)
}

func (s *Server) handleListJaegerOperations(w http.ResponseWriter, r *http.Request) {
	client, err := s.grafanaClient(r)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	ops, err := client.ListJaegerOperations(r.Context(), r.PathValue("uid"), r.URL.Query().Get("service"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ops)
}

func (s *Server) handleSearchJaegerTraces(w http.ResponseWriter, r *http.Request) {
	client, err := s.grafanaClient(r)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	var req struct {
		Service         string `json:"service"`
		Operation       string `json:"operation"`
		Tags            string `json:"tags"`
		LookbackMinutes int    `json:"lookback_minutes"`
		Limit           int    `json:"limit"`
		ErrorsOnly      bool   `json:"errors_only"`
		TraceID         string `json:"trace_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	uid := r.PathValue("uid")
	if id := strings.TrimSpace(req.TraceID); id != "" {
		detail, err := client.GetJaegerTrace(r.Context(), uid, id)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"traces": []model.TraceSummary{detail.TraceSummary},
			"trace":  detail,
		})
		return
	}
	traces, err := client.SearchJaegerTraces(r.Context(), uid, model.TraceSearchQuery{
		Service:         req.Service,
		Operation:       req.Operation,
		Tags:            req.Tags,
		LookbackMinutes: req.LookbackMinutes,
		Limit:           req.Limit,
		ErrorsOnly:      req.ErrorsOnly,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "traces": traces})
}

func (s *Server) handleGetJaegerTrace(w http.ResponseWriter, r *http.Request) {
	client, err := s.grafanaClient(r)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	detail, err := client.GetJaegerTrace(r.Context(), r.PathValue("uid"), r.PathValue("traceID"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) grafanaClient(r *http.Request) (*grafana.Client, error) {
	conn, err := s.store.GetGrafanaConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		return nil, err
	}
	return grafana.NewClientFromConnection(conn), nil
}
