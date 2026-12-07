package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"logsentinel/internal/model"
)

type Client struct {
	baseURL    string
	authType   model.GrafanaAuthType
	apiToken   string
	username   string
	password   string
	httpClient *http.Client

	mu         sync.Mutex
	useSession bool
}

func NewClient(baseURL, apiToken string) *Client {
	return NewClientFromConnection(model.GrafanaConnection{
		BaseURL:  baseURL,
		AuthType: model.GrafanaAuthToken,
		APIToken: apiToken,
	})
}

func NewClientFromConnection(conn model.GrafanaConnection) *Client {
	jar, _ := cookiejar.New(nil)
	authType := conn.AuthType
	if authType == "" {
		if conn.Username != "" && conn.APIToken == "" {
			authType = model.GrafanaAuthBasic
		} else {
			authType = model.GrafanaAuthToken
		}
	}
	return &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(conn.BaseURL), "/"),
		authType: authType,
		apiToken: strings.TrimSpace(conn.APIToken),
		username: strings.TrimSpace(conn.Username),
		password: conn.Password,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			Jar:     jar,
		},
	}
}

func (c *Client) loginSession(ctx context.Context) error {
	payload, err := json.Marshal(map[string]string{
		"user":     c.username,
		"password": c.password,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/login", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("grafana /login: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := strings.TrimSpace(string(body))
		if len(preview) > 300 {
			preview = preview[:300] + "..."
		}
		return fmt.Errorf("grafana /login HTTP %d: %s", resp.StatusCode, preview)
	}

	c.mu.Lock()
	c.useSession = true
	c.mu.Unlock()
	return nil
}

func (c *Client) execHTTP(ctx context.Context, method, fullURL string, useSessionCookie bool) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, fullURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	switch c.authType {
	case model.GrafanaAuthBasic:
		if !useSessionCookie && c.username != "" {
			req.SetBasicAuth(c.username, c.password)
		}
	default:
		if c.apiToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.apiToken)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request %s: %w", fullURL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response: %w", err)
	}
	return body, resp.StatusCode, nil
}

func (c *Client) doRequest(ctx context.Context, method, path string, query url.Values) ([]byte, int, error) {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	c.mu.Lock()
	sessionMode := c.useSession
	c.mu.Unlock()

	body, status, err := c.execHTTP(ctx, method, u, sessionMode)
	if err != nil {
		return nil, status, err
	}

	// If Basic Auth was rejected with 401 (e.g. basic_auth_enabled=false) or an existing session
	// expired, automatically authenticate via POST /login (cookie session) and retry once.
	if status == http.StatusUnauthorized && c.authType == model.GrafanaAuthBasic && c.username != "" {
		if loginErr := c.loginSession(ctx); loginErr == nil {
			body, status, err = c.execHTTP(ctx, method, u, true)
			if err != nil {
				return nil, status, err
			}
		}
	}

	if status < 200 || status >= 300 {
		preview := strings.TrimSpace(string(body))
		if len(preview) > 400 {
			preview = preview[:400] + "..."
		}
		return body, status, fmt.Errorf("grafana HTTP %d: %s", status, preview)
	}
	return body, status, nil
}

// TestConnection verifies credentials against Grafana and returns available Loki datasources.
func (c *Client) TestConnection(ctx context.Context) ([]model.LokiDatasource, error) {
	return c.ListLokiDatasources(ctx)
}

type frontendSettingsResp struct {
	Datasources map[string]struct {
		ID        int    `json:"id"`
		UID       string `json:"uid"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		URL       string `json:"url"`
		IsDefault bool   `json:"isDefault"`
	} `json:"datasources"`
}

// ListLokiDatasources queries /api/datasources and automatically falls back to
// /api/frontend/settings if the authenticated account has Viewer-only permissions (HTTP 403).
func (c *Client) ListLokiDatasources(ctx context.Context) ([]model.LokiDatasource, error) {
	body, status, err := c.doRequest(ctx, http.MethodGet, "/api/datasources", nil)
	if err == nil {
		var all []model.LokiDatasource
		if err := json.Unmarshal(body, &all); err != nil {
			return nil, fmt.Errorf("decode datasources: %w", err)
		}
		loki := make([]model.LokiDatasource, 0)
		for _, ds := range all {
			if strings.EqualFold(ds.Type, "loki") {
				loki = append(loki, ds)
			}
		}
		return loki, nil
	}

	// Viewer role in many Grafana setups gets 403 on /api/datasources,
	// while /api/frontend/settings remains accessible to any signed-in user.
	if status == http.StatusForbidden {
		return c.listLokiFromFrontendSettings(ctx)
	}
	return nil, err
}

func (c *Client) listLokiFromFrontendSettings(ctx context.Context) ([]model.LokiDatasource, error) {
	body, _, err := c.doRequest(ctx, http.MethodGet, "/api/frontend/settings", nil)
	if err != nil {
		return nil, err
	}
	var parsed frontendSettingsResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode frontend settings: %w", err)
	}
	loki := make([]model.LokiDatasource, 0)
	for name, ds := range parsed.Datasources {
		if !strings.EqualFold(ds.Type, "loki") {
			continue
		}
		dsName := ds.Name
		if dsName == "" {
			dsName = name
		}
		loki = append(loki, model.LokiDatasource{
			ID:        ds.ID,
			UID:       ds.UID,
			Name:      dsName,
			Type:      ds.Type,
			URL:       ds.URL,
			IsDefault: ds.IsDefault,
		})
	}
	sort.Slice(loki, func(i, j int) bool {
		return loki[i].Name < loki[j].Name
	})
	return loki, nil
}

type lokiListResponse struct {
	Status string   `json:"status"`
	Data   []string `json:"data"`
}

// ListLokiLabels fetches active label names from Loki over the last 24 hours.
func (c *Client) ListLokiLabels(ctx context.Context, datasourceUID string) ([]string, error) {
	now := time.Now().UTC()
	q := url.Values{}
	q.Set("start", strconv.FormatInt(now.Add(-24*time.Hour).UnixNano(), 10))
	q.Set("end", strconv.FormatInt(now.UnixNano(), 10))

	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/loki/api/v1/labels", url.PathEscape(datasourceUID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, q)
	if err != nil {
		return nil, err
	}
	var parsed lokiListResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode loki labels: %w", err)
	}
	sort.Strings(parsed.Data)
	return parsed.Data, nil
}

// ListLokiLabelValues fetches values for a specific Loki label over the last 24 hours.
func (c *Client) ListLokiLabelValues(ctx context.Context, datasourceUID, labelName string) ([]string, error) {
	now := time.Now().UTC()
	q := url.Values{}
	q.Set("start", strconv.FormatInt(now.Add(-24*time.Hour).UnixNano(), 10))
	q.Set("end", strconv.FormatInt(now.UnixNano(), 10))

	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/loki/api/v1/label/%s/values",
		url.PathEscape(datasourceUID), url.PathEscape(labelName))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, q)
	if err != nil {
		return nil, err
	}
	var parsed lokiListResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode loki label values: %w", err)
	}
	sort.Strings(parsed.Data)
	return parsed.Data, nil
}

type lokiQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// QueryRange queries Loki through Grafana's datasource proxy API.
func (c *Client) QueryRange(ctx context.Context, datasourceUID, logql string, start, end time.Time, limit int) ([]model.LogEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	q := url.Values{}
	q.Set("query", logql)
	q.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	q.Set("limit", strconv.Itoa(limit))
	q.Set("direction", "BACKWARD")

	path := fmt.Sprintf("/api/datasources/proxy/uid/%s/loki/api/v1/query_range", url.PathEscape(datasourceUID))
	body, _, err := c.doRequest(ctx, http.MethodGet, path, q)
	if err != nil {
		return nil, err
	}

	var parsed lokiQueryResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode loki response: %w", err)
	}
	if parsed.Status != "" && parsed.Status != "success" {
		return nil, fmt.Errorf("loki query status: %s", parsed.Status)
	}

	entries := make([]model.LogEntry, 0)
	for _, stream := range parsed.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) < 2 {
				continue
			}
			ns, err := strconv.ParseInt(pair[0], 10, 64)
			if err != nil {
				continue
			}
			labelsCopy := make(map[string]string, len(stream.Stream))
			for k, v := range stream.Stream {
				labelsCopy[k] = v
			}
			entries = append(entries, model.LogEntry{
				Timestamp: time.Unix(0, ns).UTC(),
				Line:      pair[1],
				Labels:    labelsCopy,
			})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp.Before(entries[j].Timestamp)
	})
	return entries, nil
}

// FetchContextLogs fetches surrounding log lines around an error entry from the same stream labels.
func (c *Client) FetchContextLogs(ctx context.Context, datasourceUID string, entry model.LogEntry, windowSec, maxLines int) ([]model.LogEntry, error) {
	if len(entry.Labels) == 0 {
		return nil, nil
	}
	if windowSec <= 0 {
		windowSec = 30
	}
	if maxLines <= 0 {
		maxLines = 15
	}

	selector := buildStreamSelector(entry.Labels)
	if selector == "" {
		return nil, nil
	}

	start := entry.Timestamp.Add(-time.Duration(windowSec) * time.Second)
	end := entry.Timestamp.Add(time.Duration(windowSec) * time.Second)

	entries, err := c.QueryRange(ctx, datasourceUID, selector, start, end, maxLines*2)
	if err != nil {
		return nil, err
	}
	if len(entries) <= maxLines {
		return entries, nil
	}

	bestIdx := 0
	bestDiff := absDuration(entries[0].Timestamp.Sub(entry.Timestamp))
	for i, e := range entries {
		d := absDuration(e.Timestamp.Sub(entry.Timestamp))
		if d < bestDiff {
			bestDiff = d
			bestIdx = i
		}
	}
	half := maxLines / 2
	from := bestIdx - half
	if from < 0 {
		from = 0
	}
	to := from + maxLines
	if to > len(entries) {
		to = len(entries)
		from = max(0, to-maxLines)
	}
	return entries[from:to], nil
}

func buildStreamSelector(labels map[string]string) string {
	skip := map[string]bool{
		"level":          true,
		"severity":       true,
		"detected_level": true,
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if skip[strings.ToLower(k)] {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		val := strings.ReplaceAll(labels[k], `\`, `\\`)
		val = strings.ReplaceAll(val, `"`, `\"`)
		parts = append(parts, fmt.Sprintf(`%s="%s"`, k, val))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
