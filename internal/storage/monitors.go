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

func applyMonitorDefaults(m *model.MetricMonitor) {
	if m.DetectorType == "" {
		m.DetectorType = model.DetectorSpike
	}
	if m.Sensitivity <= 0 {
		m.Sensitivity = 3.0
	}
	if m.Direction == "" {
		m.Direction = "both"
	}
	if m.LookbackMinutes <= 0 {
		m.LookbackMinutes = 60
	}
	if m.StepSec <= 0 {
		m.StepSec = 60
	}
	m.Name = strings.TrimSpace(m.Name)
	m.PromQLQuery = strings.TrimSpace(m.PromQLQuery)
}

func (s *Store) CreateMetricMonitor(ctx context.Context, m model.MetricMonitor) (model.MetricMonitor, error) {
	now := time.Now().UTC()
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	applyMonitorDefaults(&m)
	m.CreatedAt = now
	m.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO metric_monitors (
			id, project_id, name, dashboard_uid, dashboard_title, panel_id,
			datasource_uid, promql_query, detector_type, threshold_min, threshold_max,
			sensitivity, direction, lookback_minutes, step_sec, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ProjectID, m.Name, m.DashboardUID, m.DashboardTitle, m.PanelID,
		m.DatasourceUID, m.PromQLQuery, string(m.DetectorType), m.ThresholdMin, m.ThresholdMax,
		m.Sensitivity, m.Direction, m.LookbackMinutes, m.StepSec, boolToInt(m.Enabled), m.CreatedAt, m.UpdatedAt,
	)
	return m, err
}

func (s *Store) UpdateMetricMonitor(ctx context.Context, m model.MetricMonitor) (model.MetricMonitor, error) {
	existing, err := s.GetMetricMonitor(ctx, m.ID)
	if err != nil {
		return model.MetricMonitor{}, err
	}
	applyMonitorDefaults(&m)
	m.ProjectID = existing.ProjectID
	m.CreatedAt = existing.CreatedAt
	m.UpdatedAt = time.Now().UTC()

	_, err = s.db.ExecContext(ctx, `
		UPDATE metric_monitors SET
			name=?, dashboard_uid=?, dashboard_title=?, panel_id=?, datasource_uid=?,
			promql_query=?, detector_type=?, threshold_min=?, threshold_max=?,
			sensitivity=?, direction=?, lookback_minutes=?, step_sec=?, enabled=?, updated_at=?
		WHERE id=?`,
		m.Name, m.DashboardUID, m.DashboardTitle, m.PanelID, m.DatasourceUID,
		m.PromQLQuery, string(m.DetectorType), m.ThresholdMin, m.ThresholdMax,
		m.Sensitivity, m.Direction, m.LookbackMinutes, m.StepSec, boolToInt(m.Enabled), m.UpdatedAt, m.ID,
	)
	return m, err
}

func (s *Store) UpdateMetricMonitorState(ctx context.Context, id, status string, lastVal *float64, errMsg string, checkedAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE metric_monitors SET last_check_at=?, last_status=?, last_value=?, last_error=?, updated_at=? WHERE id=?`,
		checkedAt.UTC(), status, lastVal, errMsg, time.Now().UTC(), id,
	)
	return err
}

func (s *Store) DeleteMetricMonitor(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM metric_monitors WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const monitorSelectCols = `
		SELECT m.id, m.project_id, COALESCE(p.name, ''), m.name, m.dashboard_uid, m.dashboard_title,
		       m.panel_id, m.datasource_uid, m.promql_query, m.detector_type, m.threshold_min, m.threshold_max,
		       m.sensitivity, m.direction, m.lookback_minutes, m.step_sec, m.enabled,
		       m.last_check_at, m.last_status, m.last_value, m.last_error, m.created_at, m.updated_at
		FROM metric_monitors m
		LEFT JOIN projects p ON p.id = m.project_id`

func (s *Store) GetMetricMonitor(ctx context.Context, id string) (model.MetricMonitor, error) {
	row := s.db.QueryRowContext(ctx, monitorSelectCols+` WHERE m.id=?`, id)
	m, err := scanMetricMonitor(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MetricMonitor{}, ErrNotFound
	}
	return m, err
}

func (s *Store) ListMetricMonitors(ctx context.Context, projectID string) ([]model.MetricMonitor, error) {
	query := monitorSelectCols
	var args []any
	if projectID != "" {
		query += " WHERE m.project_id = ?"
		args = append(args, projectID)
	}
	query += " ORDER BY m.created_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.MetricMonitor, 0)
	for rows.Next() {
		m, err := scanMetricMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanMetricMonitor(row scanner) (model.MetricMonitor, error) {
	var m model.MetricMonitor
	var detType string
	var enabled int
	var thMin, thMax, lastVal sql.NullFloat64
	var lastCheck sql.NullTime

	err := row.Scan(
		&m.ID, &m.ProjectID, &m.ProjectName, &m.Name, &m.DashboardUID, &m.DashboardTitle,
		&m.PanelID, &m.DatasourceUID, &m.PromQLQuery, &detType, &thMin, &thMax,
		&m.Sensitivity, &m.Direction, &m.LookbackMinutes, &m.StepSec, &enabled,
		&lastCheck, &m.LastStatus, &lastVal, &m.LastError, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return model.MetricMonitor{}, err
	}
	m.DetectorType = model.MetricDetectorType(detType)
	m.Enabled = enabled != 0
	if thMin.Valid {
		v := thMin.Float64
		m.ThresholdMin = &v
	}
	if thMax.Valid {
		v := thMax.Float64
		m.ThresholdMax = &v
	}
	if lastCheck.Valid {
		t := lastCheck.Time
		m.LastCheckAt = &t
	}
	if lastVal.Valid {
		v := lastVal.Float64
		m.LastValue = &v
	}
	return m, nil
}
