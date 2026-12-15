package tracker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"logsentinel/internal/model"
)

func TestCreateIssueRetriesWithoutPriority(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("Authorization"); got != "OAuth secret-token" {
			t.Errorf("auth: %q", got)
		}
		if got := r.Header.Get("X-Cloud-Org-ID"); got != "org-1" {
			t.Errorf("org: %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		text := string(body)
		switch calls {
		case 1:
			if !strings.Contains(text, `"priority":"blocker"`) || !strings.Contains(text, `"markupType":"md"`) {
				t.Fatalf("first body: %s", text)
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"errors":{"priority":"unknown"},"errorMessages":[]}`))
		default:
			if strings.Contains(text, `"priority"`) {
				t.Fatalf("retry still has priority: %s", text)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"1","key":"TREK-7"}`))
		}
	}))
	defer srv.Close()

	client := NewClient(model.TrackerConnection{
		OAuthToken: "secret-token",
		OrgID:      "org-1",
		OrgKind:    model.TrackerOrgCloud,
		BaseURL:    srv.URL,
	})
	created, err := client.CreateIssue(context.Background(), "TREK", "title", "body", "task", "blocker")
	if err != nil {
		t.Fatal(err)
	}
	if created.Key != "TREK-7" || created.URL != "https://tracker.yandex.ru/TREK-7" {
		t.Fatalf("created: %+v", created)
	}
	if calls != 2 {
		t.Fatalf("calls: %d", calls)
	}
}

func TestPingReadsUserAndQueues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Org-ID") != "360-org" {
			t.Errorf("org header: %q", r.Header.Get("X-Org-ID"))
		}
		switch r.URL.Path {
		case "/myself":
			_, _ = w.Write([]byte(`{"display":"Иван","login":"ivan"}`))
		case "/queues":
			_, _ = w.Write([]byte(`[{"key":"TREK","name":"Поддержка"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(model.TrackerConnection{
		OAuthToken: "y0_token",
		OrgID:      "360-org",
		OrgKind:    model.TrackerOrg360,
		BaseURL:    srv.URL,
	})
	name, queues, err := client.Ping(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if name != "Иван" || len(queues) != 1 || queues[0].Key != "TREK" {
		t.Fatalf("ping: %s %#v", name, queues)
	}
}
