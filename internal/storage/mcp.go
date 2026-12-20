package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"logsentinel/internal/crypto"
	"logsentinel/internal/model"
)

func (s *Store) CreateMCPServer(ctx context.Context, srv model.MCPServer) (model.MCPServer, error) {
	now := time.Now().UTC()
	if srv.ID == "" {
		srv.ID = uuid.NewString()
	}
	applyMCPDefaults(&srv)
	srv.CreatedAt = now
	srv.UpdatedAt = now

	headersEnc, err := encryptStringMap(s.box, srv.Headers)
	if err != nil {
		return model.MCPServer{}, err
	}
	envEnc, err := encryptStringMap(s.box, srv.Env)
	if err != nil {
		return model.MCPServer{}, err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO mcp_servers (
			id, name, description, transport, url, headers_enc,
			command, args_json, env_enc,
			tool_policy, allowed_tools_json, disabled_tools_json, cached_tools_json,
			timeout_sec, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		srv.ID, srv.Name, srv.Description, string(srv.Transport), srv.URL, headersEnc,
		srv.Command, encodeStringSlice(srv.Args), envEnc,
		string(srv.ToolPolicy), encodeStringSlice(srv.AllowedTools), encodeStringSlice(srv.DisabledTools), encodeMCPTools(srv.CachedTools),
		srv.TimeoutSec, boolToInt(srv.Enabled), srv.CreatedAt, srv.UpdatedAt,
	)
	if err != nil {
		return model.MCPServer{}, err
	}
	srv.HeaderKeys = sortedMapKeys(srv.Headers)
	srv.HasHeaders = len(srv.HeaderKeys) > 0
	srv.EnvKeys = sortedMapKeys(srv.Env)
	srv.HasEnv = len(srv.EnvKeys) > 0
	srv.Headers = nil
	srv.Env = nil
	return srv, nil
}

func (s *Store) UpdateMCPServer(ctx context.Context, srv model.MCPServer) (model.MCPServer, error) {
	existing, err := s.GetMCPServer(ctx, srv.ID, true)
	if err != nil {
		return model.MCPServer{}, err
	}
	headers := mergeSecretMap(existing.Headers, srv.Headers)
	env := mergeSecretMap(existing.Env, srv.Env)

	if srv.CachedTools == nil {
		srv.CachedTools = existing.CachedTools
	}
	applyMCPDefaults(&srv)
	srv.CreatedAt = existing.CreatedAt
	srv.UpdatedAt = time.Now().UTC()

	headersEnc, err := encryptStringMap(s.box, headers)
	if err != nil {
		return model.MCPServer{}, err
	}
	envEnc, err := encryptStringMap(s.box, env)
	if err != nil {
		return model.MCPServer{}, err
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE mcp_servers SET
			name=?, description=?, transport=?, url=?, headers_enc=?,
			command=?, args_json=?, env_enc=?,
			tool_policy=?, allowed_tools_json=?, disabled_tools_json=?, cached_tools_json=?,
			timeout_sec=?, enabled=?, updated_at=?
		WHERE id=?`,
		srv.Name, srv.Description, string(srv.Transport), srv.URL, headersEnc,
		srv.Command, encodeStringSlice(srv.Args), envEnc,
		string(srv.ToolPolicy), encodeStringSlice(srv.AllowedTools), encodeStringSlice(srv.DisabledTools), encodeMCPTools(srv.CachedTools),
		srv.TimeoutSec, boolToInt(srv.Enabled), srv.UpdatedAt, srv.ID,
	)
	if err != nil {
		return model.MCPServer{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.MCPServer{}, ErrNotFound
	}
	srv.HeaderKeys = sortedMapKeys(headers)
	srv.HasHeaders = len(srv.HeaderKeys) > 0
	srv.EnvKeys = sortedMapKeys(env)
	srv.HasEnv = len(srv.EnvKeys) > 0
	srv.Headers = nil
	srv.Env = nil
	return srv, nil
}

func (s *Store) UpdateMCPServerCachedTools(ctx context.Context, id string, tools []model.MCPToolInfo) error {
	if tools == nil {
		tools = []model.MCPToolInfo{}
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE mcp_servers SET cached_tools_json=?, updated_at=? WHERE id=?`,
		encodeMCPTools(tools), time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteMCPServer(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// Detach deleted MCP server ID from projects cleanly.
	projects, err := s.ListProjects(ctx)
	if err == nil {
		for _, p := range projects {
			if !containsString(p.MCPServerIDs, id) {
				continue
			}
			filtered := make([]string, 0, len(p.MCPServerIDs))
			for _, mid := range p.MCPServerIDs {
				if mid != id {
					filtered = append(filtered, mid)
				}
			}
			_, _ = s.db.ExecContext(ctx, `UPDATE projects SET mcp_server_ids=?, updated_at=? WHERE id=?`,
				encodeStringSlice(filtered), time.Now().UTC(), p.ID)
		}
	}
	return nil
}

func (s *Store) ListMCPServers(ctx context.Context) ([]model.MCPServer, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, description, transport, url, headers_enc,
		       command, args_json, env_enc,
		       tool_policy, allowed_tools_json, disabled_tools_json, cached_tools_json,
		       timeout_sec, enabled, created_at, updated_at
		FROM mcp_servers ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.MCPServer, 0)
	for rows.Next() {
		srv, err := scanMCPServer(rows, s.box, false)
		if err != nil {
			return nil, err
		}
		out = append(out, srv)
	}
	return out, rows.Err()
}

func (s *Store) GetMCPServer(ctx context.Context, id string, includeSecrets bool) (model.MCPServer, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, transport, url, headers_enc,
		       command, args_json, env_enc,
		       tool_policy, allowed_tools_json, disabled_tools_json, cached_tools_json,
		       timeout_sec, enabled, created_at, updated_at
		FROM mcp_servers WHERE id=?`, id)
	srv, err := scanMCPServer(row, s.box, includeSecrets)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MCPServer{}, ErrNotFound
	}
	return srv, err
}

func scanMCPServer(row scanner, box *crypto.Box, includeSecrets bool) (model.MCPServer, error) {
	var srv model.MCPServer
	var transport, headersEnc, argsJSON, envEnc, policy, allowedJSON, disabledJSON, cachedJSON string
	var enabled int
	err := row.Scan(
		&srv.ID, &srv.Name, &srv.Description, &transport, &srv.URL, &headersEnc,
		&srv.Command, &argsJSON, &envEnc,
		&policy, &allowedJSON, &disabledJSON, &cachedJSON,
		&srv.TimeoutSec, &enabled, &srv.CreatedAt, &srv.UpdatedAt,
	)
	if err != nil {
		return model.MCPServer{}, err
	}
	srv.Transport = model.MCPTransportType(transport)
	srv.ToolPolicy = model.MCPToolPolicy(policy)
	srv.Enabled = enabled != 0
	srv.Args = decodeStringSlice(argsJSON)
	srv.AllowedTools = decodeStringSlice(allowedJSON)
	srv.DisabledTools = decodeStringSlice(disabledJSON)
	srv.CachedTools = decodeMCPTools(cachedJSON)

	if headersEnc != "" && box != nil {
		if m, err := decryptStringMap(box, headersEnc); err == nil && len(m) > 0 {
			srv.HeaderKeys = sortedMapKeys(m)
			srv.HasHeaders = true
			if includeSecrets {
				srv.Headers = m
			}
		}
	}
	if envEnc != "" && box != nil {
		if m, err := decryptStringMap(box, envEnc); err == nil && len(m) > 0 {
			srv.EnvKeys = sortedMapKeys(m)
			srv.HasEnv = true
			if includeSecrets {
				srv.Env = m
			}
		}
	}
	return srv, nil
}

func applyMCPDefaults(srv *model.MCPServer) {
	srv.Name = strings.TrimSpace(srv.Name)
	srv.Description = strings.TrimSpace(srv.Description)
	if srv.Transport != model.MCPTransportStdio {
		srv.Transport = model.MCPTransportHTTP
	}
	srv.URL = strings.TrimSpace(srv.URL)
	srv.Command = strings.TrimSpace(srv.Command)
	if srv.Args == nil {
		srv.Args = []string{}
	}
	if srv.ToolPolicy != model.MCPToolPolicyAllowlist {
		srv.ToolPolicy = model.MCPToolPolicyAllExceptDisabled
	}
	srv.AllowedTools = normalizeStringSlice(srv.AllowedTools)
	srv.DisabledTools = normalizeStringSlice(srv.DisabledTools)
	if srv.CachedTools == nil {
		srv.CachedTools = []model.MCPToolInfo{}
	}
	if srv.TimeoutSec <= 0 {
		srv.TimeoutSec = 30
	}
	if srv.TimeoutSec > 300 {
		srv.TimeoutSec = 300
	}
}

func encryptStringMap(box *crypto.Box, m map[string]string) (string, error) {
	clean := make(map[string]string, len(m))
	for k, v := range m {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		clean[k] = v
	}
	if len(clean) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	return box.Encrypt(string(raw))
}

func decryptStringMap(box *crypto.Box, enc string) (map[string]string, error) {
	if enc == "" {
		return nil, nil
	}
	dec, err := box.Decrypt(enc)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(dec), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// mergeSecretMap merges an incoming map onto an existing secret map.
// If incoming is nil, all existing entries are preserved.
// If incoming is non-nil, keys with empty values keep their existing secret value,
// new/non-empty values replace them, and omitted keys are removed.
func mergeSecretMap(existing, incoming map[string]string) map[string]string {
	if incoming == nil {
		if existing == nil {
			return nil
		}
		cp := make(map[string]string, len(existing))
		for k, v := range existing {
			cp[k] = v
		}
		return cp
	}
	out := make(map[string]string, len(incoming))
	for k, v := range incoming {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if v == "" {
			if prev, ok := existing[k]; ok && prev != "" {
				out[k] = prev
			}
			continue
		}
		out[k] = v
	}
	return out
}

func sortedMapKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func encodeMCPTools(tools []model.MCPToolInfo) string {
	if tools == nil {
		tools = []model.MCPToolInfo{}
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeMCPTools(raw string) []model.MCPToolInfo {
	out := []model.MCPToolInfo{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return []model.MCPToolInfo{}
	}
	return out
}

func normalizeStringSlice(items []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(items))
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func encodeStringSlice(items []string) string {
	if items == nil {
		items = []string{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeStringSlice(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return []string{}
	}
	return normalizeStringSlice(out)
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
