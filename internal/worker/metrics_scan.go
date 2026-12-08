package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"logsentinel/internal/grafana"
	"logsentinel/internal/llm"
	"logsentinel/internal/metrics"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
)

type MetricCheckResult struct {
	Monitor    model.MetricMonitor `json:"monitor"`
	Evaluation metrics.Evaluation  `json:"evaluation"`
	IncidentID string              `json:"incident_id,omitempty"`
}

func (s *Scheduler) scanProjectMetrics(
	ctx context.Context,
	project model.Project,
	gClient *grafana.Client,
	llmProfile model.LLMProfile,
	ensureRepo func() *repo.Handle,
	ensureProvider func() (llm.Provider, error),
) int {
	monitors, err := s.store.ListMetricMonitors(ctx, project.ID)
	if err != nil {
		s.logger.Warn("list metric monitors failed", "project", project.Name, "err", err)
		return 0
	}

	createdCount := 0
	for _, mon := range monitors {
		if !mon.Enabled {
			continue
		}
		incID, evalErr := s.evaluateAndHandleMonitor(ctx, project, mon, gClient, llmProfile, ensureRepo, ensureProvider)
		if evalErr != nil {
			s.logger.Warn("metric monitor check failed", "monitor", mon.Name, "err", evalErr)
			continue
		}
		if incID != "" {
			createdCount++
		}
	}
	return createdCount
}

// CheckMetricMonitor runs an immediate on-demand check for a single metric monitor.
func (s *Scheduler) CheckMetricMonitor(ctx context.Context, monitorID string, analyzeIfAnomaly bool) (MetricCheckResult, error) {
	mon, err := s.store.GetMetricMonitor(ctx, monitorID)
	if err != nil {
		return MetricCheckResult{}, err
	}
	project, err := s.store.GetProject(ctx, mon.ProjectID, true)
	if err != nil {
		return MetricCheckResult{}, err
	}
	grafConn, err := s.store.GetGrafanaConnection(ctx, project.GrafanaConnectionID, true)
	if err != nil {
		return MetricCheckResult{}, err
	}
	gClient := grafana.NewClientFromConnection(grafConn)

	now := time.Now().UTC()
	start := now.Add(-time.Duration(mon.LookbackMinutes) * time.Minute)
	series, err := gClient.QueryPrometheusRange(ctx, mon.DatasourceUID, mon.PromQLQuery, start, now, mon.StepSec)
	if err != nil {
		_ = s.store.UpdateMetricMonitorState(ctx, mon.ID, "error", nil, err.Error(), now)
		return MetricCheckResult{}, err
	}

	eval := metrics.Evaluate(mon, series)
	status := "ok"
	if eval.Triggered {
		status = "anomaly"
	}
	_ = s.store.UpdateMetricMonitorState(ctx, mon.ID, status, eval.LatestValue, "", now)

	res := MetricCheckResult{
		Monitor:    mon,
		Evaluation: eval,
	}

	if eval.Triggered && analyzeIfAnomaly && eval.Snapshot != nil {
		llmProfile, err := s.store.GetLLMProfile(ctx, project.LLMProfileID, true)
		if err == nil {
			var rh *repo.Handle
			if project.GitLabRepoURL != "" {
				if _, syncErr := s.repos.Sync(ctx, project.ID, project.GitLabRepoURL, project.GitLabToken, project.GitBranch); syncErr == nil {
					rh = s.repos.OpenHandle(project.ID, project.GitLabRepoURL, project.GitBranch)
				}
			}
			if prov, provErr := llm.NewProviderFromProfile(llmProfile); provErr == nil {
				incID := s.recordMetricAnomaly(ctx, project, mon, *eval.Snapshot, gClient, llmProfile, prov, rh)
				res.IncidentID = incID
			}
		}
	}

	if updated, err := s.store.GetMetricMonitor(ctx, mon.ID); err == nil {
		res.Monitor = updated
	}
	return res, nil
}

func (s *Scheduler) evaluateAndHandleMonitor(
	ctx context.Context,
	project model.Project,
	mon model.MetricMonitor,
	gClient *grafana.Client,
	llmProfile model.LLMProfile,
	ensureRepo func() *repo.Handle,
	ensureProvider func() (llm.Provider, error),
) (string, error) {
	now := time.Now().UTC()
	start := now.Add(-time.Duration(mon.LookbackMinutes) * time.Minute)
	series, err := gClient.QueryPrometheusRange(ctx, mon.DatasourceUID, mon.PromQLQuery, start, now, mon.StepSec)
	if err != nil {
		_ = s.store.UpdateMetricMonitorState(ctx, mon.ID, "error", nil, err.Error(), now)
		return "", err
	}

	eval := metrics.Evaluate(mon, series)
	status := "ok"
	if eval.Triggered {
		status = "anomaly"
	}
	_ = s.store.UpdateMetricMonitorState(ctx, mon.ID, status, eval.LatestValue, "", now)

	if !eval.Triggered || eval.Snapshot == nil {
		return "", nil
	}

	prov, err := ensureProvider()
	if err != nil {
		return "", err
	}
	rh := ensureRepo()
	return s.recordMetricAnomaly(ctx, project, mon, *eval.Snapshot, gClient, llmProfile, prov, rh), nil
}

func (s *Scheduler) recordMetricAnomaly(
	ctx context.Context,
	project model.Project,
	mon model.MetricMonitor,
	snap model.MetricSnapshot,
	gClient *grafana.Client,
	llmProfile model.LLMProfile,
	provider llm.Provider,
	repoHandle *repo.Handle,
) string {
	// Deduplicate anomalies per monitor + direction while an incident is still open/ignored.
	// Only create a fresh analysis after the previous incident has been resolved.
	now := time.Now().UTC()
	fpRaw := fmt.Sprintf("metric|%s|%s|%s", project.ID, mon.ID, snap.Direction)
	sum := sha256.Sum256([]byte(fpRaw))
	fp := hex.EncodeToString(sum[:16])

	existing, err := s.store.FindIncidentByFingerprint(ctx, project.ID, fp)
	if err == nil {
		if existing.Status != model.IncidentStatusResolved {
			_ = s.store.IncrementIncidentOccurrence(ctx, existing.ID, 1, now, snap.Reason)
			return ""
		}
		// Previous incident was resolved — reuse slot with a new bucket fingerprint for the regression
		bucket := now.Format("20060102T1504")
		sum2 := sha256.Sum256([]byte(fpRaw + "|" + bucket))
		fp = hex.EncodeToString(sum2[:16])
	} else if !errors.Is(err, storage.ErrNotFound) {
		s.logger.Warn("metric fingerprint lookup failed", "err", err)
		return ""
	}

	// Correlate with Loki error logs around the anomaly peak time
	var ctxLogs []model.LogEntry
	if project.LokiDatasourceUID != "" && project.LogQLQuery != "" {
		winStart := snap.PeakTime.Add(-3 * time.Minute)
		winEnd := snap.PeakTime.Add(2 * time.Minute)
		if logs, err := gClient.QueryRange(ctx, project.LokiDatasourceUID, project.LogQLQuery, winStart, winEnd, 20); err == nil {
			ctxLogs = logs
		}
	}

	inc, err := s.store.CreateIncident(ctx, model.Incident{
		ProjectID:   project.ID,
		SourceType:  model.IncidentSourceMetric,
		Fingerprint: fp,
		Status:      model.IncidentStatusAnalyzing,
		RawLog:      fmt.Sprintf("[%s] %s | PromQL: %s", mon.Name, snap.Reason, mon.PromQLQuery),
		ContextLogs: ctxLogs,
		MetricData:  &snap,
		Labels:      snap.SeriesLabels,
		Occurrences: 1,
		FirstSeenAt: snap.PeakTime,
		LastSeenAt:  now,
	})
	if err != nil {
		s.logger.Error("create metric incident failed", "err", err)
		return ""
	}

	s.runIncidentAnalysis(ctx, project, llmProfile, provider, repoHandle, inc, "metric_analyze")
	return inc.ID
}
