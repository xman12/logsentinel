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

	stats, err := store.GetIncidentStats(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.NeedsAction != 1 || stats.High != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
