package grafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"logsentinel/internal/model"
)

func TestJaegerSearchAndTrace(t *testing.T) {
	const traceBody = `{
		"data":[{
			"traceID":"abc123",
			"processes":{"p1":{"serviceName":"checkout"},"p2":{"serviceName":"payments"}},
			"spans":[
				{
					"spanID":"root",
					"operationName":"POST /checkout",
					"startTime":1700000000000000,
					"duration":150000,
					"processID":"p1",
					"tags":[{"key":"http.method","value":"POST"},{"key":"http.status_code","value":500},{"key":"error","value":true}],
					"logs":[{"timestamp":1700000000100000,"fields":[{"key":"event","value":"error"},{"key":"message","value":"card declined"}]}]
				},
				{
					"spanID":"child",
					"operationName":"charge",
					"references":[{"refType":"CHILD_OF","spanID":"root"}],
					"startTime":1700000000200000,
					"duration":80000,
					"processID":"p2",
					"tags":[{"key":"error","value":true},{"key":"exception.message","value":"card declined"}]
				}
			]
		}]
	}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources":
			_, _ = w.Write([]byte(`[
				{"id":1,"uid":"loki-1","name":"Loki","type":"loki"},
				{"id":2,"uid":"jaeger-1","name":"Jaeger","type":"jaeger"}
			]`))
		case "/api/datasources/proxy/uid/jaeger-1/api/services":
			_, _ = w.Write([]byte(`{"data":["payments","checkout"],"errors":null}`))
		case "/api/datasources/proxy/uid/jaeger-1/api/services/checkout/operations":
			_, _ = w.Write([]byte(`{"data":[{"name":"POST /checkout"},{"name":"GET /health"}]}`))
		case "/api/datasources/proxy/uid/jaeger-1/api/traces":
			if r.URL.Query().Get("service") != "checkout" {
				t.Errorf("service=%s", r.URL.Query().Get("service"))
			}
			if r.URL.Query().Get("tags") == "" {
				t.Error("expected tags")
			}
			_, _ = w.Write([]byte(traceBody))
		case "/api/datasources/proxy/uid/jaeger-1/api/traces/abc123":
			_, _ = w.Write([]byte(traceBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "token")
	ctx := context.Background()

	ds, err := c.ListJaegerDatasources(ctx)
	if err != nil || len(ds) != 1 || ds[0].UID != "jaeger-1" {
		t.Fatalf("datasources: %+v err=%v", ds, err)
	}
	services, err := c.ListJaegerServices(ctx, "jaeger-1")
	if err != nil || len(services) != 2 || services[0] != "checkout" {
		t.Fatalf("services: %+v err=%v", services, err)
	}
	ops, err := c.ListJaegerOperations(ctx, "jaeger-1", "checkout")
	if err != nil || len(ops) != 2 {
		t.Fatalf("ops: %+v err=%v", ops, err)
	}

	traces, err := c.SearchJaegerTraces(ctx, "jaeger-1", model.TraceSearchQuery{
		Service: "checkout", ErrorsOnly: true, LookbackMinutes: 30, Limit: 10,
	})
	if err != nil || len(traces) != 1 {
		t.Fatalf("search: %+v err=%v", traces, err)
	}
	if traces[0].TraceID != "abc123" || !traces[0].HasError || traces[0].RootService != "checkout" {
		t.Fatalf("summary: %+v", traces[0])
	}
	if traces[0].DurationMs < 200 || traces[0].SpanCount != 2 {
		t.Fatalf("duration/spans: %+v", traces[0])
	}

	detail, err := c.GetJaegerTrace(ctx, "jaeger-1", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Spans) != 2 || detail.Spans[0].SpanID != "root" || detail.Spans[1].Depth != 1 {
		t.Fatalf("spans: %+v", detail.Spans)
	}
	if detail.ErrorMessage != "card declined" {
		t.Fatalf("error message: %q", detail.ErrorMessage)
	}
	if detail.ExploreURL == "" {
		t.Fatal("missing explore url")
	}
}
