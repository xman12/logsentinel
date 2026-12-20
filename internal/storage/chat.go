package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"logsentinel/internal/model"
)

func (s *Store) CreateChatSession(ctx context.Context, sess model.ChatSession) (model.ChatSession, error) {
	now := time.Now().UTC()
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	sess.Title = strings.TrimSpace(sess.Title)
	if sess.Title == "" {
		sess.Title = "Новое расследование"
	}
	sess.ExtraProjectIDs = normalizeRelatedProjects(sess.ExtraProjectIDs, sess.ProjectID)
	if sess.Status == "" {
		sess.Status = "idle"
	}
	if sess.LiveSteps == nil {
		sess.LiveSteps = []model.AgentStep{}
	}
	sess.CreatedAt = now
	sess.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chat_sessions (
			id, title, project_id, extra_project_ids_json, llm_profile_id,
			status, status_text, live_steps_json, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Title, sess.ProjectID, encodeStringSlice(sess.ExtraProjectIDs), sess.LLMProfileID,
		sess.Status, sess.StatusText, encodeSteps(sess.LiveSteps), sess.LastError, sess.CreatedAt, sess.UpdatedAt,
	)
	if err != nil {
		return model.ChatSession{}, err
	}
	return s.GetChatSession(ctx, sess.ID)
}

func (s *Store) UpdateChatSession(ctx context.Context, id, title, projectID string, extraProjectIDs []string, llmProfileID string) (model.ChatSession, error) {
	existing, err := s.GetChatSession(ctx, id)
	if err != nil {
		return model.ChatSession{}, err
	}
	if strings.TrimSpace(title) != "" {
		existing.Title = strings.TrimSpace(title)
	}
	if strings.TrimSpace(projectID) != "" {
		existing.ProjectID = strings.TrimSpace(projectID)
	}
	if extraProjectIDs != nil {
		existing.ExtraProjectIDs = normalizeRelatedProjects(extraProjectIDs, existing.ProjectID)
	}
	if llmProfileID != "" {
		existing.LLMProfileID = strings.TrimSpace(llmProfileID)
	}
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `
		UPDATE chat_sessions SET title=?, project_id=?, extra_project_ids_json=?, llm_profile_id=?, updated_at=? WHERE id=?`,
		existing.Title, existing.ProjectID, encodeStringSlice(existing.ExtraProjectIDs), existing.LLMProfileID, now, id,
	)
	if err != nil {
		return model.ChatSession{}, err
	}
	return s.GetChatSession(ctx, id)
}

func (s *Store) SetChatSessionState(ctx context.Context, id, status, statusText string, liveSteps []model.AgentStep, lastError string) error {
	if liveSteps == nil {
		liveSteps = []model.AgentStep{}
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE chat_sessions SET status=?, status_text=?, live_steps_json=?, last_error=?, updated_at=? WHERE id=?`,
		status, statusText, encodeSteps(liveSteps), lastError, time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetChatSessionTitle(ctx context.Context, id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chat_sessions SET title=?, updated_at=? WHERE id=?`, title, time.Now().UTC(), id)
	return err
}

func (s *Store) DeleteChatSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_sessions WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListChatSessions(ctx context.Context) ([]model.ChatSession, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.title, s.project_id, COALESCE(p.name, ''),
		       s.extra_project_ids_json, s.llm_profile_id, COALESCE(l.name, ''),
		       s.status, s.status_text, s.live_steps_json, s.last_error,
		       (SELECT COUNT(*) FROM chat_messages m WHERE m.session_id = s.id),
		       s.created_at, s.updated_at
		FROM chat_sessions s
		LEFT JOIN projects p ON p.id = s.project_id
		LEFT JOIN llm_profiles l ON l.id = s.llm_profile_id
		ORDER BY s.updated_at DESC
		LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.ChatSession, 0)
	for rows.Next() {
		sess, err := scanChatSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) GetChatSession(ctx context.Context, id string) (model.ChatSession, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.title, s.project_id, COALESCE(p.name, ''),
		       s.extra_project_ids_json, s.llm_profile_id, COALESCE(l.name, ''),
		       s.status, s.status_text, s.live_steps_json, s.last_error,
		       (SELECT COUNT(*) FROM chat_messages m WHERE m.session_id = s.id),
		       s.created_at, s.updated_at
		FROM chat_sessions s
		LEFT JOIN projects p ON p.id = s.project_id
		LEFT JOIN llm_profiles l ON l.id = s.llm_profile_id
		WHERE s.id=?`, id)
	sess, err := scanChatSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ChatSession{}, ErrNotFound
	}
	return sess, err
}

func (s *Store) GetChatSessionDetail(ctx context.Context, id string) (model.ChatSessionDetail, error) {
	sess, err := s.GetChatSession(ctx, id)
	if err != nil {
		return model.ChatSessionDetail{}, err
	}
	msgs, err := s.ListChatMessages(ctx, id)
	if err != nil {
		return model.ChatSessionDetail{}, err
	}
	return model.ChatSessionDetail{
		ChatSession: sess,
		Messages:    msgs,
	}, nil
}

func (s *Store) AppendChatMessage(ctx context.Context, msg model.ChatMessage) (model.ChatMessage, error) {
	if msg.ID == "" {
		msg.ID = uuid.NewString()
	}
	if msg.Steps == nil {
		msg.Steps = []model.AgentStep{}
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chat_messages (
			id, session_id, role, content, steps_json, model_used,
			prompt_tokens, completion_tokens, total_tokens, calls, tokens_estimated, error, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ID, msg.SessionID, msg.Role, msg.Content, encodeSteps(msg.Steps), msg.ModelUsed,
		msg.PromptTokens, msg.CompletionTokens, msg.TotalTokens, msg.Calls, boolToInt(msg.TokensEstimated), msg.Error, msg.CreatedAt,
	)
	if err != nil {
		return model.ChatMessage{}, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE chat_sessions SET updated_at=? WHERE id=?`, time.Now().UTC(), msg.SessionID)
	return msg, nil
}

func (s *Store) ListChatMessages(ctx context.Context, sessionID string) ([]model.ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, role, content, steps_json, model_used,
		       prompt_tokens, completion_tokens, total_tokens, calls, tokens_estimated, error, created_at
		FROM chat_messages
		WHERE session_id=?
		ORDER BY created_at ASC, rowid ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.ChatMessage, 0)
	for rows.Next() {
		var m model.ChatMessage
		var stepsJSON string
		var est int
		if err := rows.Scan(
			&m.ID, &m.SessionID, &m.Role, &m.Content, &stepsJSON, &m.ModelUsed,
			&m.PromptTokens, &m.CompletionTokens, &m.TotalTokens, &m.Calls, &est, &m.Error, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.Steps = decodeSteps(stepsJSON)
		m.TokensEstimated = est != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanChatSession(row scanner) (model.ChatSession, error) {
	var s model.ChatSession
	var extraJSON, stepsJSON string
	err := row.Scan(
		&s.ID, &s.Title, &s.ProjectID, &s.ProjectName,
		&extraJSON, &s.LLMProfileID, &s.LLMProfileName,
		&s.Status, &s.StatusText, &stepsJSON, &s.LastError,
		&s.MessageCount, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return model.ChatSession{}, err
	}
	s.ExtraProjectIDs = decodeStringSlice(extraJSON)
	s.LiveSteps = decodeSteps(stepsJSON)
	return s, nil
}

func encodeSteps(steps []model.AgentStep) string {
	if steps == nil {
		steps = []model.AgentStep{}
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeSteps(raw string) []model.AgentStep {
	out := []model.AgentStep{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return []model.AgentStep{}
	}
	return out
}
