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

	hint := traceid.Parse(req.RawLog, req.Labels)
	if id := normalizeTraceID(req.TraceID); id != "" {
		hint.JaegerIDs = prependUnique(hint.JaegerIDs, id)
	}
	link := model.TraceLogLink{
		OK:            true,
		TraceIDs:      hint.JaegerIDs,
		SentryTraceID: hint.SentryTraceID,
		Attributes:    correlationAttrs(hint),
		Projects:      []model.ProjectLogHits{},
	}
	if !hint.HasLink() {
		link.Error = "в логе нет trace id, sentry-trace или связующих тегов (request_id, correlation_id)"
		writeJSON(w, http.StatusOK, link)
		return
	}

	lookback := clampLookback(req.LookbackMinutes)
	client, err := s.grafanaClientFor(r.Context(), project.GrafanaConnectionID)
	if err != nil {
		link.Error = err.Error()
		writeJSON(w, http.StatusOK, link)
		return
	}
	dsList, dsErr := client.ListJaegerDatasources(r.Context())
	if dsErr != nil {
		link.Error = dsErr.Error()
	} else {
		s.attachJaegerTrace(r.Context(), client, dsList, hint, lookback, &link)
	}

	needle := logNeedle(hint, link.TraceID)
	if needle != "" {
		link.Projects = []model.ProjectLogHits{
			s.searchProjectLogsByText(r.Context(), client, project, needle, lookback, 40),
		}
	}
	if link.Trace == nil && link.Error == "" {
		if hint.Service == "" && (hint.RequestID != "" || hint.CorrelationID != "" || hint.Transaction != "") {
			link.Error = "Jaeger-трейс по trace id не найден. Для поиска по тегам нужен label service или app"
		} else {
			link.Error = "трейс в Jaeger не найден"
		}
	}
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

func (s *Server) attachJaegerTrace(ctx context.Context, client *grafana.Client, ds []model.LokiDatasource, hint traceid.Hint, lookback int, link *model.TraceLogLink) {
	for _, id := range hint.JaegerIDs {
		detail, uid, name, found := s.findJaegerTrace(ctx, client, ds, id)
		if !found {
			continue
		}
		link.Trace = &detail
		link.TraceID = detail.TraceID
		link.JaegerUID = uid
		link.JaegerName = name
		link.MatchBy = "trace_id"
		link.MatchValue = id
		return
	}
	if hint.Service == "" || len(ds) == 0 {
		return
	}
	type attempt struct {
		tags      string
		operation string
		matchBy   string
		matchVal  string
	}
	var attempts []attempt
	if hint.RequestID != "" {
		for _, key := range []string{"requestId", "request_id", "request.id", "http.request_id"} {
			attempts = append(attempts, attempt{
				tags: key + "=" + hint.RequestID, matchBy: "tag", matchVal: key + "=" + hint.RequestID,
			})
		}
	}
	if hint.CorrelationID != "" {
		attempts = append(attempts, attempt{
			tags: "correlation_id=" + hint.CorrelationID, matchBy: "tag", matchVal: "correlation_id=" + hint.CorrelationID,
		})
	}
	if hint.Transaction != "" {
		attempts = append(attempts, attempt{
			operation: hint.Transaction, matchBy: "operation", matchVal: hint.Transaction,
		})
	}
	if len(attempts) > 4 {
		attempts = attempts[:4]
	}
	for _, item := range ds {
		for _, try := range attempts {
			traces, err := client.SearchJaegerTraces(ctx, item.UID, model.TraceSearchQuery{
				Service:         hint.Service,
				Operation:       try.operation,
				Tags:            try.tags,
				LookbackMinutes: lookback,
				Limit:           5,
			})
			if err != nil || len(traces) == 0 {
				continue
			}
			detail, err := client.GetJaegerTrace(ctx, item.UID, traces[0].TraceID)
			if err != nil {
				continue
			}
			link.Trace = &detail
			link.TraceID = detail.TraceID
			link.JaegerUID = item.UID
			link.JaegerName = item.Name
			link.MatchBy = try.matchBy
			link.MatchValue = try.matchVal
			return
		}
	}
}

func correlationAttrs(hint traceid.Hint) []model.CorrelationAttribute {
	out := make([]model.CorrelationAttribute, 0, len(hint.Attributes))
	for _, attr := range hint.Attributes {
		out = append(out, model.CorrelationAttribute{Key: attr.Key, Value: attr.Value})
	}
	return out
}

func logNeedle(hint traceid.Hint, jaegerID string) string {
	if hint.TraceIDRaw != "" {
		return hint.TraceIDRaw
	}
	if jaegerID != "" {
		return jaegerID
	}
	if len(hint.JaegerIDs) > 0 {
		return hint.JaegerIDs[0]
	}
	if hint.RequestID != "" {
		return hint.RequestID
	}
	if hint.CorrelationID != "" {
		return hint.CorrelationID
	}
	if hint.SentryTraceID != "" {
		return hint.SentryTraceID
	}
	return ""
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
