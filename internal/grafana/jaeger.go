package grafana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"logsentinel/internal/model"
)

func (c *Client) ListJaegerDatasources(ctx context.Context) ([]model.LokiDatasource, error) {
	return c.listDatasources(ctx, func(dsType string) bool {
		return strings.EqualFold(dsType, "jaeger")
	})
}

func (c *Client) listDatasources(ctx context.Context, match func(string) bool) ([]model.LokiDatasource, error) {
	body, status, err := c.doRequest(ctx, http.MethodGet, "/api/datasources", nil)
	if err == nil {
		var all []model.LokiDatasource
		if err := json.Unmarshal(body, &all); err != nil {
			return nil, fmt.Errorf("decode datasources: %w", err)
		}
		out := make([]model.LokiDatasource, 0)
		for _, ds := range all {
			if match(ds.Type) {
				out = append(out, ds)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	}
	if status == http.StatusForbidden {
		return c.listDatasourcesFromSettings(ctx, match)
	}
	return nil, err
}

func (c *Client) listDatasourcesFromSettings(ctx context.Context, match func(string) bool) ([]model.LokiDatasource, error) {
	body, _, err := c.doRequest(ctx, http.MethodGet, "/api/frontend/settings", nil)
	if err != nil {
		return nil, err
	}
	var parsed frontendSettingsResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode frontend settings: %w", err)
	}
	out := make([]model.LokiDatasource, 0)
	for name, ds := range parsed.Datasources {
		if !match(ds.Type) {
			continue
		}
		dsName := ds.Name
		if dsName == "" {
			dsName = name
		}
		out = append(out, model.LokiDatasource{
			ID:        ds.ID,
			UID:       ds.UID,
			Name:      dsName,
			Type:      ds.Type,
			URL:       ds.URL,
			IsDefault: ds.IsDefault,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (c *Client) ListJaegerServices(ctx context.Context, datasourceUID string) ([]string, error) {
	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/api/services", url.PathEscape(datasourceUID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return decodeJaegerNames(body)
}

func (c *Client) ListJaegerOperations(ctx context.Context, datasourceUID, service string) ([]string, error) {
	service = strings.TrimSpace(service)
	if service == "" {
		return nil, fmt.Errorf("service is required")
	}
	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/api/services/%s/operations",
		url.PathEscape(datasourceUID), url.PathEscape(service))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return decodeJaegerNames(body)
}

func (c *Client) SearchJaegerTraces(ctx context.Context, datasourceUID string, q model.TraceSearchQuery) ([]model.TraceSummary, error) {
	if strings.TrimSpace(q.Service) == "" {
		return nil, fmt.Errorf("service is required")
	}
	if q.LookbackMinutes <= 0 {
		q.LookbackMinutes = 60
	}
	if q.LookbackMinutes > 7*24*60 {
		q.LookbackMinutes = 7 * 24 * 60
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	if q.Limit > 40 {
		q.Limit = 40
	}
	end := time.Now().UTC()
	start := end.Add(-time.Duration(q.LookbackMinutes) * time.Minute)

	tags := strings.TrimSpace(q.Tags)
	if q.ErrorsOnly && !strings.Contains(tags, "error=") && !strings.Contains(tags, `"error"`) {
		if tags != "" && !strings.HasPrefix(tags, "{") {
			tags += ", error=true"
		} else if tags == "" {
			tags = "error=true"
		}
	}
	tagJSON, err := encodeJaegerTags(tags)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	params.Set("service", q.Service)
	if op := strings.TrimSpace(q.Operation); op != "" {
		params.Set("operation", op)
	}
	if tagJSON != "" {
		params.Set("tags", tagJSON)
	}
	params.Set("start", strconv.FormatInt(start.UnixMicro(), 10))
	params.Set("end", strconv.FormatInt(end.UnixMicro(), 10))
	params.Set("limit", strconv.Itoa(q.Limit))

	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/api/traces", url.PathEscape(datasourceUID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, params)
	if err != nil {
		return nil, err
	}
	traces, err := decodeJaegerTraces(body)
	if err != nil {
		return nil, err
	}
	out := make([]model.TraceSummary, 0, len(traces))
	for _, tr := range traces {
		summary := summarizeTrace(tr)
		summary.ExploreURL = JaegerExploreURL(c.baseURL, datasourceUID, summary.TraceID)
		out = append(out, summary)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartTime.After(out[j].StartTime) })
	return out, nil
}

func (c *Client) GetJaegerTrace(ctx context.Context, datasourceUID, traceID string) (model.TraceDetail, error) {
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return model.TraceDetail{}, fmt.Errorf("trace id is required")
	}
	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/api/traces/%s",
		url.PathEscape(datasourceUID), url.PathEscape(traceID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return model.TraceDetail{}, err
	}
	traces, err := decodeJaegerTraces(body)
	if err != nil {
		return model.TraceDetail{}, err
	}
	if len(traces) == 0 {
		return model.TraceDetail{}, fmt.Errorf("trace %s not found", traceID)
	}
	detail := detailTrace(traces[0])
	detail.ExploreURL = JaegerExploreURL(c.baseURL, datasourceUID, detail.TraceID)
	return detail, nil
}

func JaegerExploreURL(grafanaBase, datasourceUID, traceID string) string {
	grafanaBase = strings.TrimRight(strings.TrimSpace(grafanaBase), "/")
	if grafanaBase == "" || datasourceUID == "" || traceID == "" {
		return ""
	}
	pane := map[string]any{
		"datasource": datasourceUID,
		"queries": []map[string]string{{
			"refId": "A",
			"query": traceID,
		}},
		"range": map[string]string{"from": "now-6h", "to": "now"},
	}
	raw, err := json.Marshal(map[string]any{"t": pane})
	if err != nil {
		return ""
	}
	return grafanaBase + "/explore?schemaVersion=1&orgId=1&panes=" + url.QueryEscape(string(raw))
}

type jaegerTag struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type jaegerLog struct {
	Timestamp int64       `json:"timestamp"`
	Fields    []jaegerTag `json:"fields"`
}

type jaegerRef struct {
	RefType string `json:"refType"`
	SpanID  string `json:"spanID"`
}

type jaegerSpan struct {
	SpanID        string      `json:"spanID"`
	OperationName string      `json:"operationName"`
	References    []jaegerRef `json:"references"`
	StartTime     int64       `json:"startTime"`
	Duration      int64       `json:"duration"`
	Tags          []jaegerTag `json:"tags"`
	Logs          []jaegerLog `json:"logs"`
	ProcessID     string      `json:"processID"`
}

type jaegerProcess struct {
	ServiceName string `json:"serviceName"`
}

type jaegerTrace struct {
	TraceID   string                   `json:"traceID"`
	Spans     []jaegerSpan             `json:"spans"`
	Processes map[string]jaegerProcess `json:"processes"`
}

func decodeJaegerNames(body []byte) ([]string, error) {
	var wrap struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, fmt.Errorf("decode jaeger response: %w", err)
	}
	if len(wrap.Errors) > 0 && len(wrap.Data) == 0 {
		return nil, fmt.Errorf("jaeger: %s", wrap.Errors[0].Msg)
	}
	if len(wrap.Data) == 0 || string(wrap.Data) == "null" {
		return []string{}, nil
	}
	var names []string
	if err := json.Unmarshal(wrap.Data, &names); err == nil {
		sort.Strings(names)
		return names, nil
	}
	var objs []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(wrap.Data, &objs); err != nil {
		return nil, fmt.Errorf("decode jaeger list: %w", err)
	}
	names = make([]string, 0, len(objs))
	for _, o := range objs {
		if o.Name != "" {
			names = append(names, o.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func decodeJaegerTraces(body []byte) ([]jaegerTrace, error) {
	var wrap struct {
		Data   []jaegerTrace `json:"data"`
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, fmt.Errorf("decode jaeger traces: %w", err)
	}
	if len(wrap.Errors) > 0 && len(wrap.Data) == 0 {
		return nil, fmt.Errorf("jaeger: %s", wrap.Errors[0].Msg)
	}
	return wrap.Data, nil
}

func encodeJaegerTags(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return "", fmt.Errorf("tags json: %w", err)
		}
		normalized := make(map[string]string, len(obj))
		for k, v := range obj {
			normalized[k] = fmt.Sprint(v)
		}
		b, err := json.Marshal(normalized)
		return string(b), err
	}
	tags := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if !ok || key == "" {
			return "", fmt.Errorf("тег должен быть в виде key=value, получено %q", part)
		}
		tags[key] = val
	}
	if len(tags) == 0 {
		return "", nil
	}
	b, err := json.Marshal(tags)
	return string(b), err
}

func summarizeTrace(tr jaegerTrace) model.TraceSummary {
	detail := detailTrace(tr)
	detail.Spans = nil
	return detail.TraceSummary
}

func detailTrace(tr jaegerTrace) model.TraceDetail {
	services := map[string]struct{}{}
	serviceOf := func(processID string) string {
		if p, ok := tr.Processes[processID]; ok {
			return p.ServiceName
		}
		return ""
	}
	for _, p := range tr.Processes {
		if p.ServiceName != "" {
			services[p.ServiceName] = struct{}{}
		}
	}

	parentOf := map[string]string{}
	for _, sp := range tr.Spans {
		for _, ref := range sp.References {
			if ref.RefType == "CHILD_OF" || parentOf[sp.SpanID] == "" {
				parentOf[sp.SpanID] = ref.SpanID
			}
			if ref.RefType == "CHILD_OF" {
				break
			}
		}
	}

	var minStart int64
	var maxEnd int64
	hasError := false
	errMsg := ""
	for i, sp := range tr.Spans {
		if i == 0 || sp.StartTime < minStart {
			minStart = sp.StartTime
		}
		if end := sp.StartTime + sp.Duration; end > maxEnd {
			maxEnd = end
		}
		if spanHasError(sp.Tags) {
			hasError = true
			if errMsg == "" {
				errMsg = spanErrorMessage(sp)
			}
		}
	}

	root := pickRootSpan(tr.Spans, parentOf)
	rootService := serviceOf(root.ProcessID)
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)

	spans := make([]model.TraceSpan, 0, len(tr.Spans))
	depthOf := map[string]int{}
	var walk func(id string, depth int, guard int)
	children := map[string][]jaegerSpan{}
	byID := map[string]jaegerSpan{}
	for _, sp := range tr.Spans {
		byID[sp.SpanID] = sp
		children[parentOf[sp.SpanID]] = append(children[parentOf[sp.SpanID]], sp)
	}
	for id := range children {
		sort.Slice(children[id], func(i, j int) bool {
			return children[id][i].StartTime < children[id][j].StartTime
		})
	}
	walk = func(id string, depth int, guard int) {
		if guard > 400 || depth > 32 {
			return
		}
		for _, sp := range children[id] {
			if _, seen := depthOf[sp.SpanID]; seen {
				continue
			}
			depthOf[sp.SpanID] = depth
			spans = append(spans, spanView(sp, serviceOf(sp.ProcessID), parentOf[sp.SpanID], minStart, depth))
			walk(sp.SpanID, depth+1, guard+1)
		}
	}
	walk("", 0, 0)
	if len(spans) < len(tr.Spans) {
		sort.Slice(tr.Spans, func(i, j int) bool { return tr.Spans[i].StartTime < tr.Spans[j].StartTime })
		for _, sp := range tr.Spans {
			if _, seen := depthOf[sp.SpanID]; seen {
				continue
			}
			spans = append(spans, spanView(sp, serviceOf(sp.ProcessID), parentOf[sp.SpanID], minStart, 0))
		}
	}
	_ = byID

	if len(spans) > 300 {
		spans = spans[:300]
	}

	return model.TraceDetail{
		TraceSummary: model.TraceSummary{
			TraceID:       tr.TraceID,
			RootService:   rootService,
			RootOperation: root.OperationName,
			StartTime:     time.UnixMicro(minStart).UTC(),
			DurationMs:    float64(maxEnd-minStart) / 1000,
			SpanCount:     len(tr.Spans),
			Services:      names,
			HasError:      hasError,
			ErrorMessage:  errMsg,
		},
		Spans: spans,
	}
}

func pickRootSpan(spans []jaegerSpan, parentOf map[string]string) jaegerSpan {
	var root jaegerSpan
	found := false
	for _, sp := range spans {
		if parentOf[sp.SpanID] != "" {
			continue
		}
		if !found || sp.StartTime < root.StartTime {
			root = sp
			found = true
		}
	}
	if found {
		return root
	}
	if len(spans) == 0 {
		return jaegerSpan{}
	}
	root = spans[0]
	for _, sp := range spans[1:] {
		if sp.StartTime < root.StartTime {
			root = sp
		}
	}
	return root
}

func spanView(sp jaegerSpan, service, parent string, minStart int64, depth int) model.TraceSpan {
	return model.TraceSpan{
		SpanID:        sp.SpanID,
		ParentSpanID:  parent,
		Service:       service,
		Operation:     sp.OperationName,
		StartOffsetMs: float64(sp.StartTime-minStart) / 1000,
		DurationMs:    float64(sp.Duration) / 1000,
		HasError:      spanHasError(sp.Tags),
		Depth:         depth,
		Tags:          pickTags(sp.Tags),
		Logs:          pickLogs(sp.Logs),
	}
}

func spanHasError(tags []jaegerTag) bool {
	for _, t := range tags {
		val := strings.ToLower(fmt.Sprint(t.Value))
		switch t.Key {
		case "error":
			if val == "true" || val == "1" {
				return true
			}
		case "otel.status_code", "status.code":
			if val == "error" || val == "2" {
				return true
			}
		case "http.status_code", "http.response.status_code":
			if n, err := strconv.Atoi(val); err == nil && n >= 500 {
				return true
			}
		}
	}
	return false
}

func spanErrorMessage(sp jaegerSpan) string {
	for _, t := range sp.Tags {
		if t.Key == "exception.message" || t.Key == "error.message" || t.Key == "otel.status_description" {
			msg := strings.TrimSpace(fmt.Sprint(t.Value))
			if msg != "" && msg != "<nil>" {
				return truncate(msg, 240)
			}
		}
	}
	for _, lg := range sp.Logs {
		for _, f := range lg.Fields {
			if f.Key == "event" || f.Key == "message" || f.Key == "error" {
				msg := strings.TrimSpace(fmt.Sprint(f.Value))
				if msg != "" && msg != "<nil>" && !strings.EqualFold(msg, "error") {
					return truncate(msg, 240)
				}
			}
		}
	}
	return ""
}

func pickTags(tags []jaegerTag) map[string]string {
	prefer := []string{
		"http.method", "http.request.method", "http.status_code", "http.response.status_code",
		"http.url", "http.target", "url.full", "url.path",
		"db.system", "db.statement", "rpc.method", "rpc.service",
		"otel.status_code", "exception.message", "error",
	}
	out := map[string]string{}
	byKey := map[string]string{}
	for _, t := range tags {
		val := strings.TrimSpace(fmt.Sprint(t.Value))
		if val == "" || val == "<nil>" {
			continue
		}
		byKey[t.Key] = truncate(val, 180)
	}
	for _, key := range prefer {
		if v, ok := byKey[key]; ok {
			out[key] = v
		}
	}
	if len(out) == 0 {
		n := 0
		for k, v := range byKey {
			out[k] = v
			n++
			if n >= 4 {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func pickLogs(logs []jaegerLog) []string {
	out := make([]string, 0, 3)
	for _, lg := range logs {
		parts := make([]string, 0, len(lg.Fields))
		for _, f := range lg.Fields {
			val := strings.TrimSpace(fmt.Sprint(f.Value))
			if val == "" || val == "<nil>" {
				continue
			}
			parts = append(parts, f.Key+"="+truncate(val, 160))
		}
		if len(parts) == 0 {
			continue
		}
		out = append(out, strings.Join(parts, " "))
		if len(out) >= 3 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
