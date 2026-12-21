package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"logsentinel/internal/crypto"
	"logsentinel/internal/model"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db  *sql.DB
	box *crypto.Box
}

func Open(dbPath string, box *crypto.Box) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite serializes writes cleanly with single pool conn

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db, box: box}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS grafana_connections (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	base_url TEXT NOT NULL,
	auth_type TEXT NOT NULL DEFAULT 'token',
	api_token_enc TEXT NOT NULL DEFAULT '',
	username TEXT NOT NULL DEFAULT '',
	password_enc TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	provider_type TEXT NOT NULL,
	is_local INTEGER NOT NULL DEFAULT 0,
	base_url TEXT NOT NULL,
	model TEXT NOT NULL,
	api_key_enc TEXT NOT NULL DEFAULT '',
	use_tools INTEGER NOT NULL DEFAULT 1,
	scrub_pii INTEGER NOT NULL DEFAULT 1,
	temperature REAL NOT NULL DEFAULT 0.1,
	max_tokens INTEGER NOT NULL DEFAULT 2048,
	context_window INTEGER NOT NULL DEFAULT 0,
	timeout_sec INTEGER NOT NULL DEFAULT 120,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	grafana_connection_id TEXT NOT NULL,
	loki_datasource_uid TEXT NOT NULL,
	logql_query TEXT NOT NULL,
	exclude_patterns_json TEXT NOT NULL DEFAULT '[]',
	context_window_sec INTEGER NOT NULL DEFAULT 30,
	context_lines INTEGER NOT NULL DEFAULT 15,
	gitlab_repo_url TEXT NOT NULL,
	gitlab_token_enc TEXT NOT NULL DEFAULT '',
	git_branch TEXT NOT NULL DEFAULT 'main',
	llm_profile_id TEXT NOT NULL,
	fix_llm_profile_id TEXT NOT NULL DEFAULT '',
	related_project_ids TEXT NOT NULL DEFAULT '[]',
	mcp_server_ids TEXT NOT NULL DEFAULT '[]',
	poll_interval_sec INTEGER NOT NULL DEFAULT 120,
	lookback_minutes INTEGER NOT NULL DEFAULT 15,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_scan_at DATETIME,
	last_scan_status TEXT NOT NULL DEFAULT '',
	last_scan_error TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	FOREIGN KEY (grafana_connection_id) REFERENCES grafana_connections(id) ON DELETE RESTRICT,
	FOREIGN KEY (llm_profile_id) REFERENCES llm_profiles(id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS incidents (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'open',
	needs_action INTEGER NOT NULL DEFAULT 0,
	severity TEXT NOT NULL DEFAULT 'medium',
	category TEXT NOT NULL DEFAULT 'unknown',
	summary TEXT NOT NULL DEFAULT '',
	root_cause TEXT NOT NULL DEFAULT '',
	recommended_actions_json TEXT NOT NULL DEFAULT '[]',
	evidence_json TEXT NOT NULL DEFAULT '[]',
	agent_steps_json TEXT NOT NULL DEFAULT '[]',
	confidence REAL NOT NULL DEFAULT 0,
	raw_log TEXT NOT NULL DEFAULT '',
	context_logs_json TEXT NOT NULL DEFAULT '[]',
	labels_json TEXT NOT NULL DEFAULT '{}',
	occurrences INTEGER NOT NULL DEFAULT 1,
	first_seen_at DATETIME NOT NULL,
	last_seen_at DATETIME NOT NULL,
	analyzed_at DATETIME,
	analysis_error TEXT NOT NULL DEFAULT '',
	llm_model_used TEXT NOT NULL DEFAULT '',
	tracker_issue_key TEXT NOT NULL DEFAULT '',
	tracker_issue_url TEXT NOT NULL DEFAULT '',
	fix_status TEXT NOT NULL DEFAULT '',
	fix_branch TEXT NOT NULL DEFAULT '',
	fix_commit TEXT NOT NULL DEFAULT '',
	fix_summary TEXT NOT NULL DEFAULT '',
	fix_error TEXT NOT NULL DEFAULT '',
	fix_url TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	UNIQUE(project_id, fingerprint),
	FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_incidents_project ON incidents(project_id);
CREATE INDEX IF NOT EXISTS idx_incidents_status ON incidents(status);
CREATE INDEX IF NOT EXISTS idx_incidents_last_seen ON incidents(last_seen_at DESC);

CREATE TABLE IF NOT EXISTS scan_runs (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	started_at DATETIME NOT NULL,
	finished_at DATETIME,
	status TEXT NOT NULL,
	logs_fetched INTEGER NOT NULL DEFAULT 0,
	unique_errors INTEGER NOT NULL DEFAULT 0,
	new_incidents INTEGER NOT NULL DEFAULT 0,
	error_message TEXT NOT NULL DEFAULT '',
	FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_scan_runs_project_started ON scan_runs(project_id, started_at DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Backwards-compatible column migrations for existing DB files
	for _, stmt := range []string{
		`ALTER TABLE grafana_connections ADD COLUMN auth_type TEXT NOT NULL DEFAULT 'token'`,
		`ALTER TABLE grafana_connections ADD COLUMN username TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE grafana_connections ADD COLUMN password_enc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN source_type TEXT NOT NULL DEFAULT 'log'`,
		`ALTER TABLE incidents ADD COLUMN metric_data_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN llm_prompt_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE incidents ADD COLUMN llm_completion_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE incidents ADD COLUMN llm_total_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE incidents ADD COLUMN llm_calls INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE incidents ADD COLUMN llm_tokens_estimated INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE incidents ADD COLUMN tracker_issue_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN tracker_issue_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_branch TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_commit TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_summary TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE incidents ADD COLUMN fix_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN fix_llm_profile_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN related_project_ids TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE projects ADD COLUMN mcp_server_ids TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE llm_profiles ADD COLUMN context_window INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := s.db.Exec(stmt); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}

	usageSchema := `
CREATE TABLE IF NOT EXISTS llm_usage_events (
	id TEXT PRIMARY KEY,
	created_at DATETIME NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	incident_id TEXT NOT NULL DEFAULT '',
	llm_profile_id TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	provider_type TEXT NOT NULL DEFAULT '',
	is_local INTEGER NOT NULL DEFAULT 0,
	purpose TEXT NOT NULL DEFAULT '',
	prompt_tokens INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	total_tokens INTEGER NOT NULL DEFAULT 0,
	calls INTEGER NOT NULL DEFAULT 0,
	estimated INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_llm_usage_created ON llm_usage_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_llm_usage_project ON llm_usage_events(project_id, created_at DESC);
`
	if _, err := s.db.Exec(usageSchema); err != nil {
		return err
	}

	monitorsSchema := `
CREATE TABLE IF NOT EXISTS metric_monitors (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	name TEXT NOT NULL,
	dashboard_uid TEXT NOT NULL DEFAULT '',
	dashboard_title TEXT NOT NULL DEFAULT '',
	panel_id INTEGER NOT NULL DEFAULT 0,
	datasource_uid TEXT NOT NULL,
	promql_query TEXT NOT NULL,
	detector_type TEXT NOT NULL DEFAULT 'spike',
	threshold_min REAL,
	threshold_max REAL,
	sensitivity REAL NOT NULL DEFAULT 3.0,
	direction TEXT NOT NULL DEFAULT 'both',
	lookback_minutes INTEGER NOT NULL DEFAULT 60,
	step_sec INTEGER NOT NULL DEFAULT 60,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_check_at DATETIME,
	last_status TEXT NOT NULL DEFAULT '',
	last_value REAL,
	last_error TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_metric_monitors_project ON metric_monitors(project_id);
`
	if _, err := s.db.Exec(monitorsSchema); err != nil {
		return err
	}

	trackerSchema := `
CREATE TABLE IF NOT EXISTS tracker_connections (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	oauth_token_enc TEXT NOT NULL DEFAULT '',
	org_id TEXT NOT NULL,
	org_kind TEXT NOT NULL DEFAULT '360',
	queue_key TEXT NOT NULL,
	issue_type TEXT NOT NULL DEFAULT 'task',
	base_url TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL
);`
	if _, err := s.db.Exec(trackerSchema); err != nil {
		return err
	}

	mcpAndChatSchema := `
CREATE TABLE IF NOT EXISTS mcp_servers (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	transport TEXT NOT NULL DEFAULT 'http',
	url TEXT NOT NULL DEFAULT '',
	headers_enc TEXT NOT NULL DEFAULT '',
	command TEXT NOT NULL DEFAULT '',
	args_json TEXT NOT NULL DEFAULT '[]',
	env_enc TEXT NOT NULL DEFAULT '',
	tool_policy TEXT NOT NULL DEFAULT 'all_except_disabled',
	allowed_tools_json TEXT NOT NULL DEFAULT '[]',
	disabled_tools_json TEXT NOT NULL DEFAULT '[]',
	cached_tools_json TEXT NOT NULL DEFAULT '[]',
	timeout_sec INTEGER NOT NULL DEFAULT 30,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS chat_sessions (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL DEFAULT '',
	project_id TEXT NOT NULL,
	extra_project_ids_json TEXT NOT NULL DEFAULT '[]',
	llm_profile_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'idle',
	status_text TEXT NOT NULL DEFAULT '',
	live_steps_json TEXT NOT NULL DEFAULT '[]',
	last_error TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_updated ON chat_sessions(updated_at DESC);

CREATE TABLE IF NOT EXISTS chat_messages (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	role TEXT NOT NULL,
	content TEXT NOT NULL DEFAULT '',
	steps_json TEXT NOT NULL DEFAULT '[]',
	model_used TEXT NOT NULL DEFAULT '',
	prompt_tokens INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	total_tokens INTEGER NOT NULL DEFAULT 0,
	calls INTEGER NOT NULL DEFAULT 0,
	tokens_estimated INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	FOREIGN KEY (session_id) REFERENCES chat_sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_chat_messages_session_created ON chat_messages(session_id, created_at ASC);
`
	if _, err := s.db.Exec(mcpAndChatSchema); err != nil {
		return err
	}
	return nil
}

// --- Grafana Connections ---

func (s *Store) CreateGrafanaConnection(ctx context.Context, c model.GrafanaConnection) (model.GrafanaConnection, error) {
	now := time.Now().UTC()
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.AuthType == "" {
		if c.Username != "" && c.APIToken == "" {
			c.AuthType = model.GrafanaAuthBasic
		} else {
			c.AuthType = model.GrafanaAuthToken
		}
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Username = strings.TrimSpace(c.Username)
	c.CreatedAt = now
	c.UpdatedAt = now
	encToken, err := s.box.Encrypt(c.APIToken)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	encPass, err := s.box.Encrypt(c.Password)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO grafana_connections (id, name, base_url, auth_type, api_token_enc, username, password_enc, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.BaseURL, string(c.AuthType), encToken, c.Username, encPass, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	c.HasToken = c.APIToken != ""
	c.HasPassword = c.Password != ""
	return c, nil
}

func (s *Store) UpdateGrafanaConnection(ctx context.Context, c model.GrafanaConnection) (model.GrafanaConnection, error) {
	existing, err := s.GetGrafanaConnection(ctx, c.ID, true)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	if c.AuthType == "" {
		c.AuthType = existing.AuthType
	}
	token := c.APIToken
	if token == "" {
		token = existing.APIToken
	}
	pass := c.Password
	if pass == "" {
		pass = existing.Password
	}
	encToken, err := s.box.Encrypt(token)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	encPass, err := s.box.Encrypt(pass)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Username = strings.TrimSpace(c.Username)
	c.UpdatedAt = time.Now().UTC()
	c.CreatedAt = existing.CreatedAt
	_, err = s.db.ExecContext(ctx, `
		UPDATE grafana_connections
		SET name=?, base_url=?, auth_type=?, api_token_enc=?, username=?, password_enc=?, updated_at=?
		WHERE id=?`,
		c.Name, c.BaseURL, string(c.AuthType), encToken, c.Username, encPass, c.UpdatedAt, c.ID,
	)
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	c.APIToken = token
	c.HasToken = token != ""
	c.Password = pass
	c.HasPassword = pass != ""
	return c, nil
}

func (s *Store) DeleteGrafanaConnection(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM grafana_connections WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListGrafanaConnections(ctx context.Context) ([]model.GrafanaConnection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, base_url, auth_type, api_token_enc, username, password_enc, created_at, updated_at
		FROM grafana_connections ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.GrafanaConnection, 0)
	for rows.Next() {
		var c model.GrafanaConnection
		var authType, encToken, encPass string
		if err := rows.Scan(&c.ID, &c.Name, &c.BaseURL, &authType, &encToken, &c.Username, &encPass, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.AuthType = model.GrafanaAuthType(authType)
		c.HasToken = encToken != ""
		c.HasPassword = encPass != ""
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetGrafanaConnection(ctx context.Context, id string, includeSecret bool) (model.GrafanaConnection, error) {
	var c model.GrafanaConnection
	var authType, encToken, encPass string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, base_url, auth_type, api_token_enc, username, password_enc, created_at, updated_at
		FROM grafana_connections WHERE id=?`, id,
	).Scan(&c.ID, &c.Name, &c.BaseURL, &authType, &encToken, &c.Username, &encPass, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.GrafanaConnection{}, ErrNotFound
	}
	if err != nil {
		return model.GrafanaConnection{}, err
	}
	c.AuthType = model.GrafanaAuthType(authType)
	c.HasToken = encToken != ""
	c.HasPassword = encPass != ""
	if includeSecret {
		if encToken != "" {
			dec, err := s.box.Decrypt(encToken)
			if err != nil {
				return model.GrafanaConnection{}, err
			}
			c.APIToken = dec
		}
		if encPass != "" {
			dec, err := s.box.Decrypt(encPass)
			if err != nil {
				return model.GrafanaConnection{}, err
			}
			c.Password = dec
		}
	}
	return c, nil
}

// --- LLM Profiles ---

func (s *Store) CreateLLMProfile(ctx context.Context, p model.LLMProfile) (model.LLMProfile, error) {
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.MaxTokens <= 0 {
		p.MaxTokens = 2048
	}
	if p.ContextWindow < 0 {
		p.ContextWindow = 0
	}
	if p.TimeoutSec <= 0 {
		if p.IsLocal {
			p.TimeoutSec = 300
		} else {
			p.TimeoutSec = 120
		}
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.CreatedAt = now
	p.UpdatedAt = now
	enc, err := s.box.Encrypt(p.APIKey)
	if err != nil {
		return model.LLMProfile{}, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO llm_profiles (
			id, name, provider_type, is_local, base_url, model, api_key_enc,
			use_tools, scrub_pii, temperature, max_tokens, context_window, timeout_sec, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, string(p.ProviderType), boolToInt(p.IsLocal), p.BaseURL, p.Model, enc,
		boolToInt(p.UseTools), boolToInt(p.ScrubPII), p.Temperature, p.MaxTokens, p.ContextWindow, p.TimeoutSec, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		return model.LLMProfile{}, err
	}
	p.HasAPIKey = p.APIKey != ""
	return p, nil
}

func (s *Store) UpdateLLMProfile(ctx context.Context, p model.LLMProfile) (model.LLMProfile, error) {
	existing, err := s.GetLLMProfile(ctx, p.ID, true)
	if err != nil {
		return model.LLMProfile{}, err
	}
	key := p.APIKey
	if key == "" && !p.IsLocal {
		key = existing.APIKey
	} else if key == "" && p.IsLocal && existing.IsLocal {
		key = existing.APIKey
	}
	if p.MaxTokens <= 0 {
		p.MaxTokens = 2048
	}
	if p.ContextWindow < 0 {
		p.ContextWindow = 0
	}
	if p.TimeoutSec <= 0 {
		if p.IsLocal {
			p.TimeoutSec = 300
		} else {
			p.TimeoutSec = 120
		}
	}
	enc, err := s.box.Encrypt(key)
	if err != nil {
		return model.LLMProfile{}, err
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.CreatedAt = existing.CreatedAt
	p.UpdatedAt = time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `
		UPDATE llm_profiles SET
			name=?, provider_type=?, is_local=?, base_url=?, model=?, api_key_enc=?,
			use_tools=?, scrub_pii=?, temperature=?, max_tokens=?, context_window=?, timeout_sec=?, updated_at=?
		WHERE id=?`,
		p.Name, string(p.ProviderType), boolToInt(p.IsLocal), p.BaseURL, p.Model, enc,
		boolToInt(p.UseTools), boolToInt(p.ScrubPII), p.Temperature, p.MaxTokens, p.ContextWindow, p.TimeoutSec, p.UpdatedAt, p.ID,
	)
	if err != nil {
		return model.LLMProfile{}, err
	}
	p.APIKey = key
	p.HasAPIKey = key != ""
	return p, nil
}

func (s *Store) DeleteLLMProfile(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM llm_profiles WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListLLMProfiles(ctx context.Context) ([]model.LLMProfile, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, provider_type, is_local, base_url, model, api_key_enc,
		       use_tools, scrub_pii, temperature, max_tokens, context_window, timeout_sec, created_at, updated_at
		FROM llm_profiles ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.LLMProfile, 0)
	for rows.Next() {
		p, err := scanLLMProfile(rows, nil, false)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetLLMProfile(ctx context.Context, id string, includeSecret bool) (model.LLMProfile, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, provider_type, is_local, base_url, model, api_key_enc,
		       use_tools, scrub_pii, temperature, max_tokens, context_window, timeout_sec, created_at, updated_at
		FROM llm_profiles WHERE id=?`, id)
	p, err := scanLLMProfile(row, s.box, includeSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return model.LLMProfile{}, ErrNotFound
	}
	return p, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanLLMProfile(row scanner, box *crypto.Box, includeSecret bool) (model.LLMProfile, error) {
	var p model.LLMProfile
	var providerType, enc string
	var isLocal, useTools, scrubPII int
	err := row.Scan(
		&p.ID, &p.Name, &providerType, &isLocal, &p.BaseURL, &p.Model, &enc,
		&useTools, &scrubPII, &p.Temperature, &p.MaxTokens, &p.ContextWindow, &p.TimeoutSec, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return model.LLMProfile{}, err
	}
	p.ProviderType = model.LLMProviderType(providerType)
	p.IsLocal = isLocal != 0
	p.UseTools = useTools != 0
	p.ScrubPII = scrubPII != 0
	p.HasAPIKey = enc != ""
	if includeSecret && enc != "" && box != nil {
		dec, err := box.Decrypt(enc)
		if err != nil {
			return model.LLMProfile{}, err
		}
		p.APIKey = dec
	}
	return p, nil
}

// --- Projects ---

func (s *Store) CreateProject(ctx context.Context, p model.Project) (model.Project, error) {
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	applyProjectDefaults(&p)
	p.CreatedAt = now
	p.UpdatedAt = now
	encToken, err := s.box.Encrypt(p.GitLabToken)
	if err != nil {
		return model.Project{}, err
	}
	excludesJSON, _ := json.Marshal(p.ExcludePatterns)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO projects (
			id, name, grafana_connection_id, loki_datasource_uid, logql_query,
			exclude_patterns_json, context_window_sec, context_lines,
			gitlab_repo_url, gitlab_token_enc, git_branch, llm_profile_id, fix_llm_profile_id, related_project_ids, mcp_server_ids,
			poll_interval_sec, lookback_minutes, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.GrafanaConnectionID, p.LokiDatasourceUID, p.LogQLQuery,
		string(excludesJSON), p.ContextWindowSec, p.ContextLines,
		p.GitLabRepoURL, encToken, p.GitBranch, p.LLMProfileID, p.FixLLMProfileID, encodeRelatedProjects(p.RelatedProjectIDs), encodeStringSlice(p.MCPServerIDs),
		p.PollIntervalSec, p.LookbackMinutes, boolToInt(p.Enabled), p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		return model.Project{}, err
	}
	p.HasGitLabToken = p.GitLabToken != ""
	return p, nil
}

func (s *Store) UpdateProject(ctx context.Context, p model.Project) (model.Project, error) {
	existing, err := s.GetProject(ctx, p.ID, true)
	if err != nil {
		return model.Project{}, err
	}
	token := p.GitLabToken
	if token == "" {
		token = existing.GitLabToken
	}
	applyProjectDefaults(&p)
	encToken, err := s.box.Encrypt(token)
	if err != nil {
		return model.Project{}, err
	}
	excludesJSON, _ := json.Marshal(p.ExcludePatterns)
	p.CreatedAt = existing.CreatedAt
	p.UpdatedAt = time.Now().UTC()
	p.LastScanAt = existing.LastScanAt
	p.LastScanStatus = existing.LastScanStatus
	p.LastScanError = existing.LastScanError
	_, err = s.db.ExecContext(ctx, `
		UPDATE projects SET
			name=?, grafana_connection_id=?, loki_datasource_uid=?, logql_query=?,
			exclude_patterns_json=?, context_window_sec=?, context_lines=?,
			gitlab_repo_url=?, gitlab_token_enc=?, git_branch=?, llm_profile_id=?, fix_llm_profile_id=?, related_project_ids=?, mcp_server_ids=?,
			poll_interval_sec=?, lookback_minutes=?, enabled=?, updated_at=?
		WHERE id=?`,
		p.Name, p.GrafanaConnectionID, p.LokiDatasourceUID, p.LogQLQuery,
		string(excludesJSON), p.ContextWindowSec, p.ContextLines,
		p.GitLabRepoURL, encToken, p.GitBranch, p.LLMProfileID, p.FixLLMProfileID, encodeRelatedProjects(p.RelatedProjectIDs), encodeStringSlice(p.MCPServerIDs),
		p.PollIntervalSec, p.LookbackMinutes, boolToInt(p.Enabled), p.UpdatedAt, p.ID,
	)
	if err != nil {
		return model.Project{}, err
	}
	p.GitLabToken = token
	p.HasGitLabToken = token != ""
	return p, nil
}

func (s *Store) UpdateProjectScanState(ctx context.Context, projectID, status, errMsg string, scannedAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE projects SET last_scan_at=?, last_scan_status=?, last_scan_error=?, updated_at=? WHERE id=?`,
		scannedAt.UTC(), status, errMsg, time.Now().UTC(), projectID,
	)
	return err
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListProjects(ctx context.Context) ([]model.Project, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, grafana_connection_id, loki_datasource_uid, logql_query,
		       exclude_patterns_json, context_window_sec, context_lines,
		       gitlab_repo_url, gitlab_token_enc, git_branch, llm_profile_id, COALESCE(fix_llm_profile_id, ''),
		       COALESCE(related_project_ids, '[]'), COALESCE(mcp_server_ids, '[]'),
		       poll_interval_sec, lookback_minutes, enabled, last_scan_at,
		       last_scan_status, last_scan_error, created_at, updated_at
		FROM projects ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Project, 0)
	for rows.Next() {
		p, err := scanProject(rows, nil, false)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProject(ctx context.Context, id string, includeSecret bool) (model.Project, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, grafana_connection_id, loki_datasource_uid, logql_query,
		       exclude_patterns_json, context_window_sec, context_lines,
		       gitlab_repo_url, gitlab_token_enc, git_branch, llm_profile_id, COALESCE(fix_llm_profile_id, ''),
		       COALESCE(related_project_ids, '[]'), COALESCE(mcp_server_ids, '[]'),
		       poll_interval_sec, lookback_minutes, enabled, last_scan_at,
		       last_scan_status, last_scan_error, created_at, updated_at
		FROM projects WHERE id=?`, id)
	p, err := scanProject(row, s.box, includeSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Project{}, ErrNotFound
	}
	return p, err
}

func scanProject(row scanner, box *crypto.Box, includeSecret bool) (model.Project, error) {
	var p model.Project
	var excludesJSON, encToken, relatedJSON, mcpJSON string
	var enabled int
	var lastScanAt sql.NullTime
	err := row.Scan(
		&p.ID, &p.Name, &p.GrafanaConnectionID, &p.LokiDatasourceUID, &p.LogQLQuery,
		&excludesJSON, &p.ContextWindowSec, &p.ContextLines,
		&p.GitLabRepoURL, &encToken, &p.GitBranch, &p.LLMProfileID, &p.FixLLMProfileID, &relatedJSON, &mcpJSON,
		&p.PollIntervalSec, &p.LookbackMinutes, &enabled, &lastScanAt,
		&p.LastScanStatus, &p.LastScanError, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return model.Project{}, err
	}
	p.Enabled = enabled != 0
	p.HasGitLabToken = encToken != ""
	if lastScanAt.Valid {
		t := lastScanAt.Time
		p.LastScanAt = &t
	}
	p.ExcludePatterns = []string{}
	_ = json.Unmarshal([]byte(excludesJSON), &p.ExcludePatterns)
	p.RelatedProjectIDs = decodeRelatedProjects(relatedJSON)
	p.MCPServerIDs = decodeStringSlice(mcpJSON)
	if includeSecret && encToken != "" && box != nil {
		dec, err := box.Decrypt(encToken)
		if err != nil {
			return model.Project{}, err
		}
		p.GitLabToken = dec
	}
	return p, nil
}

func applyProjectDefaults(p *model.Project) {
	if p.ExcludePatterns == nil {
		p.ExcludePatterns = []string{}
	}
	if p.ContextWindowSec <= 0 {
		p.ContextWindowSec = 30
	}
	if p.ContextLines <= 0 {
		p.ContextLines = 15
	}
	if p.GitBranch == "" {
		p.GitBranch = "main"
	}
	p.FixLLMProfileID = strings.TrimSpace(p.FixLLMProfileID)
	p.RelatedProjectIDs = normalizeRelatedProjects(p.RelatedProjectIDs, p.ID)
	p.MCPServerIDs = normalizeStringSlice(p.MCPServerIDs)
	if p.PollIntervalSec < 15 {
		p.PollIntervalSec = 120
	}
	if p.LookbackMinutes <= 0 {
		p.LookbackMinutes = 15
	}
	p.GitLabRepoURL = strings.TrimSpace(p.GitLabRepoURL)
}

func normalizeRelatedProjects(ids []string, selfID string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || id == selfID {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func encodeRelatedProjects(ids []string) string {
	if ids == nil {
		ids = []string{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeRelatedProjects(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return []string{}
	}
	return out
}

// --- Incidents ---

const incidentSelectCols = `
		SELECT i.id, i.project_id, COALESCE(p.name, ''), COALESCE(i.source_type, 'log'), i.fingerprint, i.status, i.needs_action,
		       i.severity, i.category, i.summary, i.root_cause, i.recommended_actions_json,
		       i.evidence_json, i.agent_steps_json, i.confidence, i.raw_log, i.context_logs_json,
		       COALESCE(i.metric_data_json, ''), i.labels_json, i.occurrences, i.first_seen_at, i.last_seen_at, i.analyzed_at,
		       i.analysis_error, i.llm_model_used,
		       COALESCE(i.llm_prompt_tokens, 0), COALESCE(i.llm_completion_tokens, 0), COALESCE(i.llm_total_tokens, 0),
		       COALESCE(i.llm_calls, 0), COALESCE(i.llm_tokens_estimated, 0),
		       COALESCE(i.tracker_issue_key, ''), COALESCE(i.tracker_issue_url, ''),
		       COALESCE(i.fix_status, ''), COALESCE(i.fix_branch, ''), COALESCE(i.fix_commit, ''),
		       COALESCE(i.fix_summary, ''), COALESCE(i.fix_error, ''), COALESCE(i.fix_url, ''),
		       i.created_at, i.updated_at
		FROM incidents i
		LEFT JOIN projects p ON p.id = i.project_id`

func (s *Store) FindIncidentByFingerprint(ctx context.Context, projectID, fp string) (model.Incident, error) {
	row := s.db.QueryRowContext(ctx, incidentSelectCols+` WHERE i.project_id=? AND i.fingerprint=?`, projectID, fp)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Incident{}, ErrNotFound
	}
	return inc, err
}

func (s *Store) CreateIncident(ctx context.Context, inc model.Incident) (model.Incident, error) {
	now := time.Now().UTC()
	if inc.ID == "" {
		inc.ID = uuid.NewString()
	}
	if inc.SourceType == "" {
		inc.SourceType = model.IncidentSourceLog
	}
	if inc.Status == "" {
		inc.Status = model.IncidentStatusAnalyzing
	}
	if inc.Severity == "" {
		inc.Severity = model.SeverityMedium
	}
	if inc.Category == "" {
		inc.Category = "unknown"
	}
	if inc.Occurrences <= 0 {
		inc.Occurrences = 1
	}
	if inc.FirstSeenAt.IsZero() {
		inc.FirstSeenAt = now
	}
	if inc.LastSeenAt.IsZero() {
		inc.LastSeenAt = now
	}
	inc.CreatedAt = now
	inc.UpdatedAt = now

	actionsJSON := mustJSON(inc.RecommendedActions, "[]")
	evidenceJSON := mustJSON(inc.Evidence, "[]")
	stepsJSON := mustJSON(inc.AgentSteps, "[]")
	ctxLogsJSON := mustJSON(inc.ContextLogs, "[]")
	labelsJSON := mustJSON(inc.Labels, "{}")
	metricJSON := ""
	if inc.MetricData != nil {
		metricJSON = mustJSON(inc.MetricData, "")
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO incidents (
			id, project_id, source_type, fingerprint, status, needs_action, severity, category,
			summary, root_cause, recommended_actions_json, evidence_json, agent_steps_json,
			confidence, raw_log, context_logs_json, metric_data_json, labels_json, occurrences,
			first_seen_at, last_seen_at, analyzed_at, analysis_error, llm_model_used,
			llm_prompt_tokens, llm_completion_tokens, llm_total_tokens, llm_calls, llm_tokens_estimated,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.ID, inc.ProjectID, string(inc.SourceType), inc.Fingerprint, string(inc.Status), boolToInt(inc.NeedsAction),
		string(inc.Severity), inc.Category, inc.Summary, inc.RootCause,
		actionsJSON, evidenceJSON, stepsJSON, inc.Confidence, inc.RawLog,
		ctxLogsJSON, metricJSON, labelsJSON, inc.Occurrences, inc.FirstSeenAt.UTC(), inc.LastSeenAt.UTC(),
		inc.AnalyzedAt, inc.AnalysisError, inc.LLMModelUsed,
		inc.LLMPromptTokens, inc.LLMCompletionTokens, inc.LLMTotalTokens, inc.LLMCalls, boolToInt(inc.LLMTokensEstimated),
		inc.CreatedAt, inc.UpdatedAt,
	)
	return inc, err
}

func (s *Store) UpdateIncidentAnalysis(ctx context.Context, inc model.Incident) error {
	now := time.Now().UTC()
	actionsJSON := mustJSON(inc.RecommendedActions, "[]")
	evidenceJSON := mustJSON(inc.Evidence, "[]")
	stepsJSON := mustJSON(inc.AgentSteps, "[]")
	_, err := s.db.ExecContext(ctx, `
		UPDATE incidents SET
			status=?, needs_action=?, severity=?, category=?, summary=?, root_cause=?,
			recommended_actions_json=?, evidence_json=?, agent_steps_json=?, confidence=?,
			analyzed_at=?, analysis_error=?, llm_model_used=?,
			llm_prompt_tokens=?, llm_completion_tokens=?, llm_total_tokens=?, llm_calls=?, llm_tokens_estimated=?,
			updated_at=?
		WHERE id=?`,
		string(inc.Status), boolToInt(inc.NeedsAction), string(inc.Severity), inc.Category,
		inc.Summary, inc.RootCause, actionsJSON, evidenceJSON, stepsJSON, inc.Confidence,
		inc.AnalyzedAt, inc.AnalysisError, inc.LLMModelUsed,
		inc.LLMPromptTokens, inc.LLMCompletionTokens, inc.LLMTotalTokens, inc.LLMCalls, boolToInt(inc.LLMTokensEstimated),
		now, inc.ID,
	)
	return err
}

func (s *Store) IncrementIncidentOccurrence(ctx context.Context, id string, addCount int, lastSeen time.Time, latestLog string) error {
	if addCount <= 0 {
		addCount = 1
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE incidents SET
			occurrences = occurrences + ?,
			last_seen_at = CASE WHEN last_seen_at < ? THEN ? ELSE last_seen_at END,
			raw_log = CASE WHEN ? != '' THEN ? ELSE raw_log END,
			updated_at = ?
		WHERE id=?`,
		addCount, lastSeen.UTC(), lastSeen.UTC(), latestLog, latestLog, time.Now().UTC(), id,
	)
	return err
}

func (s *Store) UpdateIncidentStatus(ctx context.Context, id string, status model.IncidentStatus) error {
	res, err := s.db.ExecContext(ctx, `UPDATE incidents SET status=?, updated_at=? WHERE id=?`,
		string(status), time.Now().UTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteIncident(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM incidents WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteIncidentsByIDs(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	// Deduplicate while preserving order for stable SQL placeholders.
	seen := make(map[string]struct{}, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return 0, nil
	}

	placeholders := make([]string, len(unique))
	args := make([]any, len(unique))
	for i, id := range unique {
		placeholders[i] = "?"
		args[i] = id
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM incidents WHERE id IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) DeleteIncidents(ctx context.Context, f model.IncidentFilter) (int, error) {
	where, args := buildIncidentWhere(f)
	if len(where) == 0 {
		return 0, fmt.Errorf("refusing to delete all incidents without an explicit filter")
	}
	query := `DELETE FROM incidents WHERE ` + strings.Join(where, " AND ")
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) DeleteAllIncidents(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM incidents`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// buildIncidentWhere builds WHERE clauses for the incidents table (without i. alias).
func buildIncidentWhere(f model.IncidentFilter) ([]string, []any) {
	var where []string
	var args []any

	if f.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, f.ProjectID)
	}
	statuses := f.Statuses
	if f.Status != "" {
		statuses = append(statuses, f.Status)
	}
	if len(statuses) == 1 {
		where = append(where, "status = ?")
		args = append(args, statuses[0])
	} else if len(statuses) > 1 {
		ph := make([]string, len(statuses))
		for i, st := range statuses {
			ph[i] = "?"
			args = append(args, st)
		}
		where = append(where, "status IN ("+strings.Join(ph, ",")+")")
	}
	if f.Severity != "" {
		where = append(where, "severity = ?")
		args = append(args, f.Severity)
	}
	if f.NeedsAction != nil {
		where = append(where, "needs_action = ?")
		args = append(args, boolToInt(*f.NeedsAction))
	}
	if f.Search != "" {
		q := "%" + strings.ToLower(strings.TrimSpace(f.Search)) + "%"
		where = append(where, "(LOWER(summary) LIKE ? OR LOWER(raw_log) LIKE ? OR LOWER(root_cause) LIKE ?)")
		args = append(args, q, q, q)
	}
	if clause, clauseArgs := sourceTypeWhere("source_type", f.SourceType); clause != "" {
		where = append(where, clause)
		args = append(args, clauseArgs...)
	}
	return where, args
}

// sourceTypeWhere limits incidents to logs or charts.
// "log" keeps every row that is not a chart, including older rows stored as an empty source.
func sourceTypeWhere(column, source string) (string, []any) {
	switch source {
	case string(model.IncidentSourceMetric):
		return column + " = ?", []any{string(model.IncidentSourceMetric)}
	case string(model.IncidentSourceLog):
		return "COALESCE(NULLIF(" + column + ", ''), 'log') <> ?", []any{string(model.IncidentSourceMetric)}
	default:
		return "", nil
	}
}

func (s *Store) GetIncident(ctx context.Context, id string) (model.Incident, error) {
	row := s.db.QueryRowContext(ctx, incidentSelectCols+` WHERE i.id=?`, id)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Incident{}, ErrNotFound
	}
	return inc, err
}

func (s *Store) ListIncidents(ctx context.Context, f model.IncidentFilter) ([]model.Incident, error) {
	var where []string
	var args []any

	if f.ProjectID != "" {
		where = append(where, "i.project_id = ?")
		args = append(args, f.ProjectID)
	}
	if f.Status != "" {
		where = append(where, "i.status = ?")
		args = append(args, f.Status)
	}
	if f.Severity != "" {
		where = append(where, "i.severity = ?")
		args = append(args, f.Severity)
	}
	if f.NeedsAction != nil {
		where = append(where, "i.needs_action = ?")
		args = append(args, boolToInt(*f.NeedsAction))
	}
	if f.Search != "" {
		q := "%" + strings.ToLower(strings.TrimSpace(f.Search)) + "%"
		where = append(where, "(LOWER(i.summary) LIKE ? OR LOWER(i.raw_log) LIKE ? OR LOWER(i.root_cause) LIKE ?)")
		args = append(args, q, q, q)
	}
	if clause, clauseArgs := sourceTypeWhere("i.source_type", f.SourceType); clause != "" {
		where = append(where, clause)
		args = append(args, clauseArgs...)
	}

	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	query := incidentSelectCols
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY i.last_seen_at DESC LIMIT ? OFFSET ?"
	args = append(args, limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Incident, 0)
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

func (s *Store) GetIncidentStats(ctx context.Context, projectID, sourceType string) (model.IncidentStats, error) {
	var stats model.IncidentStats
	query := `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'open' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'open' AND needs_action = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'open' AND severity = 'critical' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'open' AND severity = 'high' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'ignored' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'resolved' THEN 1 ELSE 0 END), 0)
		FROM incidents`
	var where []string
	var args []any
	if projectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, projectID)
	}
	if clause, clauseArgs := sourceTypeWhere("source_type", sourceType); clause != "" {
		where = append(where, clause)
		args = append(args, clauseArgs...)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	err := s.db.QueryRowContext(ctx, query, args...).Scan(
		&stats.Total, &stats.Open, &stats.NeedsAction, &stats.Critical, &stats.High, &stats.Ignored, &stats.Resolved,
	)
	return stats, err
}

func scanIncident(row scanner) (model.Incident, error) {
	var inc model.Incident
	var sourceType, status, severity string
	var needsAction, tokensEstimated int
	var actionsJSON, evidenceJSON, stepsJSON, ctxLogsJSON, metricJSON, labelsJSON string
	var analyzedAt sql.NullTime

	err := row.Scan(
		&inc.ID, &inc.ProjectID, &inc.ProjectName, &sourceType, &inc.Fingerprint, &status, &needsAction,
		&severity, &inc.Category, &inc.Summary, &inc.RootCause, &actionsJSON,
		&evidenceJSON, &stepsJSON, &inc.Confidence, &inc.RawLog, &ctxLogsJSON,
		&metricJSON, &labelsJSON, &inc.Occurrences, &inc.FirstSeenAt, &inc.LastSeenAt, &analyzedAt,
		&inc.AnalysisError, &inc.LLMModelUsed,
		&inc.LLMPromptTokens, &inc.LLMCompletionTokens, &inc.LLMTotalTokens, &inc.LLMCalls, &tokensEstimated,
		&inc.TrackerIssueKey, &inc.TrackerIssueURL,
		&inc.FixStatus, &inc.FixBranch, &inc.FixCommit, &inc.FixSummary, &inc.FixError, &inc.FixURL,
		&inc.CreatedAt, &inc.UpdatedAt,
	)
	if err != nil {
		return model.Incident{}, err
	}
	inc.SourceType = model.IncidentSourceType(sourceType)
	if inc.SourceType == "" {
		inc.SourceType = model.IncidentSourceLog
	}
	inc.Status = model.IncidentStatus(status)
	inc.Severity = model.IncidentSeverity(severity)
	inc.NeedsAction = needsAction != 0
	inc.LLMTokensEstimated = tokensEstimated != 0
	if analyzedAt.Valid {
		t := analyzedAt.Time
		inc.AnalyzedAt = &t
	}
	inc.RecommendedActions = []string{}
	inc.Evidence = []model.CodeEvidence{}
	inc.AgentSteps = []model.AgentStep{}
	inc.ContextLogs = []model.LogEntry{}
	inc.Labels = map[string]string{}
	_ = json.Unmarshal([]byte(actionsJSON), &inc.RecommendedActions)
	_ = json.Unmarshal([]byte(evidenceJSON), &inc.Evidence)
	_ = json.Unmarshal([]byte(stepsJSON), &inc.AgentSteps)
	_ = json.Unmarshal([]byte(ctxLogsJSON), &inc.ContextLogs)
	_ = json.Unmarshal([]byte(labelsJSON), &inc.Labels)
	if metricJSON != "" {
		var snap model.MetricSnapshot
		if err := json.Unmarshal([]byte(metricJSON), &snap); err == nil {
			inc.MetricData = &snap
		}
	}
	return inc, nil
}

// --- Scan Runs ---

func (s *Store) CreateScanRun(ctx context.Context, run model.ScanRun) (model.ScanRun, error) {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_runs (id, project_id, started_at, finished_at, status, logs_fetched, unique_errors, new_incidents, error_message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.ProjectID, run.StartedAt.UTC(), run.FinishedAt, run.Status,
		run.LogsFetched, run.UniqueErrors, run.NewIncidents, run.ErrorMessage,
	)
	return run, err
}

func (s *Store) FinishScanRun(ctx context.Context, run model.ScanRun) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_runs SET finished_at=?, status=?, logs_fetched=?, unique_errors=?, new_incidents=?, error_message=?
		WHERE id=?`,
		now, run.Status, run.LogsFetched, run.UniqueErrors, run.NewIncidents, run.ErrorMessage, run.ID,
	)
	return err
}

func (s *Store) ListScanRuns(ctx context.Context, projectID string, limit int) ([]model.ScanRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `
		SELECT r.id, r.project_id, COALESCE(p.name, ''), r.started_at, r.finished_at,
		       r.status, r.logs_fetched, r.unique_errors, r.new_incidents, r.error_message
		FROM scan_runs r
		LEFT JOIN projects p ON p.id = r.project_id`
	var args []any
	if projectID != "" {
		query += " WHERE r.project_id = ?"
		args = append(args, projectID)
	}
	query += " ORDER BY r.started_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.ScanRun, 0)
	for rows.Next() {
		var r model.ScanRun
		var finished sql.NullTime
		if err := rows.Scan(
			&r.ID, &r.ProjectID, &r.ProjectName, &r.StartedAt, &finished,
			&r.Status, &r.LogsFetched, &r.UniqueErrors, &r.NewIncidents, &r.ErrorMessage,
		); err != nil {
			return nil, err
		}
		if finished.Valid {
			t := finished.Time
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mustJSON(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return fallback
	}
	return string(b)
}
