package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"logsentinel/internal/model"
)

func TestDesktopSession(t *testing.T) {
	host := "127.0.0.1:41234"
	token := newSession()
	h := privateHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), host, token)
	for _, tc := range []struct {
		host, origin, cookie string
		want                 int
	}{
		{host, "", "", 403}, {host, "", "wrong", 403}, {"localhost", "", token, 403},
		{host, "http://localhost", token, 403}, {host, "", token, 204}, {host, "http://" + host, token, 204},
	} {
		r := httptest.NewRequest("GET", "http://"+tc.host+"/", nil)
		if tc.cookie != "" {
			r.AddCookie(&http.Cookie{Name: "ls_session", Value: tc.cookie})
		}
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d want %d", tc.host, tc.origin, w.Code, tc.want)
		}
	}
}

func TestDesktopNotifications(t *testing.T) {
	events := make(desktopEvents, 4)
	for _, i := range []model.Incident{{ID: "one", Severity: "high", NeedsAction: true}, {Severity: "critical"}, {Severity: "low", NeedsAction: true}} {
		if err := events.NotifyIncident(context.Background(), model.Project{}, i); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 1 || (<-events).ID != "one" {
		t.Fatal("unexpected notifications")
	}
}
