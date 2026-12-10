package traceid

import "testing"

func TestParseSeparatesSentryFromJaeger(t *testing.T) {
	line := `level=error sentry-trace=771a43a4192642f0b136d5159c501700-7c0c632658054d90-1 x-request-id=req_abc123 baggage="sentry-transaction=GET%20%2Fapi%2Forders,sentry-trace_id=771a43a4192642f0b136d5159c501700" traceparent=00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01`
	hint := Parse(line, map[string]string{"service": "checkout"})

	if hint.SentryTraceID != "771a43a4192642f0b136d5159c501700" {
		t.Fatalf("sentry id: %#v", hint)
	}
	if hint.SentrySpanID != "7c0c632658054d90" {
		t.Fatalf("sentry span: %#v", hint)
	}
	if len(hint.JaegerIDs) != 1 || hint.JaegerIDs[0] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("jaeger ids should ignore sentry-trace: %#v", hint.JaegerIDs)
	}
	if hint.RequestID != "req_abc123" {
		t.Fatalf("request id: %q", hint.RequestID)
	}
	if hint.Transaction != "GET /api/orders" {
		t.Fatalf("transaction: %q", hint.Transaction)
	}
	if hint.Service != "checkout" {
		t.Fatalf("service: %q", hint.Service)
	}
	if Extract(line, nil)[0] == hint.SentryTraceID {
		t.Fatal("Extract leaked sentry trace id")
	}
}
