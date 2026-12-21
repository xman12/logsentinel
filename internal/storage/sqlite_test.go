package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"logsentinel/internal/crypto"
	"logsentinel/internal/model"
)

func TestStoreCRUDAndEncryption(t *testing.T) {
	tmp := t.TempDir()
	box, err := crypto.NewBox("unit-test-secret", tmp)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(tmp, "test.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()

	gc, err := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{
		Name:     "Prod",
		BaseURL:  "https://grafana.local/",
		APIToken: "glsa_secret_token",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotGC, err := store.GetGrafanaConnection(ctx, gc.ID, true)
	if err != nil || gotGC.APIToken != "glsa_secret_token" || gotGC.BaseURL != "https://grafana.local" {
		t.Fatalf("unexpected grafana conn: %+v err=%v", gotGC, err)
	}

	gcBasic, err := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{
		Name:     "Viewer Login",
		BaseURL:  "https://grafana-viewer.local",
		AuthType: model.GrafanaAuthBasic,
		Username: "alice",
		Password: "alice-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotBasic, err := store.GetGrafanaConnection(ctx, gcBasic.ID, true)
	if err != nil || gotBasic.AuthType != model.GrafanaAuthBasic || gotBasic.Username != "alice" || gotBasic.Password != "alice-password" {
		t.Fatalf("unexpected basic grafana conn: %+v err=%v", gotBasic, err)
	}

	prof, err := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name:         "Ollama",
		ProviderType: model.LLMProviderOpenAICompat,
		IsLocal:      true,
		BaseURL:      "http://localhost:11434/v1",
		Model:        "qwen2.5-coder:14b",
		UseTools:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	proj, err := store.CreateProject(ctx, model.Project{
		Name:                "Orders",
		GrafanaConnectionID: gc.ID,
		LokiDatasourceUID:   "loki-1",
		LogQLQuery:          `{app="orders"} |= "error"`,
		GitLabRepoURL:       "https://gitlab.com/acme/orders.git",
		GitLabToken:         "glpat-12345",
		LLMProfileID:        prof.ID,
		Enabled:             true,
	})
	if err != nil {
		t.Fatal(err)
	}

	smart, err := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name: "smart", ProviderType: model.LLMProviderOpenAICompat, BaseURL: "http://llm", Model: "gpt-5",
	})
	if err != nil {
		t.Fatal(err)
	}
	proj.FixLLMProfileID = smart.ID
	if _, err := store.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	gotProj, err := store.GetProject(ctx, proj.ID, false)
	if err != nil || gotProj.FixLLMProfileID != smart.ID || gotProj.LLMProfileID != prof.ID {
		t.Fatalf("fix llm profile: %+v err=%v", gotProj, err)
	}

	other, err := store.CreateProject(ctx, model.Project{
		Name: "payments", GrafanaConnectionID: gc.ID, LokiDatasourceUID: "loki-1",
		LogQLQuery: `{app="payments"}`, GitLabRepoURL: "https://gitlab.com/acme/payments.git", LLMProfileID: prof.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotProj.RelatedProjectIDs = []string{other.ID, gotProj.ID, other.ID}
	if _, err := store.UpdateProject(ctx, gotProj); err != nil {
		t.Fatal(err)
	}
	gotProj, err = store.GetProject(ctx, proj.ID, false)
	if err != nil || len(gotProj.RelatedProjectIDs) != 1 || gotProj.RelatedProjectIDs[0] != other.ID {
		t.Fatalf("related projects: %+v err=%v", gotProj.RelatedProjectIDs, err)
	}

	inc, err := store.CreateIncident(ctx, model.Incident{
		ProjectID:   proj.ID,
		Fingerprint: "fp-abc",
		Status:      model.IncidentStatusOpen,
		NeedsAction: true,
		Severity:    model.SeverityHigh,
		Summary:     "DB timeout",
		RawLog:      "ERROR db timeout",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.IncrementIncidentOccurrence(ctx, inc.ID, 4, time.Now().UTC(), "ERROR db timeout again"); err != nil {
		t.Fatal(err)
	}

	found, err := store.FindIncidentByFingerprint(ctx, proj.ID, "fp-abc")
	if err != nil {
		t.Fatal(err)
	}
	if found.Occurrences != 5 {
		t.Fatalf("expected 5 occurrences, got %d", found.Occurrences)
	}

	stats, err := store.GetIncidentStats(ctx, proj.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.NeedsAction != 1 || stats.High != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	conn, err := store.CreateTrackerConnection(ctx, model.TrackerConnection{
		Name:       "Яндекс",
		OAuthToken: "y0_secret",
		OrgID:      "org-1",
		OrgKind:    model.TrackerOrgCloud,
		Queue:      "trek",
		IssueType:  "bug",
	})
	if err != nil {
		t.Fatal(err)
	}
	if conn.OAuthToken != "" || !conn.HasToken || conn.Queue != "TREK" {
		t.Fatalf("create tracker leaked token or skipped normalize: %+v", conn)
	}
	got, err := store.GetTrackerConnection(ctx, conn.ID, true)
	if err != nil || got.OAuthToken != "y0_secret" || got.OrgKind != model.TrackerOrgCloud {
		t.Fatalf("get tracker: %+v err=%v", got, err)
	}
	listed, err := store.ListTrackerConnections(ctx)
	if err != nil || len(listed) != 1 || listed[0].OAuthToken != "" || !listed[0].HasToken {
		t.Fatalf("list tracker: %+v err=%v", listed, err)
	}
	updated, err := store.UpdateTrackerConnection(ctx, model.TrackerConnection{
		ID: conn.ID, Name: "Яндекс", OrgID: "org-1", Queue: "TREK", IssueType: "task",
	})
	if err != nil || !updated.HasToken {
		t.Fatalf("update tracker: %+v err=%v", updated, err)
	}
	got, err = store.GetTrackerConnection(ctx, conn.ID, true)
	if err != nil || got.OAuthToken != "y0_secret" || got.IssueType != "task" {
		t.Fatalf("token was not kept: %+v err=%v", got, err)
	}
	linked, err := store.SetIncidentTrackerLink(ctx, inc.ID, "TREK-1", "https://tracker.yandex.ru/TREK-1")
	if err != nil || linked.TrackerIssueKey != "TREK-1" || linked.TrackerIssueURL != "https://tracker.yandex.ru/TREK-1" {
		t.Fatalf("link: %+v err=%v", linked, err)
	}
}

func TestDeleteAndClearIncidents(t *testing.T) {
	dir := t.TempDir()
	box, err := crypto.NewBox("unit-test-secret", dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	gc, err := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{
		Name: "g", BaseURL: "http://g", APIToken: "t",
	})
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name: "l", ProviderType: model.LLMProviderOpenAICompat, BaseURL: "http://l", Model: "m",
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, model.Project{
		Name: "p", GrafanaConnectionID: gc.ID, LokiDatasourceUID: "loki",
		LogQLQuery: `{a="b"}`, GitLabRepoURL: "https://gitlab.com/a/b.git", LLMProfileID: prof.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	mk := func(fp string, status model.IncidentStatus) model.Incident {
		inc, err := store.CreateIncident(ctx, model.Incident{
			ProjectID: proj.ID, Fingerprint: fp, Status: status, Severity: model.SeverityLow, RawLog: fp,
		})
		if err != nil {
			t.Fatal(err)
		}
		return inc
	}
	a := mk("a", model.IncidentStatusOpen)
	b := mk("b", model.IncidentStatusResolved)
	c := mk("c", model.IncidentStatusIgnored)
	_ = mk("d", model.IncidentStatusOpen)

	n, err := store.DeleteIncidentsByIDs(ctx, []string{a.ID, "missing"})
	if err != nil || n != 1 {
		t.Fatalf("DeleteIncidentsByIDs: n=%d err=%v", n, err)
	}

	n, err = store.DeleteIncidents(ctx, model.IncidentFilter{
		ProjectID: proj.ID,
		Statuses:  []string{string(model.IncidentStatusResolved), string(model.IncidentStatusIgnored)},
	})
	if err != nil || n != 2 {
		t.Fatalf("DeleteIncidents statuses: n=%d err=%v (want 2, ids %s/%s)", n, err, b.ID, c.ID)
	}

	if _, err := store.DeleteIncidents(ctx, model.IncidentFilter{}); err == nil {
		t.Fatal("expected refuse empty filter")
	}

	n, err = store.DeleteAllIncidents(ctx)
	if err != nil || n != 1 {
		t.Fatalf("DeleteAllIncidents: n=%d err=%v", n, err)
	}
}

func TestListIncidentsFiltersCharts(t *testing.T) {
	dir := t.TempDir()
	box, err := crypto.NewBox("unit-test-secret", dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	gc, err := store.CreateGrafanaConnection(ctx, model.GrafanaConnection{
		Name: "g", BaseURL: "http://g", APIToken: "t",
	})
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name: "l", ProviderType: model.LLMProviderOpenAICompat, BaseURL: "http://l", Model: "m",
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, model.Project{
		Name: "p", GrafanaConnectionID: gc.ID, LokiDatasourceUID: "loki",
		LogQLQuery: `{a="b"}`, GitLabRepoURL: "https://gitlab.com/a/b.git", LLMProfileID: prof.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateIncident(ctx, model.Incident{
		ProjectID: proj.ID, Fingerprint: "log", Status: model.IncidentStatusOpen,
		Severity: model.SeverityLow, Summary: "log error", RawLog: "ERROR log",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateIncident(ctx, model.Incident{
		ProjectID: proj.ID, Fingerprint: "chart", Status: model.IncidentStatusOpen,
		SourceType: model.IncidentSourceMetric, Severity: model.SeverityHigh,
		Summary: "latency chart", RawLog: "metric",
	}); err != nil {
		t.Fatal(err)
	}

	logs, err := store.ListIncidents(ctx, model.IncidentFilter{SourceType: "log", Limit: 20})
	if err != nil || len(logs) != 1 || logs[0].Summary != "log error" {
		t.Fatalf("logs: %+v err=%v", logs, err)
	}
	charts, err := store.ListIncidents(ctx, model.IncidentFilter{SourceType: "metric", Limit: 20})
	if err != nil || len(charts) != 1 || charts[0].SourceType != model.IncidentSourceMetric {
		t.Fatalf("charts: %+v err=%v", charts, err)
	}
	stats, err := store.GetIncidentStats(ctx, "", "metric")
	if err != nil || stats.Total != 1 || stats.High != 1 {
		t.Fatalf("chart stats: %+v err=%v", stats, err)
	}
	n, err := store.DeleteIncidents(ctx, model.IncidentFilter{SourceType: "metric"})
	if err != nil || n != 1 {
		t.Fatalf("delete charts: n=%d err=%v", n, err)
	}
	left, err := store.ListIncidents(ctx, model.IncidentFilter{Limit: 20})
	if err != nil || len(left) != 1 || left[0].Summary != "log error" {
		t.Fatalf("remaining: %+v err=%v", left, err)
	}
}

func TestLLMUsageStatsHandlesTimestamps(t *testing.T) {
	dir := t.TempDir()
	box, err := crypto.NewBox("unit-test-secret", dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	now := time.Now().UTC()
	if _, err := store.RecordLLMUsage(ctx, model.LLMUsageEvent{
		ProjectID: "p1", Model: "qwen", Purpose: "analyze",
		PromptTokens: 100, CompletionTokens: 40, TotalTokens: 140, Calls: 2,
		CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	// Legacy-style timestamp that used to make strftime() return NULL.
	if _, err := store.db.ExecContext(ctx, `
		INSERT INTO llm_usage_events (
			id, created_at, project_id, incident_id, llm_profile_id, model, provider_type,
			is_local, purpose, prompt_tokens, completion_tokens, total_tokens, calls, estimated
		) VALUES (?, ?, ?, '', '', ?, '', 0, ?, ?, ?, ?, ?, 0)`,
		"legacy-1", now.Format(time.RFC3339), "p1", "gpt-4o-mini", "manual", 10, 5, 15, 1,
	); err != nil {
		t.Fatal(err)
	}

	stats, err := store.GetLLMUsageStats(ctx, model.LLMUsageFilter{
		From: now.Add(-24 * time.Hour),
		To:   now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("GetLLMUsageStats: %v", err)
	}
	if stats.Events < 2 || stats.TotalTokens < 155 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(stats.ByDay) == 0 {
		t.Fatalf("expected by_day buckets, got none: %+v", stats)
	}
	for _, d := range stats.ByDay {
		if d.Key == "" {
			t.Fatalf("empty day key: %+v", d)
		}
	}
}

func TestLLMProfileContextWindowPersistence(t *testing.T) {
	dir := t.TempDir()
	box, err := crypto.NewBox("test-secret", dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(dir, "ctx.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	created, err := store.CreateLLMProfile(ctx, model.LLMProfile{
		Name:          "Local Qwen 32K",
		ProviderType:  model.LLMProviderOpenAICompat,
		IsLocal:       true,
		BaseURL:       "http://localhost:11434/v1",
		Model:         "qwen2.5-coder:14b",
		MaxTokens:     4096,
		ContextWindow: 32768,
	})
	if err != nil {
		t.Fatalf("CreateLLMProfile: %v", err)
	}
	if created.ContextWindow != 32768 {
		t.Fatalf("created ContextWindow=%d want 32768", created.ContextWindow)
	}

	got, err := store.GetLLMProfile(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("GetLLMProfile: %v", err)
	}
	if got.ContextWindow != 32768 || got.MaxTokens != 4096 {
		t.Fatalf("loaded profile mismatch: %+v", got)
	}

	got.ContextWindow = 65536
	updated, err := store.UpdateLLMProfile(ctx, got)
	if err != nil {
		t.Fatalf("UpdateLLMProfile: %v", err)
	}
	if updated.ContextWindow != 65536 {
		t.Fatalf("updated ContextWindow=%d want 65536", updated.ContextWindow)
	}

	list, err := store.ListLLMProfiles(ctx)
	if err != nil || len(list) != 1 || list[0].ContextWindow != 65536 {
		t.Fatalf("list mismatch: %+v err=%v", list, err)
	}
}
