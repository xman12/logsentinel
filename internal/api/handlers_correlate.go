package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/grafana"
	"logsentinel/internal/logql"
	"logsentinel/internal/model"
	"logsentinel/internal/traceid"
)

func (s *Server) handleCorrelateProjectLog(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RawLog          string            `json:"raw_log"`
		Labels          map[string]string `json:"labels"`
		TraceID         string            `json:"trace_id"`
		LookbackMinutes int               `json:"lookback_minutes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	project, err := s.store.GetProject(r.Context(), r.PathValue("id"), false)
	if err != nil {
		mapStoreError(w, err)
		return
	}

	ids := traceid.Extract(req.RawLog, req.Labels)
	if id := normalizeTraceID(req.TraceID); id != "" {
		ids = prependUnique(ids, id)
	}
	link := model.TraceLogLink{OK: true, TraceIDs: ids, Projects: []model.ProjectLogHits{}}
	if len(ids) == 0 {
		link.Error = "в логе не найден trace id"
		writeJSON(w, http.StatusOK, link)
		return
	}

	lookback := clampLookback(req.LookbackMinutes)
	chosen := ids[0]
	client, err := s.grafanaClientFor(r.Context(), project.GrafanaConnectionID)
	if err != nil {
		link.Error = err.Error()
		writeJSON(w, http.StatusOK, link)
		return
	}
	if dsList, dsErr := client.ListJaegerDatasources(r.Context()); dsErr != nil {
		link.Error = dsErr.Error()
	} else {
		for _, id := range ids {
			detail, uid, name, found := s.findJaegerTrace(r.Context(), client, dsList, id)
			if !found {
				continue
			}
			chosen = id
			link.Trace = &detail
			link.JaegerUID = uid
			link.JaegerName = name
			break
		}
		if link.Trace == nil && link.Error == "" {
			link.Error = "трейс не найден в Jaeger"
		}
	}
	link.TraceID = chosen
	hits := s.searchProjectLogsByText(r.Context(), client, project, chosen, lookback, 40)
	link.Projects = []model.ProjectLogHits{hits}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) handleCorrelateTraceLogs(w http.ResponseWriter, r *http.Request) {
	traceID := normalizeTraceID(r.PathValue("traceID"))
	if traceID == "" {
		writeError(w, http.StatusBadRequest, "trace id is required")
		return
	}
	var req struct {
		LookbackMinutes int `json:"lookback_minutes"`
	}
	_ = decodeJSON(r, &req)
	lookback := clampLookback(req.LookbackMinutes)

	grafanaID := r.PathValue("id")
	client, err := s.grafanaClientFor(r.Context(), grafanaID)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	link := model.TraceLogLink{
		OK:       true,
		TraceIDs: []string{traceID},
		TraceID:  traceID,
		Projects: []model.ProjectLogHits{},
	}
	n := 0
	for _, project := range projects {
		if project.GrafanaConnectionID != grafanaID {
			continue
		}
		if n >= 8 {
			break
		}
		n++
		link.Projects = append(link.Projects, s.searchProjectLogsByText(r.Context(), client, project, traceID, lookback, 20))
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) grafanaClientFor(ctx context.Context, grafanaID string) (*grafana.Client, error) {
	conn, err := s.store.GetGrafanaConnection(ctx, grafanaID, true)
	if err != nil {
		return nil, err
	}
	return grafana.NewClientFromConnection(conn), nil
}

func (s *Server) findJaegerTrace(ctx context.Context, client *grafana.Client, ds []model.LokiDatasource, traceID string) (model.TraceDetail, string, string, bool) {
	var last error
	for _, item := range ds {
		detail, err := client.GetJaegerTrace(ctx, item.UID, traceID)
		if err == nil && detail.TraceID != "" {
			return detail, item.UID, item.Name, true
		}
		last = err
	}
	_ = last
	return model.TraceDetail{}, "", "", false
}

func (s *Server) searchProjectLogsByText(ctx context.Context, client *grafana.Client, project model.Project, text string, lookbackMin, limit int) model.ProjectLogHits {
	hits := model.ProjectLogHits{
		ProjectID:   project.ID,
		ProjectName: project.Name,
		Entries:     []model.LogEntry{},
	}
	query, err := logql.BuildSearch(project.LogQLQuery, text, "contains", true)
	if err != nil {
		hits.Error = err.Error()
		return hits
	}
	hits.LogQL = query
	end := time.Now().UTC()
	start := end.Add(-time.Duration(lookbackMin) * time.Minute)
	entries, err := client.QueryRange(ctx, project.LokiDatasourceUID, query, start, end, limit)
	if err != nil {
		hits.Error = err.Error()
		return hits
	}
	if entries == nil {
		entries = []model.LogEntry{}
	}
	hits.Entries = entries
	return hits
}

func clampLookback(minutes int) int {
	if minutes <= 0 {
		return 360
	}
	if minutes > 24*60 {
		return 24 * 60
	}
	return minutes
}

func normalizeTraceID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) != 16 && len(id) != 32 {
		return ""
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return id
}

func prependUnique(ids []string, id string) []string {
	out := []string{id}
	for _, existing := range ids {
		if existing == id {
			continue
		}
		out = append(out, existing)
	}
	if len(out) > 3 {
		return out[:3]
	}
	return out
}
