package traceid

import "testing"

func TestExtract(t *testing.T) {
	line := `{"level":"error","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","msg":"failed"} traceparent=00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01`
	ids := Extract(line, map[string]string{"traceId": "ABCDEFabcdef1234"})
	if len(ids) < 2 {
		t.Fatalf("ids: %#v", ids)
	}
	if ids[0] != "4bf92f3577b34da6a3ce929d0e0e4736" && ids[1] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("missing w3c id: %#v", ids)
	}
	foundShort := false
	for _, id := range ids {
		if id == "abcdefabcdef1234" {
			foundShort = true
		}
	}
	if !foundShort {
		t.Fatalf("missing label id: %#v", ids)
	}
}
