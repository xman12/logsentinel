package fixagent

import (
	"context"
	"strings"
	"testing"

	"logsentinel/internal/llm"
	"logsentinel/internal/model"
)

func TestChooseProjectSkipsModelForOneRepo(t *testing.T) {
	provider := &scripted{}
	choice, err := ChooseProject(context.Background(), provider, model.LLMProfile{}, model.Incident{ProjectName: "nav"}, []RepoCandidate{{
		ID: "nav", Name: "nav", Repo: "/repos/nav",
	}}, "nav")
	if err != nil {
		t.Fatal(err)
	}
	if choice.ProjectID != "nav" || choice.Calls != 0 {
		t.Fatalf("%+v", choice)
	}
}

func TestChooseProjectUsesRelatedRepo(t *testing.T) {
	provider := &scripted{responses: []llm.ChatResponse{{
		Content: `{"project_id":"pay","reason":"таймаут пришёл из вызова payments"}`,
		Usage:   llm.Usage{TotalTokens: 12},
	}}}
	choice, err := ChooseProject(context.Background(), provider, model.LLMProfile{}, model.Incident{
		ProjectName: "navigation",
		Summary:     "timeout calling payments",
		RawLog:      "upstream payments timeout",
	}, []RepoCandidate{
		{ID: "nav", Name: "navigation", Repo: "/repos/navigation"},
		{ID: "pay", Name: "payments", Repo: "/repos/payments"},
	}, "nav")
	if err != nil {
		t.Fatal(err)
	}
	if choice.ProjectID != "pay" || choice.Calls != 1 || !strings.Contains(choice.Reason, "payments") {
		t.Fatalf("%+v", choice)
	}
}

func TestChooseProjectFallsBackOnUnknownID(t *testing.T) {
	provider := &scripted{responses: []llm.ChatResponse{{
		Content: `{"project_id":"missing","reason":"нет"}`,
	}}}
	choice, err := ChooseProject(context.Background(), provider, model.LLMProfile{}, model.Incident{}, []RepoCandidate{
		{ID: "nav", Name: "navigation"},
		{ID: "pay", Name: "payments"},
	}, "nav")
	if err != nil {
		t.Fatal(err)
	}
	if choice.ProjectID != "nav" || !strings.Contains(choice.Reason, "неизвестн") {
		t.Fatalf("%+v", choice)
	}
}
