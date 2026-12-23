package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"logsentinel/internal/analyzer"
	"logsentinel/internal/fingerprint"
	"logsentinel/internal/grafana"
	"logsentinel/internal/llm"
	"logsentinel/internal/model"
	"logsentinel/internal/notifier"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
)

type Scheduler struct {
	store    *storage.Store
	repos    *repo.Manager
	notifier notifier.Notifier
	logger   *slog.Logger

	mu       sync.Mutex
	running  map[string]bool
	commands chan string
}

func NewScheduler(store *storage.Store, repos *repo.Manager, n notifier.Notifier, logger *slog.Logger) *Scheduler {
	return &Scheduler{
		store:    store,
		repos:    repos,
		notifier: n,
		logger:   logger,
		commands: make(chan string, 16),
		running:  make(map[string]bool),
	}
}

// Command schedules desktop controls on the same loop that owns the timer.
func (s *Scheduler) Command(ctx context.Context, command string) {
	select {
	case s.commands <- command:
	case <-ctx.Done():
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	var jobs sync.WaitGroup
	defer jobs.Wait()
	paused := false
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	s.logger.Info("background log scanner started")
	for {
		select {
		case <-ctx.Done():
			s.logger.Info("background log scanner stopped")
			return
		case cmd := <-s.commands:
			switch cmd {
			case "pause":
				paused = true
			case "resume":
				paused = false
			case "scan", "wake":
				if !paused {
					s.tick(ctx, cmd == "scan", &jobs)
				}
			}
		case <-ticker.C:
			if !paused {
				s.tick(ctx, false, &jobs)
			}
		}
	}
}

func (s *Scheduler) tick(ctx context.Context, force bool, jobs *sync.WaitGroup) {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		s.logger.Error("list projects failed", "err", err)
		return
	}
	now := time.Now().UTC()
	for _, p := range projects {
		if !p.Enabled {
			continue
		}
		due := p.LastScanAt == nil || now.Sub(*p.LastScanAt) >= time.Duration(p.PollIntervalSec)*time.Second
		if !force && !due {
			continue
		}
		if !s.tryAcquire(p.ID) {
			continue
		}
		jobs.Add(1)
		go func(projectID string) {
			defer jobs.Done()
			defer s.release(projectID)
			if _, err := s.scanProjectLocked(ctx, projectID); err != nil {
				s.logger.Error("scheduled project scan failed", "project_id", projectID, "err", err)
			}
		}(p.ID)
	}
}

func (s *Scheduler) tryAcquire(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[projectID] {
		return false
	}
	s.running[projectID] = true
	return true
}

func (s *Scheduler) release(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, projectID)
}

func (s *Scheduler) IsScanning(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[projectID]
}

// ScanProject runs an on-demand scan for a single project.
func (s *Scheduler) ScanProject(ctx context.Context, projectID string) (model.ScanRun, error) {
	if !s.tryAcquire(projectID) {
		return model.ScanRun{}, errors.New("scan already in progress for this project")
	}
	defer s.release(projectID)
	return s.scanProjectLocked(ctx, projectID)
}

type groupedError struct {
	fingerprint string
	sample      model.LogEntry
	count       int
	firstSeen   time.Time
	lastSeen    time.Time
}

func (s *Scheduler) scanProjectLocked(ctx context.Context, projectID string) (model.ScanRun, error) {
	run, err := s.store.CreateScanRun(ctx, model.ScanRun{
		ProjectID: projectID,
		StartedAt: time.Now().UTC(),
		Status:    "running",
	})
	if err != nil {
		return model.ScanRun{}, err
	}

	finishErr := func(err error) (model.ScanRun, error) {
		run.Status = "error"
		run.ErrorMessage = err.Error()
		_ = s.store.FinishScanRun(ctx, run)
		_ = s.store.UpdateProjectScanState(ctx, projectID, "error", err.Error(), time.Now().UTC())
		return run, err
	}

	project, err := s.store.GetProject(ctx, projectID, true)
	if err != nil {
		return finishErr(fmt.Errorf("load project: %w", err))
	}
	grafConn, err := s.store.GetGrafanaConnection(ctx, project.GrafanaConnectionID, true)
	if err != nil {
		return finishErr(fmt.Errorf("load grafana connection: %w", err))
	}
	llmProfile, err := s.store.GetLLMProfile(ctx, project.LLMProfileID, true)
	if err != nil {
		return finishErr(fmt.Errorf("load llm profile: %w", err))
	}

	gClient := grafana.NewClientFromConnection(grafConn)
	end := time.Now().UTC()
	maxLookbackStart := end.Add(-time.Duration(project.LookbackMinutes) * time.Minute)
	start := maxLookbackStart
	// Advance cursor from the previous successful scan (with 30s overlap for Loki ingestion lag)
	// so we do not re-fetch and re-queue the exact same 15-minute window on every poll tick.
	if project.LastScanAt != nil && project.LastScanStatus == "success" {
		cursorStart := project.LastScanAt.UTC().Add(-30 * time.Second)
		if cursorStart.After(maxLookbackStart) && cursorStart.Before(end) {
			start = cursorStart
		}
	}

	entries, err := gClient.QueryRange(ctx, project.LokiDatasourceUID, project.LogQLQuery, start, end, 300)
	if err != nil {
		return finishErr(fmt.Errorf("query loki: %w", err))
	}
	run.LogsFetched = len(entries)

	// Compile exclude regex patterns
	excludeRegexes := make([]*regexp.Regexp, 0, len(project.ExcludePatterns))
	for _, pat := range project.ExcludePatterns {
		if pat == "" {
			continue
		}
		if re, err := regexp.Compile(pat); err == nil {
			excludeRegexes = append(excludeRegexes, re)
		}
	}

	// Group & deduplicate within the current batch
	groups := make(map[string]*groupedError)
	order := make([]string, 0)
	for _, e := range entries {
		if matchesAny(excludeRegexes, e.Line) {
			continue
		}
		fp := fingerprint.Compute(project.ID, e.Line)
		g, ok := groups[fp]
		if !ok {
			groups[fp] = &groupedError{
				fingerprint: fp,
				sample:      e,
				count:       1,
				firstSeen:   e.Timestamp,
				lastSeen:    e.Timestamp,
			}
			order = append(order, fp)
		} else {
			g.count++
			if e.Timestamp.Before(g.firstSeen) {
				g.firstSeen = e.Timestamp
			}
			if e.Timestamp.After(g.lastSeen) {
				g.lastSeen = e.Timestamp
				g.sample = e
			}
		}
	}
	run.UniqueErrors = len(order)

	// Find which fingerprints are genuinely new before syncing GitLab or calling LLM
	newGroups := make([]*groupedError, 0)
	for _, fp := range order {
		g := groups[fp]
		existing, err := s.store.FindIncidentByFingerprint(ctx, project.ID, fp)
		if err == nil {
			_ = s.store.IncrementIncidentOccurrence(ctx, existing.ID, g.count, g.lastSeen, g.sample.Line)
			continue
		}
		if !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("fingerprint lookup error", "err", err)
			continue
		}
		newGroups = append(newGroups, g)
	}

	var repoHandle *repo.Handle
	ensureRepo := func() *repo.Handle {
		if repoHandle != nil || project.GitLabRepoURL == "" {
			return repoHandle
		}
		if _, err := s.repos.Sync(ctx, project.ID, project.GitLabRepoURL, project.GitLabToken, project.GitBranch); err != nil {
			s.logger.Warn("gitlab repo sync failed; continuing analysis without repo", "project", project.Name, "err", err)
			return nil
		}
		repoHandle = s.repos.OpenHandle(project.ID, project.GitLabRepoURL, project.GitBranch)
		return repoHandle
	}

	var provider llm.Provider
	ensureProvider := func() (llm.Provider, error) {
		if provider != nil {
			return provider, nil
		}
		var err error
		provider, err = llm.NewProviderFromProfile(llmProfile)
		return provider, err
	}

	if len(newGroups) > 0 {
		rh := ensureRepo()
		prov, err := ensureProvider()
		if err != nil {
			return finishErr(fmt.Errorf("init llm provider: %w", err))
		}

		// Cap new analyses per scan run so a sudden flood of unique errors doesn't spike LLM costs
		const maxNewPerScan = 3
		if len(newGroups) > maxNewPerScan {
			s.logger.Warn("capping new incident analyses for scan run",
				"project", project.Name,
				"total_new", len(newGroups),
				"cap", maxNewPerScan,
			)
			newGroups = newGroups[:maxNewPerScan]
		}

		for _, g := range newGroups {
			s.logger.Info("analyzing new unique error via LLM",
				"project", project.Name,
				"fingerprint", g.fingerprint,
				"occurrences", g.count,
				"normalized", fingerprint.Normalize(g.sample.Line),
			)
			ctxLogs, _ := gClient.FetchContextLogs(ctx, project.LokiDatasourceUID, g.sample, project.ContextWindowSec, project.ContextLines)

			inc, err := s.store.CreateIncident(ctx, model.Incident{
				ProjectID:   project.ID,
				SourceType:  model.IncidentSourceLog,
				Fingerprint: g.fingerprint,
				Status:      model.IncidentStatusAnalyzing,
				RawLog:      g.sample.Line,
				ContextLogs: ctxLogs,
				Labels:      g.sample.Labels,
				Occurrences: g.count,
				FirstSeenAt: g.firstSeen,
				LastSeenAt:  g.lastSeen,
			})
			if err != nil {
				s.logger.Error("create incident failed", "err", err)
				continue
			}
			run.NewIncidents++

			s.runIncidentAnalysis(ctx, project, llmProfile, prov, rh, inc, "analyze")
		}
	}

	// Also evaluate Prometheus metric monitors attached to this project
	newMetricIncidents := s.scanProjectMetrics(ctx, project, gClient, llmProfile, ensureRepo, ensureProvider)
	run.NewIncidents += newMetricIncidents

	run.Status = "success"
	_ = s.store.FinishScanRun(ctx, run)
	_ = s.store.UpdateProjectScanState(ctx, projectID, "success", "", time.Now().UTC())
	return run, nil
}

func (s *Scheduler) ReanalyzeIncident(ctx context.Context, incidentID string) (model.Incident, error) {
	inc, err := s.store.GetIncident(ctx, incidentID)
	if err != nil {
		return model.Incident{}, err
	}
	project, err := s.store.GetProject(ctx, inc.ProjectID, true)
	if err != nil {
		return model.Incident{}, err
	}
	llmProfile, err := s.store.GetLLMProfile(ctx, project.LLMProfileID, true)
	if err != nil {
		return model.Incident{}, err
	}
	provider, err := llm.NewProviderFromProfile(llmProfile)
	if err != nil {
		return model.Incident{}, err
	}

	var repoHandle *repo.Handle
	if project.GitLabRepoURL != "" {
		if _, err := s.repos.Sync(ctx, project.ID, project.GitLabRepoURL, project.GitLabToken, project.GitBranch); err != nil {
			s.logger.Warn("gitlab repo sync failed during reanalyze", "err", err)
		} else {
			repoHandle = s.repos.OpenHandle(project.ID, project.GitLabRepoURL, project.GitBranch)
		}
	}

	_ = s.store.UpdateIncidentStatus(ctx, inc.ID, model.IncidentStatusAnalyzing)
	s.runIncidentAnalysis(ctx, project, llmProfile, provider, repoHandle, inc, "reanalyze")
	return s.store.GetIncident(ctx, inc.ID)
}

// AnalyzeManualLog lets the user paste any raw log line and run the full GitLab+LLM analysis immediately.
func (s *Scheduler) AnalyzeManualLog(ctx context.Context, projectID, rawLog string, labels map[string]string, saveIncident bool) (model.Incident, error) {
	project, err := s.store.GetProject(ctx, projectID, true)
	if err != nil {
		return model.Incident{}, err
	}
	llmProfile, err := s.store.GetLLMProfile(ctx, project.LLMProfileID, true)
	if err != nil {
		return model.Incident{}, err
	}
	provider, err := llm.NewProviderFromProfile(llmProfile)
	if err != nil {
		return model.Incident{}, err
	}
	tracker := llm.Track(provider)

	var repoHandle *repo.Handle
	if project.GitLabRepoURL != "" {
		if _, err := s.repos.Sync(ctx, project.ID, project.GitLabRepoURL, project.GitLabToken, project.GitBranch); err != nil {
			s.logger.Warn("gitlab repo sync failed during manual analysis", "err", err)
		} else {
			repoHandle = s.repos.OpenHandle(project.ID, project.GitLabRepoURL, project.GitBranch)
		}
	}

	verdict, err := analyzer.Analyze(ctx, tracker, analyzer.Input{
		Project:    project,
		Profile:    llmProfile,
		RawLog:     rawLog,
		Labels:     labels,
		RepoHandle: repoHandle,
	})
	usage, calls := tracker.Snapshot()
	if err != nil {
		s.recordLLMUsage(ctx, project, llmProfile, "", "manual", usage, calls)
		return model.Incident{}, err
	}

	now := time.Now().UTC()
	inc := model.Incident{
		ProjectID:           project.ID,
		ProjectName:         project.Name,
		Fingerprint:         fingerprint.Compute(project.ID, rawLog),
		Status:              model.IncidentStatusOpen,
		NeedsAction:         verdict.NeedsAction,
		Severity:            verdict.Severity,
		Category:            verdict.Category,
		Summary:             verdict.Summary,
		RootCause:           verdict.RootCause,
		RecommendedActions:  verdict.RecommendedActions,
		Evidence:            verdict.Evidence,
		AgentSteps:          verdict.AgentSteps,
		Confidence:          verdict.Confidence,
		RawLog:              rawLog,
		Labels:              labels,
		Occurrences:         1,
		FirstSeenAt:         now,
		LastSeenAt:          now,
		AnalyzedAt:          &now,
		LLMModelUsed:        verdict.ModelUsed,
		LLMPromptTokens:     usage.PromptTokens,
		LLMCompletionTokens: usage.CompletionTokens,
		LLMTotalTokens:      usage.TotalTokens,
		LLMCalls:            calls,
		LLMTokensEstimated:  usage.Estimated,
	}
	if !verdict.NeedsAction && verdict.Severity == model.SeverityIgnore {
		inc.Status = model.IncidentStatusIgnored
	}

	if saveIncident {
		existing, findErr := s.store.FindIncidentByFingerprint(ctx, project.ID, inc.Fingerprint)
		if findErr == nil {
			inc.ID = existing.ID
			_ = s.store.UpdateIncidentAnalysis(ctx, inc)
			s.recordLLMUsage(ctx, project, llmProfile, inc.ID, "manual", usage, calls)
			return s.store.GetIncident(ctx, existing.ID)
		}
		created, createErr := s.store.CreateIncident(ctx, inc)
		if createErr == nil {
			s.recordLLMUsage(ctx, project, llmProfile, created.ID, "manual", usage, calls)
		} else {
			s.recordLLMUsage(ctx, project, llmProfile, "", "manual", usage, calls)
		}
		return created, createErr
	}
	s.recordLLMUsage(ctx, project, llmProfile, "", "manual", usage, calls)
	return inc, nil
}

func (s *Scheduler) runIncidentAnalysis(
	ctx context.Context,
	project model.Project,
	profile model.LLMProfile,
	provider llm.Provider,
	repoHandle *repo.Handle,
	inc model.Incident,
	purpose string,
) {
	if purpose == "" {
		purpose = "analyze"
	}
	tracker := llm.Track(provider)
	verdict, err := analyzer.Analyze(ctx, tracker, analyzer.Input{
		Project:        project,
		Profile:        profile,
		RawLog:         inc.RawLog,
		ContextLogs:    inc.ContextLogs,
		Labels:         inc.Labels,
		MetricSnapshot: inc.MetricData,
		RepoHandle:     repoHandle,
	})
	usage, calls := tracker.Snapshot()
	now := time.Now().UTC()
	if err != nil {
		inc.Status = model.IncidentStatusError
		inc.AnalysisError = err.Error()
		inc.AnalyzedAt = &now
		inc.LLMPromptTokens = usage.PromptTokens
		inc.LLMCompletionTokens = usage.CompletionTokens
		inc.LLMTotalTokens = usage.TotalTokens
		inc.LLMCalls = calls
		inc.LLMTokensEstimated = usage.Estimated
		_ = s.store.UpdateIncidentAnalysis(ctx, inc)
		s.recordLLMUsage(ctx, project, profile, inc.ID, purpose, usage, calls)
		s.logger.Error("incident analysis failed", "incident_id", inc.ID, "err", err)
		return
	}

	inc.Status = model.IncidentStatusOpen
	if !verdict.NeedsAction && verdict.Severity == model.SeverityIgnore {
		inc.Status = model.IncidentStatusIgnored
	}
	inc.NeedsAction = verdict.NeedsAction
	inc.Severity = verdict.Severity
	inc.Category = verdict.Category
	inc.Summary = verdict.Summary
	inc.RootCause = verdict.RootCause
	inc.RecommendedActions = verdict.RecommendedActions
	inc.Evidence = verdict.Evidence
	inc.AgentSteps = verdict.AgentSteps
	inc.Confidence = verdict.Confidence
	inc.AnalyzedAt = &now
	inc.AnalysisError = ""
	inc.LLMModelUsed = verdict.ModelUsed
	inc.LLMPromptTokens = usage.PromptTokens
	inc.LLMCompletionTokens = usage.CompletionTokens
	inc.LLMTotalTokens = usage.TotalTokens
	inc.LLMCalls = calls
	inc.LLMTokensEstimated = usage.Estimated

	if err := s.store.UpdateIncidentAnalysis(ctx, inc); err != nil {
		s.logger.Error("save incident verdict failed", "incident_id", inc.ID, "err", err)
		s.recordLLMUsage(ctx, project, profile, inc.ID, purpose, usage, calls)
		return
	}
	s.recordLLMUsage(ctx, project, profile, inc.ID, purpose, usage, calls)
	if s.notifier != nil {
		_ = s.notifier.NotifyIncident(ctx, project, inc)
	}
}

func (s *Scheduler) recordLLMUsage(
	ctx context.Context,
	project model.Project,
	profile model.LLMProfile,
	incidentID, purpose string,
	usage llm.Usage,
	calls int,
) {
	if calls <= 0 && usage.TotalTokens == 0 && usage.PromptTokens == 0 && usage.CompletionTokens == 0 {
		return
	}
	modelName := profile.Model
	if modelName == "" {
		modelName = "unknown"
	}
	_, err := s.store.RecordLLMUsage(ctx, model.LLMUsageEvent{
		ProjectID:        project.ID,
		IncidentID:       incidentID,
		LLMProfileID:     profile.ID,
		Model:            modelName,
		ProviderType:     string(profile.ProviderType),
		IsLocal:          profile.IsLocal,
		Purpose:          purpose,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		TotalTokens:      usage.TotalTokens,
		Calls:            calls,
		Estimated:        usage.Estimated,
	})
	if err != nil {
		s.logger.Warn("record llm usage failed", "err", err, "project_id", project.ID, "purpose", purpose)
	} else {
		s.logger.Info("llm usage recorded",
			"project_id", project.ID,
			"incident_id", incidentID,
			"purpose", purpose,
			"model", modelName,
			"calls", calls,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"total_tokens", usage.TotalTokens,
			"estimated", usage.Estimated,
		)
	}
}

func matchesAny(res []*regexp.Regexp, line string) bool {
	for _, re := range res {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}
