package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"logsentinel/internal/model"
)

func (s *Store) CreateTrackerConnection(ctx context.Context, c model.TrackerConnection) (model.TrackerConnection, error) {
	now := time.Now().UTC()
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	normalizeTracker(&c)
	c.CreatedAt = now
	c.UpdatedAt = now
	enc, err := s.box.Encrypt(c.OAuthToken)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO tracker_connections (
			id, name, oauth_token_enc, org_id, org_kind, queue_key, issue_type, base_url, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, enc, c.OrgID, string(c.OrgKind), c.Queue, c.IssueType, c.BaseURL, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	c.HasToken = c.OAuthToken != ""
	c.OAuthToken = ""
	return c, nil
}

func (s *Store) UpdateTrackerConnection(ctx context.Context, c model.TrackerConnection) (model.TrackerConnection, error) {
	existing, err := s.GetTrackerConnection(ctx, c.ID, true)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	token := c.OAuthToken
	if strings.TrimSpace(token) == "" {
		token = existing.OAuthToken
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = existing.BaseURL
	}
	normalizeTracker(&c)
	c.OAuthToken = token
	c.CreatedAt = existing.CreatedAt
	c.UpdatedAt = time.Now().UTC()
	enc, err := s.box.Encrypt(token)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE tracker_connections SET
			name=?, oauth_token_enc=?, org_id=?, org_kind=?, queue_key=?, issue_type=?, base_url=?, updated_at=?
		WHERE id=?`,
		c.Name, enc, c.OrgID, string(c.OrgKind), c.Queue, c.IssueType, c.BaseURL, c.UpdatedAt, c.ID,
	)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.TrackerConnection{}, ErrNotFound
	}
	c.HasToken = token != ""
	c.OAuthToken = ""
	return c, nil
}

func (s *Store) DeleteTrackerConnection(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tracker_connections WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListTrackerConnections(ctx context.Context) ([]model.TrackerConnection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, oauth_token_enc, org_id, org_kind, queue_key, issue_type, base_url, created_at, updated_at
		FROM tracker_connections ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.TrackerConnection, 0)
	for rows.Next() {
		c, err := scanTracker(rows, false, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetTrackerConnection(ctx context.Context, id string, includeSecret bool) (model.TrackerConnection, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, oauth_token_enc, org_id, org_kind, queue_key, issue_type, base_url, created_at, updated_at
		FROM tracker_connections WHERE id=?`, id)
	c, err := scanTracker(row, includeSecret, s.box)
	if errors.Is(err, sql.ErrNoRows) {
		return model.TrackerConnection{}, ErrNotFound
	}
	return c, err
}

// LatestTrackerConnection is the connection used when an incident does not name one.
func (s *Store) LatestTrackerConnection(ctx context.Context, includeSecret bool) (model.TrackerConnection, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, oauth_token_enc, org_id, org_kind, queue_key, issue_type, base_url, created_at, updated_at
		FROM tracker_connections ORDER BY updated_at DESC LIMIT 1`)
	c, err := scanTracker(row, includeSecret, s.box)
	if errors.Is(err, sql.ErrNoRows) {
		return model.TrackerConnection{}, ErrNotFound
	}
	return c, err
}

func (s *Store) SetIncidentFix(ctx context.Context, id string, fix model.IncidentFix) (model.Incident, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE incidents SET
			fix_status=?, fix_branch=?, fix_commit=?, fix_summary=?, fix_error=?, fix_url=?, updated_at=?
		WHERE id=?`,
		fix.Status, fix.Branch, fix.Commit, fix.Summary, fix.Error, fix.URL, time.Now().UTC(), id)
	if err != nil {
		return model.Incident{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Incident{}, ErrNotFound
	}
	return s.GetIncident(ctx, id)
}

func (s *Store) SetIncidentTrackerLink(ctx context.Context, id, key, issueURL string) (model.Incident, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE incidents SET tracker_issue_key=?, tracker_issue_url=?, updated_at=? WHERE id=?`,
		key, issueURL, time.Now().UTC(), id)
	if err != nil {
		return model.Incident{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Incident{}, ErrNotFound
	}
	return s.GetIncident(ctx, id)
}

func normalizeTracker(c *model.TrackerConnection) {
	c.Name = strings.TrimSpace(c.Name)
	c.OrgID = strings.TrimSpace(c.OrgID)
	c.Queue = strings.ToUpper(strings.TrimSpace(c.Queue))
	c.IssueType = strings.TrimSpace(c.IssueType)
	if c.IssueType == "" {
		c.IssueType = "task"
	}
	if c.OrgKind != model.TrackerOrgCloud {
		c.OrgKind = model.TrackerOrg360
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
}

func scanTracker(row scanner, includeSecret bool, box interface{ Decrypt(string) (string, error) }) (model.TrackerConnection, error) {
	var c model.TrackerConnection
	var enc, orgKind string
	err := row.Scan(&c.ID, &c.Name, &enc, &c.OrgID, &orgKind, &c.Queue, &c.IssueType, &c.BaseURL, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return model.TrackerConnection{}, err
	}
	c.OrgKind = model.TrackerOrgKind(orgKind)
	c.HasToken = enc != ""
	if includeSecret && enc != "" && box != nil {
		dec, err := box.Decrypt(enc)
		if err != nil {
			return model.TrackerConnection{}, err
		}
		c.OAuthToken = dec
	}
	return c, nil
}
