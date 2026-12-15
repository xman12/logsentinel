package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/model"
)

const defaultAPIBase = "https://api.tracker.yandex.net/v2"

// IssueURL is the browser link for a created issue.
func IssueURL(key string) string {
	return "https://tracker.yandex.ru/" + strings.TrimSpace(key)
}

type CreatedIssue struct {
	ID  string
	Key string
	URL string
}

type Client struct {
	baseURL    string
	token      string
	orgID      string
	orgKind    model.TrackerOrgKind
	httpClient *http.Client
}

func NewClient(conn model.TrackerConnection) *Client {
	base := strings.TrimRight(strings.TrimSpace(conn.BaseURL), "/")
	if base == "" {
		base = defaultAPIBase
	}
	return &Client{
		baseURL: base,
		token:   strings.TrimSpace(conn.OAuthToken),
		orgID:   strings.TrimSpace(conn.OrgID),
		orgKind: conn.OrgKind,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

type issuePayload struct {
	Queue       string `json:"queue"`
	Summary     string `json:"summary"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type,omitempty"`
	Priority    string `json:"priority,omitempty"`
	MarkupType  string `json:"markupType,omitempty"`
}

// Ping checks the token and organization header and returns the Tracker user name plus queues.
func (c *Client) Ping(ctx context.Context) (string, []model.TrackerQueue, error) {
	var user struct {
		Display string `json:"display"`
		Login   string `json:"login"`
	}
	if err := c.do(ctx, http.MethodGet, "/myself", nil, &user); err != nil {
		return "", nil, err
	}
	name := strings.TrimSpace(user.Display)
	if name == "" {
		name = strings.TrimSpace(user.Login)
	}
	var queues []model.TrackerQueue
	if err := c.do(ctx, http.MethodGet, "/queues?perPage=100", nil, &queues); err != nil {
		return name, nil, err
	}
	return name, queues, nil
}

// CreateIssue opens a task. A rejected priority or markup type is retried without that field.
func (c *Client) CreateIssue(ctx context.Context, queue, summary, description, issueType, priority string) (CreatedIssue, error) {
	payload := issuePayload{
		Queue:       strings.TrimSpace(queue),
		Summary:     strings.TrimSpace(summary),
		Description: description,
		Type:        strings.TrimSpace(issueType),
		Priority:    strings.TrimSpace(priority),
		MarkupType:  "md",
	}
	created, err := c.postIssue(ctx, payload)
	if err == nil {
		return created, nil
	}
	if payload.Priority != "" && mentionsField(err, "priority") {
		payload.Priority = ""
		created, err = c.postIssue(ctx, payload)
		if err == nil {
			return created, nil
		}
	}
	if payload.MarkupType != "" && mentionsField(err, "markuptype") {
		payload.MarkupType = ""
		return c.postIssue(ctx, payload)
	}
	return CreatedIssue{}, err
}

func (c *Client) postIssue(ctx context.Context, payload issuePayload) (CreatedIssue, error) {
	var raw struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := c.do(ctx, http.MethodPost, "/issues", payload, &raw); err != nil {
		return CreatedIssue{}, err
	}
	if strings.TrimSpace(raw.Key) == "" {
		return CreatedIssue{}, fmt.Errorf("tracker не вернул ключ задачи")
	}
	return CreatedIssue{ID: raw.ID, Key: raw.Key, URL: IssueURL(raw.Key)}, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authorizationHeader(c.token))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.orgKind == model.TrackerOrgCloud {
		req.Header.Set("X-Cloud-Org-ID", c.orgID)
	} else {
		req.Header.Set("X-Org-ID", c.orgID)
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("tracker: %w", err)
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("tracker read: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("tracker HTTP %d: %s", res.StatusCode, trackerMessage(payload))
	}
	if dst == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		return fmt.Errorf("tracker json: %w", err)
	}
	return nil
}

func authorizationHeader(token string) string {
	token = strings.TrimSpace(token)
	lower := strings.ToLower(token)
	if strings.HasPrefix(lower, "oauth ") || strings.HasPrefix(lower, "bearer ") {
		return token
	}
	if strings.HasPrefix(token, "t1.") {
		return "Bearer " + token
	}
	return "OAuth " + token
}

func trackerMessage(body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return "пустой ответ"
	}
	var parsed struct {
		ErrorMessages []string       `json:"errorMessages"`
		Errors        map[string]any `json:"errors"`
		Message       string         `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return truncateRunes(text, 500)
	}
	var parts []string
	if msg := strings.TrimSpace(parsed.Message); msg != "" {
		parts = append(parts, msg)
	}
	parts = append(parts, parsed.ErrorMessages...)
	for key, val := range parsed.Errors {
		parts = append(parts, fmt.Sprintf("%s: %v", key, val))
	}
	if len(parts) == 0 {
		return truncateRunes(text, 500)
	}
	return truncateRunes(strings.Join(parts, "; "), 500)
}

func mentionsField(err error, field string) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), strings.ToLower(field))
}
