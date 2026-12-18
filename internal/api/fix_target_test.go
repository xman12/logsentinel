package api

import (
	"strings"
	"testing"

	"logsentinel/internal/model"
)

func TestFixTargetsIncludesReverseLink(t *testing.T) {
	nav := model.Project{ID: "nav", Name: "navigation", GitLabRepoURL: "/repos/navigation", RelatedProjectIDs: []string{"pay"}}
	pay := model.Project{ID: "pay", Name: "payments", GitLabRepoURL: "/repos/payments"}
	other := model.Project{ID: "other", Name: "other", GitLabRepoURL: "/repos/other", RelatedProjectIDs: []string{"nav"}}
	lone := model.Project{ID: "lone", Name: "lone", GitLabRepoURL: "/repos/lone"}

	got := fixTargets([]model.Project{pay, other, lone, nav}, nav)
	if len(got) != 3 || got[0].ID != "nav" {
		t.Fatalf("%+v", ids(got))
	}
	seen := map[string]bool{}
	for _, p := range got {
		seen[p.ID] = true
	}
	if !seen["pay"] || !seen["other"] || seen["lone"] {
		t.Fatalf("%+v", ids(got))
	}
}

func TestFormatFixLogShowsCurrentStep(t *testing.T) {
	text := formatFixLog("Репозиторий «payments»: разбор причины", "fix/logsentinel-ab", []model.AgentStep{{
		Tool: "search_code", Input: "query=classifier", OutputPreview: "найдено в payments",
	}}, "Агент выполняет шаг 1")
	for _, part := range []string{"Сейчас: Агент выполняет шаг 1", "Ветка: fix/logsentinel-ab", "1. search_code", "payments"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %s", part, text)
		}
	}
}

func TestNoEditReasonIncludesToolError(t *testing.T) {
	text := noEditReason("Не нашёл точное совпадение в charge.go", []model.AgentStep{
		{Tool: "replace_in_file", Input: "file_path=charge.go", OutputPreview: "Error: old_string was not found in charge.go"},
	})
	for _, part := range []string{"Правка не применилась", "old_string was not found in charge.go", "Не нашёл точное совпадение"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %s", part, text)
		}
	}
}

func TestNoEditReasonWhenAgentNeverEdited(t *testing.T) {
	text := noEditReason("", []model.AgentStep{
		{Tool: "search_code", OutputPreview: "no matches"},
	})
	if !strings.Contains(text, "не вызвал правку файла") || !strings.Contains(text, "search_code") {
		t.Fatalf("%s", text)
	}
}

func ids(projects []model.Project) []string {
	out := make([]string, len(projects))
	for i, p := range projects {
		out[i] = p.ID
	}
	return out
}
