package grafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseDashboardInputAndImportPanels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/datasources":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{"id":1,"uid":"prom-main","name":"Prometheus","type":"prometheus","isDefault":true},
				{"id":2,"uid":"loki-1","name":"Loki","type":"loki"}
			]`))
		case "/api/dashboards/uid/svc-dash-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"dashboard": {
					"uid": "svc-dash-1",
					"title": "Billing Service Overview",
					"templating": {
						"list": [
							{"name": "app", "current": {"value": "default-app"}},
							{"name": "env", "current": {"value": "prod"}}
						]
					},
					"panels": [
						{
							"id": 10,
							"title": "HTTP 5xx Rate",
							"type": "timeseries",
							"datasource": {"type": "prometheus", "uid": "prom-main"},
							"targets": [
								{"refId": "A", "expr": "sum(rate(http_requests_total{app=\"$app\",env=\"${env}\",code=~\"5..\"}[$__rate_interval]))"}
							]
						},
						{
							"id": 20,
							"title": "Collapsed Row",
							"type": "row",
							"panels": [
								{
									"id": 21,
									"title": "Memory RSS",
									"type": "timeseries",
									"targets": [
										{"refId": "A", "expr": "process_resident_memory_bytes{app=\"$app\"}"}
									]
								}
							]
						}
					]
				}
			}`))
		case "/api/datasources/proxy/uid/prom-main/api/v1/query_range":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"status": "success",
				"data": {
					"resultType": "matrix",
					"result": [{
						"metric": {"app": "billing"},
						"values": [[1700000000, "10.5"], [1700000060, "12.0"]]
					}]
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	res, err := c.GetDashboardPanels(context.Background(), srv.URL+"/d/svc-dash-1/billing-overview?orgId=1&var-app=billing")
	if err != nil {
		t.Fatalf("GetDashboardPanels: %v", err)
	}
	if res.DashboardUID != "svc-dash-1" || res.DashboardTitle != "Billing Service Overview" {
		t.Fatalf("unexpected dashboard meta: %+v", res)
	}
	if len(res.Panels) != 2 {
		t.Fatalf("expected 2 panels (including nested row), got %d", len(res.Panels))
	}
	expr0 := res.Panels[0].Targets[0].Expr
	if !strings.Contains(expr0, `app="billing"`) || !strings.Contains(expr0, `env="prod"`) || !strings.Contains(expr0, `[5m]`) {
		t.Fatalf("expected template vars substituted, got: %s", expr0)
	}

	series, err := c.QueryPrometheusRange(context.Background(), "prom-main", expr0, time.Now().Add(-time.Hour), time.Now(), 60)
	if err != nil {
		t.Fatalf("QueryPrometheusRange: %v", err)
	}
	if len(series) != 1 || len(series[0].Points) != 2 || series[0].Points[1].Value != 12.0 {
		t.Fatalf("unexpected prometheus series: %+v", series)
	}
}
