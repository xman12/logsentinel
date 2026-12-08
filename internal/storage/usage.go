package storage

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"logsentinel/internal/model"
)

func (s *Store) RecordLLMUsage(ctx context.Context, ev model.LLMUsageEvent) (model.LLMUsageEvent, error) {
	if ev.ID == "" {
		ev.ID = uuid.NewString()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	if ev.TotalTokens == 0 {
		ev.TotalTokens = ev.PromptTokens + ev.CompletionTokens
	}
	if ev.Calls <= 0 {
		ev.Calls = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO llm_usage_events (
			id, created_at, project_id, incident_id, llm_profile_id, model, provider_type,
			is_local, purpose, prompt_tokens, completion_tokens, total_tokens, calls, estimated
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.CreatedAt.UTC(), ev.ProjectID, ev.IncidentID, ev.LLMProfileID, ev.Model, ev.ProviderType,
		boolToInt(ev.IsLocal), ev.Purpose, ev.PromptTokens, ev.CompletionTokens, ev.TotalTokens, ev.Calls, boolToInt(ev.Estimated),
	)
	return ev, err
}

func (s *Store) GetLLMUsageStats(ctx context.Context, f model.LLMUsageFilter) (model.LLMUsageStats, error) {
	now := time.Now().UTC()
	from := f.From
	to := f.To
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-30 * 24 * time.Hour)
	}
	if !from.Before(to) {
		from = to.Add(-24 * time.Hour)
	}

	where := []string{"created_at >= ?", "created_at <= ?"}
	args := []any{from.UTC(), to.UTC()}
	if f.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, f.ProjectID)
	}
	whereSQL := strings.Join(where, " AND ")

	stats := model.LLMUsageStats{
		From:      from.UTC(),
		To:        to.UTC(),
		ByDay:     []model.LLMUsageBucket{},
		ByProject: []model.LLMUsageBucket{},
		ByModel:   []model.LLMUsageBucket{},
		ByPurpose: []model.LLMUsageBucket{},
		Recent:    []model.LLMUsageEvent{},
	}

	row := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0),
			COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(calls), 0),
			COUNT(*),
			COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END), 0)
		FROM llm_usage_events WHERE `+whereSQL, args...)
	if err := row.Scan(
		&stats.PromptTokens, &stats.CompletionTokens, &stats.TotalTokens,
		&stats.Calls, &stats.Events, &stats.EstimatedEvents,
	); err != nil {
		return stats, err
	}

	var err error
	stats.ByDay, err = s.queryUsageBuckets(ctx, `
		SELECT strftime('%Y-%m-%d', created_at) AS k, strftime('%Y-%m-%d', created_at) AS label,
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(calls),0), COUNT(*), COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+whereSQL+`
		GROUP BY k ORDER BY k ASC`, args)
	if err != nil {
		return stats, err
	}

	stats.ByProject, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(e.project_id,''),'_none') AS k,
		       COALESCE(NULLIF(p.name,''), CASE WHEN e.project_id='' THEN 'Без проекта' ELSE e.project_id END) AS label,
		       COALESCE(SUM(e.prompt_tokens),0), COALESCE(SUM(e.completion_tokens),0), COALESCE(SUM(e.total_tokens),0),
		       COALESCE(SUM(e.calls),0), COUNT(*), COALESCE(SUM(CASE WHEN e.estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events e
		LEFT JOIN projects p ON p.id = e.project_id
		WHERE `+aliasWhere("e.", where)+`
		GROUP BY k ORDER BY COALESCE(SUM(e.total_tokens),0) DESC`, args)
	if err != nil {
		return stats, err
	}

	stats.ByModel, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(model,''),'(unknown)') AS k, COALESCE(NULLIF(model,''),'(unknown)') AS label,
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(calls),0), COUNT(*), COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+whereSQL+`
		GROUP BY k ORDER BY COALESCE(SUM(total_tokens),0) DESC`, args)
	if err != nil {
		return stats, err
	}

	stats.ByPurpose, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(purpose,''),'(unknown)') AS k, COALESCE(NULLIF(purpose,''),'(unknown)') AS label,
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(calls),0), COUNT(*), COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+whereSQL+`
		GROUP BY k ORDER BY COALESCE(SUM(total_tokens),0) DESC`, args)
	if err != nil {
		return stats, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	recentArgs := append(append([]any{}, args...), limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.created_at, e.project_id, COALESCE(p.name,''), e.incident_id, e.llm_profile_id,
		       COALESCE(lp.name,''), e.model, e.provider_type, e.is_local, e.purpose,
		       e.prompt_tokens, e.completion_tokens, e.total_tokens, e.calls, e.estimated
		FROM llm_usage_events e
		LEFT JOIN projects p ON p.id = e.project_id
		LEFT JOIN llm_profiles lp ON lp.id = e.llm_profile_id
		WHERE `+aliasWhere("e.", where)+`
		ORDER BY e.created_at DESC
		LIMIT ?`, recentArgs...)
	if err != nil {
		return stats, err
	}
	defer rows.Close()

	for rows.Next() {
		var ev model.LLMUsageEvent
		var isLocal, estimated int
		if err := rows.Scan(
			&ev.ID, &ev.CreatedAt, &ev.ProjectID, &ev.ProjectName, &ev.IncidentID, &ev.LLMProfileID,
			&ev.LLMProfileName, &ev.Model, &ev.ProviderType, &isLocal, &ev.Purpose,
			&ev.PromptTokens, &ev.CompletionTokens, &ev.TotalTokens, &ev.Calls, &estimated,
		); err != nil {
			return stats, err
		}
		ev.IsLocal = isLocal != 0
		ev.Estimated = estimated != 0
		stats.Recent = append(stats.Recent, ev)
	}
	return stats, rows.Err()
}

func aliasWhere(prefix string, where []string) string {
	out := make([]string, len(where))
	for i, w := range where {
		out[i] = strings.Replace(w, "created_at", prefix+"created_at", 1)
		out[i] = strings.Replace(out[i], "project_id", prefix+"project_id", 1)
	}
	return strings.Join(out, " AND ")
}

func (s *Store) queryUsageBuckets(ctx context.Context, query string, args []any) ([]model.LLMUsageBucket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.LLMUsageBucket, 0)
	for rows.Next() {
		var b model.LLMUsageBucket
		if err := rows.Scan(
			&b.Key, &b.Label,
			&b.PromptTokens, &b.CompletionTokens, &b.TotalTokens,
			&b.Calls, &b.Events, &b.EstimatedEvents,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
