package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"logsentinel/internal/model"
)

func isPromQLDatasource(dsType string) bool {
	t := strings.ToLower(strings.TrimSpace(dsType))
	return t == "prometheus" ||
		strings.Contains(t, "prometheus") ||
		strings.Contains(t, "victoriametrics") ||
		strings.Contains(t, "thanos") ||
		strings.Contains(t, "mimir")
}

// ListMetricDatasources returns Prometheus-compatible datasources available in Grafana
// (with automatic /api/frontend/settings fallback for Viewer role).
func (c *Client) ListMetricDatasources(ctx context.Context) ([]model.LokiDatasource, error) {
	body, status, err := c.doRequest(ctx, http.MethodGet, "/api/datasources", nil)
	if err == nil {
		var all []model.LokiDatasource
		if err := json.Unmarshal(body, &all); err != nil {
			return nil, fmt.Errorf("decode datasources: %w", err)
		}
		out := make([]model.LokiDatasource, 0)
		for _, ds := range all {
			if isPromQLDatasource(ds.Type) {
				out = append(out, ds)
			}
		}
		return out, nil
	}
	if status == http.StatusForbidden {
		return c.listMetricFromFrontendSettings(ctx)
	}
	return nil, err
}

func (c *Client) listMetricFromFrontendSettings(ctx context.Context) ([]model.LokiDatasource, error) {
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
		if !isPromQLDatasource(ds.Type) {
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

var reDashboardPath = regexp.MustCompile(`/d(?:-solo)?/([^/?#]+)`)

// ParseDashboardInput extracts the Grafana dashboard UID and any `var-*` template variables
// from either a full Grafana dashboard URL or a bare UID.
func ParseDashboardInput(raw string) (uid string, urlVars map[string]string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, errors.New("dashboard url or uid is empty")
	}
	urlVars = map[string]string{}

	if strings.Contains(raw, "://") || strings.Contains(raw, "/d/") || strings.Contains(raw, "/d-solo/") {
		u, parseErr := url.Parse(raw)
		if parseErr == nil {
			if m := reDashboardPath.FindStringSubmatch(u.Path); len(m) >= 2 {
				uid = m[1]
			}
			for k, vals := range u.Query() {
				if strings.HasPrefix(k, "var-") && len(vals) > 0 {
					varName := strings.TrimPrefix(k, "var-")
					if len(vals) == 1 {
						urlVars[varName] = vals[0]
					} else {
						urlVars[varName] = strings.Join(vals, "|")
					}
				}
			}
		}
	}
	if uid == "" {
		if m := reDashboardPath.FindStringSubmatch(raw); len(m) >= 2 {
			uid = m[1]
		} else if !strings.ContainsAny(raw, "/? ") {
			uid = raw
		}
	}
	if uid == "" {
		return "", nil, fmt.Errorf("could not extract dashboard UID from %q (expected /d/<uid>/... or UID)", raw)
	}
	return uid, urlVars, nil
}

type dashboardEnvelope struct {
	Dashboard struct {
		UID        string          `json:"uid"`
		Title      string          `json:"title"`
		Panels     []rawPanel      `json:"panels"`
		Templating struct {
			List []rawTemplateVar `json:"list"`
		} `json:"templating"`
	} `json:"dashboard"`
}

type rawTemplateVar struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Current struct {
		Value any `json:"value"`
		Text  any `json:"text"`
	} `json:"current"`
}

type rawPanel struct {
	ID         int          `json:"id"`
	Title      string       `json:"title"`
	Type       string       `json:"type"`
	Datasource any          `json:"datasource"`
	Targets    []rawTarget  `json:"targets"`
	Panels     []rawPanel   `json:"panels"` // nested panels inside collapsed "row" panels
}

type rawTarget struct {
	RefID        string `json:"refId"`
	Expr         string `json:"expr"`
	LegendFormat string `json:"legendFormat"`
	Datasource   any    `json:"datasource"`
	Hide         bool   `json:"hide"`
}

// GetDashboardPanels fetches a Grafana dashboard JSON by URL or UID, resolves template variables
// and datasource UIDs, and returns all graph panels containing PromQL expressions.
func (c *Client) GetDashboardPanels(ctx context.Context, rawURLOrUID string) (model.DashboardImportResult, error) {
	uid, urlVars, err := ParseDashboardInput(rawURLOrUID)
	if err != nil {
		return model.DashboardImportResult{}, err
	}

	body, _, err := c.doRequest(ctx, http.MethodGet, "/api/dashboards/uid/"+url.PathEscape(uid), nil)
	if err != nil {
		return model.DashboardImportResult{}, err
	}

	var env dashboardEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return model.DashboardImportResult{}, fmt.Errorf("decode dashboard json: %w", err)
	}

	// Build datasource lookup (name/uid -> uid) so panels referencing datasource by name or variable resolve cleanly.
	metricDS, _ := c.ListMetricDatasources(ctx)
	dsByName := map[string]string{}
	dsByUID := map[string]string{}
	defaultPromUID := ""
	for _, ds := range metricDS {
		dsByUID[ds.UID] = ds.UID
		dsByName[strings.ToLower(ds.Name)] = ds.UID
		if ds.IsDefault || defaultPromUID == "" {
			defaultPromUID = ds.UID
		}
	}

	// Collect template variable defaults, overridden by URL var-* params.
	vars := map[string]string{
		"__rate_interval": "5m",
		"__interval":      "1m",
		"__range":         "15m",
		"__range_s":       "900",
		"__range_ms":      "900000",
	}
	for _, tv := range env.Dashboard.Templating.List {
		if tv.Name == "" {
			continue
		}
		if v := extractVarValue(tv.Current.Value); v != "" {
			vars[tv.Name] = v
		}
	}
	for k, v := range urlVars {
		vars[k] = v
	}

	resolveDS := func(raw any) string {
		if raw == nil {
			return defaultPromUID
		}
		switch d := raw.(type) {
		case string:
			s := substituteVars(d, vars)
			if u, ok := dsByUID[s]; ok {
				return u
			}
			if u, ok := dsByName[strings.ToLower(s)]; ok {
				return u
			}
			if s != "" && !strings.HasPrefix(s, "$") && s != "-- Grafana --" {
				return s
			}
		case map[string]any:
			if uVal, ok := d["uid"].(string); ok && uVal != "" {
				s := substituteVars(uVal, vars)
				if u, ok := dsByUID[s]; ok {
					return u
				}
				if u, ok := dsByName[strings.ToLower(s)]; ok {
					return u
				}
				if !strings.HasPrefix(s, "$") && s != "-- Grafana --" {
					return s
				}
			}
		}
		return defaultPromUID
	}

	panels := make([]model.DashboardPanel, 0)
	var walk func(list []rawPanel)
	walk = func(list []rawPanel) {
		for _, p := range list {
			if len(p.Panels) > 0 {
				walk(p.Panels)
			}
			if len(p.Targets) == 0 {
				continue
			}
			panelDS := resolveDS(p.Datasource)
			targets := make([]model.DashboardPanelTarget, 0)
			for _, t := range p.Targets {
				if t.Hide {
					continue
				}
				expr := strings.TrimSpace(t.Expr)
				if expr == "" {
					continue
				}
				if t.Datasource != nil {
					if tds := resolveDS(t.Datasource); tds != "" {
						panelDS = tds
					}
				}
				targets = append(targets, model.DashboardPanelTarget{
					RefID:   t.RefID,
					RawExpr: expr,
					Expr:    substituteVars(expr, vars),
					Legend:  t.LegendFormat,
				})
			}
			if len(targets) == 0 {
				continue
			}
			title := strings.TrimSpace(p.Title)
			if title == "" {
				title = fmt.Sprintf("Panel #%d", p.ID)
			}
			panels = append(panels, model.DashboardPanel{
				PanelID:       p.ID,
				Title:         title,
				Type:          p.Type,
				DatasourceUID: panelDS,
				Targets:       targets,
			})
		}
	}
	walk(env.Dashboard.Panels)

	// Return user-facing variables (without built-in $__* keys)
	userVars := map[string]string{}
	for k, v := range vars {
		if !strings.HasPrefix(k, "__") {
			userVars[k] = v
		}
	}

	return model.DashboardImportResult{
		DashboardUID:   env.Dashboard.UID,
		DashboardTitle: env.Dashboard.Title,
		Variables:      userVars,
		Panels:         panels,
	}, nil
}

func extractVarValue(v any) string {
	switch val := v.(type) {
	case string:
		if val == "$__all" {
			return ".*"
		}
		return val
	case []any:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok {
				if s == "$__all" {
					return ".*"
				}
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "|")
	default:
		return ""
	}
}

var reBraceVar = regexp.MustCompile(`\$\{([A-Za-z0-9_]+)(?::[A-Za-z0-9_]+)?\}`)
var reSimpleVar = regexp.MustCompile(`\$([A-Za-z0-9_]+)`)

func substituteVars(expr string, vars map[string]string) string {
	out := reBraceVar.ReplaceAllStringFunc(expr, func(match string) string {
		sub := reBraceVar.FindStringSubmatch(match)
		if len(sub) >= 2 {
			if v, ok := vars[sub[1]]; ok && v != "" {
				return v
			}
		}
		return match
	})
	out = reSimpleVar.ReplaceAllStringFunc(out, func(match string) string {
		sub := reSimpleVar.FindStringSubmatch(match)
		if len(sub) >= 2 {
			if v, ok := vars[sub[1]]; ok && v != "" {
				return v
			}
		}
		return match
	})
	return out
}

type promQueryResponse struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// QueryPrometheusRange executes a PromQL range query via Grafana's datasource proxy API.
func (c *Client) QueryPrometheusRange(ctx context.Context, datasourceUID, promql string, start, end time.Time, stepSec int) ([]model.MetricSeries, error) {
	if stepSec <= 0 {
		stepSec = 60
	}
	q := url.Values{}
	q.Set("query", promql)
	q.Set("start", strconv.FormatInt(start.Unix(), 10))
	q.Set("end", strconv.FormatInt(end.Unix(), 10))
	q.Set("step", strconv.Itoa(stepSec)+"s")

	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/api/v1/query_range", url.PathEscape(datasourceUID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, q)
	if err != nil {
		return nil, err
	}

	var parsed promQueryResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode prometheus response: %w", err)
	}
	if parsed.Status != "success" {
		return nil, fmt.Errorf("prometheus query error (%s): %s", parsed.Status, parsed.Error)
	}

	series := make([]model.MetricSeries, 0, len(parsed.Data.Result))
	for _, r := range parsed.Data.Result {
		pts := make([]model.MetricPoint, 0, len(r.Values))
		for _, pair := range r.Values {
			if len(pair) < 2 {
				continue
			}
			tsFloat, ok := pair[0].(float64)
			if !ok {
				continue
			}
			valStr, ok := pair[1].(string)
			if !ok {
				continue
			}
			val, err := strconv.ParseFloat(valStr, 64)
			if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				continue
			}
			sec := int64(tsFloat)
			nsec := int64((tsFloat - float64(sec)) * 1e9)
			pts = append(pts, model.MetricPoint{
				Timestamp: time.Unix(sec, nsec).UTC(),
				Value:     val,
			})
		}
		if len(pts) == 0 {
			continue
		}
		series = append(series, model.MetricSeries{
			Labels: r.Metric,
			Points: pts,
		})
	}
	return series, nil
}
