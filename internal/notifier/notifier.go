package notifier

import (
	"context"
	"log/slog"

	"logsentinel/internal/model"
)

// Notifier is the extension point for future alerting channels (Telegram, Slack, Webhook, etc.).
type Notifier interface {
	NotifyIncident(ctx context.Context, project model.Project, incident model.Incident) error
}

type NoopNotifier struct {
	logger *slog.Logger
}

func NewNoopNotifier(logger *slog.Logger) *NoopNotifier {
	return &NoopNotifier{logger: logger}
}

func (n *NoopNotifier) NotifyIncident(_ context.Context, project model.Project, incident model.Incident) error {
	if incident.NeedsAction && n.logger != nil {
		n.logger.Info("incident requires attention",
			"project", project.Name,
			"incident_id", incident.ID,
			"severity", incident.Severity,
			"summary", incident.Summary,
		)
	}
	return nil
}
