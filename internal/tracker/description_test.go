package tracker

import (
	"strings"
	"testing"
	"time"

	"logsentinel/internal/model"
)

func TestDescriptionIncludesIncidentDetails(t *testing.T) {
	analyzed := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	inc := model.Incident{
		ID:          "inc-1",
		ProjectName: "Billing API",
		Status:      model.IncidentStatusOpen,
		NeedsAction: true,
		Severity:    model.SeverityCritical,
		Category:    "code_bug",
		Summary:     "Всплеск 5xx",
		RootCause:   "Таймаут шлюза",
		RecommendedActions: []string{
			"Проверить retry",
		},
		Evidence: []model.CodeEvidence{{
			FilePath:  "payments/charge.go",
			StartLine: 40,
			EndLine:   58,
			Reason:    "нет retry",
			CommitSHA: "abc",
		}},
		Confidence:   0.86,
		RawLog:       "charge failed",
		Fingerprint:  "fp-1",
		AnalyzedAt:   &analyzed,
		LLMModelUsed: "qwen",
		Occurrences:  3,
		FirstSeenAt:  analyzed,
		LastSeenAt:   analyzed,
		Labels:       map[string]string{"app": "billing"},
	}
	if got := Summary(inc); got != "[CRITICAL] Всплеск 5xx" {
		t.Fatalf("summary: %q", got)
	}
	if PriorityKey(inc.Severity) != "blocker" {
		t.Fatalf("priority: %s", PriorityKey(inc.Severity))
	}
	body := Description(inc)
	for _, want := range []string{
		"## Причина",
		"Таймаут шлюза",
		"- [ ] Проверить retry",
		"`payments/charge.go:40-58`",
		"charge failed",
		"Баг в коде",
		"Fingerprint: fp-1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("description missing %q\n%s", want, body)
		}
	}
}
