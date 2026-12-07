package grafana

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"logsentinel/internal/model"
)

func TestGrafanaClientListAndQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/datasources":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{"id":1,"uid":"prom-1","name":"Prometheus","type":"prometheus"},
				{"id":2,"uid":"loki-1","name":"Loki Prod","type":"loki","isDefault":true}
			]`))
		case "/api/datasources/proxy/uid/loki-1/loki/api/v1/query_range":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"status":"success",
				"data":{
					"resultType":"streams",
					"result":[{
						"stream":{"app":"billing","pod":"billing-1"},
						"values":[
							["1700000002000000000","ERROR second line"],
							["1700000001000000000","ERROR first line"]
						]
					}]
				}
			}`))
		case "/api/datasources/proxy/uid/loki-1/loki/api/v1/labels":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":["pod","app","namespace"]}`))
		case "/api/datasources/proxy/uid/loki-1/loki/api/v1/label/app/values":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":["orders","billing"]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-token")
	ctx := context.Background()

	ds, err := c.ListLokiDatasources(ctx)
	if err != nil {
		t.Fatalf("ListLokiDatasources: %v", err)
	}
	if len(ds) != 1 || ds[0].UID != "loki-1" {
		t.Fatalf("unexpected datasources: %+v", ds)
	}

	labels, err := c.ListLokiLabels(ctx, "loki-1")
	if err != nil || len(labels) != 3 || labels[0] != "app" {
		t.Fatalf("unexpected labels: %+v err=%v", labels, err)
	}
	vals, err := c.ListLokiLabelValues(ctx, "loki-1", "app")
	if err != nil || len(vals) != 2 || vals[0] != "billing" {
		t.Fatalf("unexpected label values: %+v err=%v", vals, err)
	}

	entries, err := c.QueryRange(ctx, "loki-1", `{app="billing"}`, time.Now().Add(-time.Hour), time.Now(), 50)
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].Line != "ERROR first line" || entries[1].Line != "ERROR second line" {
		t.Fatalf("expected ascending chronological order, got %+v", entries)
	}
}

func TestGrafanaClientLoginFallbackAndViewerSettings(t *testing.T) {
	loginCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" && r.Method == http.MethodPost {
			loginCalls++
			var creds map[string]string
			_ = json.NewDecoder(r.Body).Decode(&creds)
			if creds["user"] == "viewer" && creds["password"] == "s3cr3t" {
				http.SetCookie(w, &http.Cookie{Name: "grafana_session", Value: "sess-xyz", Path: "/"})
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"message":"Logged in"}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Simulate server where Basic Auth is disabled and only session cookie works
		ck, err := r.Cookie("grafana_session")
		if err != nil || ck.Value != "sess-xyz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/api/datasources":
			// Simulate Viewer role receiving 403 on /api/datasources
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Access denied"}`))
		case "/api/frontend/settings":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"datasources": {
					"Prometheus": {"id": 1, "uid": "prom-1", "name": "Prometheus", "type": "prometheus"},
					"Loki Viewer": {"id": 2, "uid": "loki-v", "name": "Loki Viewer", "type": "loki", "isDefault": true}
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClientFromConnection(model.GrafanaConnection{
		BaseURL:  srv.URL,
		AuthType: model.GrafanaAuthBasic,
		Username: "viewer",
		Password: "s3cr3t",
	})

	ds, err := c.ListLokiDatasources(context.Background())
	if err != nil {
		t.Fatalf("ListLokiDatasources with login+viewer fallback failed: %v", err)
	}
	if loginCalls != 1 {
		t.Fatalf("expected 1 /login call, got %d", loginCalls)
	}
	if len(ds) != 1 || ds[0].UID != "loki-v" || ds[0].Name != "Loki Viewer" {
		t.Fatalf("unexpected viewer datasources: %+v", ds)
	}
}
