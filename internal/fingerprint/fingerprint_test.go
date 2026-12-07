package fingerprint

import "testing"

func TestComputeDeduplicatesVolatileValues(t *testing.T) {
	log1 := `2026-12-05T10:01:02.123Z ERROR failed to charge order_id=550e8400-e29b-41d4-a716-446655440000 ip=10.0.1.24:53122 took 142ms request_id=abc123`
	log2 := `2026-12-05T11:45:59.999Z ERROR failed to charge order_id=123e4567-e89b-12d3-a456-426614174000 ip=192.168.10.5:44100 took 890ms request_id=xyz987`
	log3 := `2026-12-05T11:45:59.999Z ERROR database connection refused on pool primary`

	fp1 := Compute("proj-1", log1)
	fp2 := Compute("proj-1", log2)
	fp3 := Compute("proj-1", log3)

	if fp1 != fp2 {
		t.Fatalf("expected identical fingerprints for same error class, got %s vs %s", fp1, fp2)
	}
	if fp1 == fp3 {
		t.Fatalf("expected distinct fingerprints for different errors, both %s", fp1)
	}
}
