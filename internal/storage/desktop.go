package storage

import "context"

type DesktopIncident struct{ ID, Project, Severity string }
type DesktopState struct {
	Active, Failed, Actions, Critical, High int
	Recent                                  []DesktopIncident
}

// Keep raw logs, credentials and model output out of the system menu.
func (s *Store) DesktopStatus(ctx context.Context) (DesktopState, error) {
	var d DesktopState
	d.Recent = []DesktopIncident{}
	err := s.db.QueryRowContext(ctx, `SELECT count(*),count(CASE WHEN last_scan_status='error' THEN 1 END) FROM projects WHERE enabled=1`).Scan(&d.Active, &d.Failed)
	if err != nil {
		return d, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.id,p.name,i.severity FROM incidents i JOIN projects p ON p.id=i.project_id WHERE i.status='open' AND i.needs_action=1 ORDER BY i.last_seen_at DESC`)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var item DesktopIncident
		if err := rows.Scan(&item.ID, &item.Project, &item.Severity); err != nil {
			return d, err
		}
		d.Actions++
		switch item.Severity {
		case "critical":
			d.Critical++
		case "high":
			d.High++
		}
		if len(d.Recent) < 5 {
			d.Recent = append(d.Recent, item)
		}
	}
	return d, rows.Err()
}
