package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"

	"logsentinel/internal/model"
)

// SQLite-friendly UTC timestamp. Avoid driver-specific layouts that break strftime/date().
const usageTimeLayout = "2006-01-02 15:04:05"

func formatUsageTime(t time.Time) string {
	return t.UTC().Format(usageTimeLayout)
}

func (s *Store) RecordLLMUsage(ctx context.Context, ev model.LLMUsageEvent) (model.LLMUsageEvent, error) {
	if ev.ID == "" {
		ev.ID = uuid.NewString()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	} else {
		ev.CreatedAt = ev.CreatedAt.UTC()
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
		ev.ID, formatUsageTime(ev.CreatedAt), ev.ProjectID, ev.IncidentID, ev.LLMProfileID, ev.Model, ev.ProviderType,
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

	// Normalize mixed timestamp formats (space / RFC3339 / driver offsets) for lexicographic range filters.
	createdNorm := func(col string) string {
		return "substr(replace(replace(" + col + ", 'T', ' '), 'Z', ''), 1, 19)"
	}
	dayExprFor := func(col string) string {
		return "COALESCE(NULLIF(date(replace(" + col + ", 'T', ' ')), ''), substr(replace(" + col + ", 'T', ' '), 1, 10), 'unknown')"
	}

	buildWhere := func(createdCol, projectCol string) (string, []any) {
		parts := []string{
			createdNorm(createdCol) + " >= ?",
			createdNorm(createdCol) + " <= ?",
		}
		a := []any{formatUsageTime(from), formatUsageTime(to)}
		if f.ProjectID != "" {
			parts = append(parts, projectCol+" = ?")
			a = append(a, f.ProjectID)
		}
		return strings.Join(parts, " AND "), a
	}

	whereSQL, args := buildWhere("created_at", "project_id")
	whereAliasSQL, argsAlias := buildWhere("e.created_at", "e.project_id")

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

	dayExpr := dayExprFor("created_at")
	var err error
	stats.ByDay, err = s.queryUsageBuckets(ctx, `
		SELECT `+dayExpr+` AS k, `+dayExpr+` AS label,
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(calls),0), COUNT(*), COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+whereSQL+`
		GROUP BY k ORDER BY k ASC`, args)
	if err != nil {
		return stats, err
	}

	stats.ByProject, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(e.project_id, ''), '_none') AS k,
		       COALESCE(NULLIF(p.name, ''), NULLIF(e.project_id, ''), 'Без проекта') AS label,
		       COALESCE(SUM(e.prompt_tokens),0), COALESCE(SUM(e.completion_tokens),0), COALESCE(SUM(e.total_tokens),0),
		       COALESCE(SUM(e.calls),0), COUNT(*), COALESCE(SUM(CASE WHEN e.estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events e
		LEFT JOIN projects p ON p.id = e.project_id
		WHERE `+whereAliasSQL+`
		GROUP BY k ORDER BY COALESCE(SUM(e.total_tokens),0) DESC`, argsAlias)
	if err != nil {
		return stats, err
	}

	stats.ByModel, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(model, ''), '(unknown)') AS k, COALESCE(NULLIF(model, ''), '(unknown)') AS label,
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(calls),0), COUNT(*), COALESCE(SUM(CASE WHEN estimated=1 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+whereSQL+`
		GROUP BY k ORDER BY COALESCE(SUM(total_tokens),0) DESC`, args)
	if err != nil {
		return stats, err
	}

	stats.ByPurpose, err = s.queryUsageBuckets(ctx, `
		SELECT COALESCE(NULLIF(purpose, ''), '(unknown)') AS k, COALESCE(NULLIF(purpose, ''), '(unknown)') AS label,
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
	recentArgs := append(append([]any{}, argsAlias...), limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.created_at, COALESCE(e.project_id,''), COALESCE(p.name,''), COALESCE(e.incident_id,''),
		       COALESCE(e.llm_profile_id,''), COALESCE(lp.name,''), COALESCE(e.model,''), COALESCE(e.provider_type,''),
		       e.is_local, COALESCE(e.purpose,''),
		       e.prompt_tokens, e.completion_tokens, e.total_tokens, e.calls, e.estimated
		FROM llm_usage_events e
		LEFT JOIN projects p ON p.id = e.project_id
		LEFT JOIN llm_profiles lp ON lp.id = e.llm_profile_id
		WHERE `+whereAliasSQL+`
		ORDER BY `+createdNorm("e.created_at")+` DESC
		LIMIT ?`, recentArgs...)
	if err != nil {
		return stats, err
	}
	defer rows.Close()

	for rows.Next() {
		var ev model.LLMUsageEvent
		var isLocal, estimated int
		var createdRaw string
		if err := rows.Scan(
			&ev.ID, &createdRaw, &ev.ProjectID, &ev.ProjectName, &ev.IncidentID,
			&ev.LLMProfileID, &ev.LLMProfileName, &ev.Model, &ev.ProviderType,
			&isLocal, &ev.Purpose,
			&ev.PromptTokens, &ev.CompletionTokens, &ev.TotalTokens, &ev.Calls, &estimated,
		); err != nil {
			return stats, err
		}
		ev.CreatedAt = parseUsageTime(createdRaw)
		ev.IsLocal = isLocal != 0
		ev.Estimated = estimated != 0
		stats.Recent = append(stats.Recent, ev)
	}
	return stats, rows.Err()
}

func parseUsageTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.ParseInLocation(usageTimeLayout, raw, time.UTC); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", raw); err == nil {
		return t.UTC()
	}
	// Last resort: take leading "YYYY-MM-DD HH:MM:SS"
	norm := strings.Replace(raw, "T", " ", 1)
	if len(norm) >= 19 {
		if t, err := time.ParseInLocation(usageTimeLayout, norm[:19], time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (s *Store) queryUsageBuckets(ctx context.Context, query string, args []any) ([]model.LLMUsageBucket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.LLMUsageBucket, 0)
	for rows.Next() {
		var (
			key, label                   sql.NullString
			prompt, completion, total    int64
			calls, events, estimatedEvts int64
		)
		if err := rows.Scan(
			&key, &label,
			&prompt, &completion, &total,
			&calls, &events, &estimatedEvts,
		); err != nil {
			return nil, err
		}
		b := model.LLMUsageBucket{
			Key:              key.String,
			Label:            label.String,
			PromptTokens:     prompt,
			CompletionTokens: completion,
			TotalTokens:      total,
			Calls:            calls,
			Events:           events,
			EstimatedEvents:  estimatedEvts,
		}
		if b.Key == "" {
			b.Key = "unknown"
		}
		if b.Label == "" {
			b.Label = b.Key
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
