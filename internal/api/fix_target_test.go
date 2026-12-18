package api

import (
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

func ids(projects []model.Project) []string {
	out := make([]string, len(projects))
	for i, p := range projects {
		out[i] = p.ID
	}
	return out
}
