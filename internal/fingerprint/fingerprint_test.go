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
		t.Fatalf("expected identical fingerprints for same error class, got %s vs %s\nnorm1=%s\nnorm2=%s",
			fp1, fp2, Normalize(log1), Normalize(log2))
	}
	if fp1 == fp3 {
		t.Fatalf("expected distinct fingerprints for different errors, both %s", fp1)
	}
}

func TestComputeDeduplicatesJSONLogsWithDifferentRequestMetadata(t *testing.T) {
	j1 := `{"timestamp":"2026-12-07T10:00:01Z","level":"error","logger":"billing.charge","msg":"payment gateway timeout","requestId":"req_abc123xyz","trace_id":"9f86d081884c7d65","user_id":"alice@example.com","url":"/api/pay?order=111&token=aaa","duration_ms":3012,"pod":"billing-6d8f9b7c4-xk92p"}`
	j2 := `{"timestamp":"2026-12-07T10:05:44Z","level":"error","logger":"billing.charge","msg":"payment gateway timeout","requestId":"req_zzz999qqq","trace_id":"1a2b3c4d5e6f7a8b","user_id":"bob@corp.org","url":"/api/pay?order=222&token=bbb","duration_ms":5120,"pod":"billing-6d8f9b7c4-m4p1q"}`
	j3 := `{"timestamp":"2026-12-07T10:05:44Z","level":"error","logger":"billing.charge","msg":"invalid card cvv"}`

	fp1 := Compute("proj-1", j1)
	fp2 := Compute("proj-1", j2)
	fp3 := Compute("proj-1", j3)

	if fp1 != fp2 {
		t.Fatalf("expected identical JSON fingerprints, got %s vs %s\nnorm1=%s\nnorm2=%s",
			fp1, fp2, Normalize(j1), Normalize(j2))
	}
	if fp1 == fp3 {
		t.Fatalf("expected distinct JSON fingerprints for different messages")
	}
}

func TestComputeDeduplicatesNestedMonologJSON(t *testing.T) {
	m1 := `{"message":"Uncaught PHP Exception","context":{"exception":{"class":"PDOException","message":"SQLSTATE[08006] connection refused for user 42"}},"level_name":"CRITICAL","channel":"request","datetime":"2026-12-07T11:00:01+00:00","extra":{"request_id":"aaa111"}}`
	m2 := `{"message":"Uncaught PHP Exception","context":{"exception":{"class":"PDOException","message":"SQLSTATE[08006] connection refused for user 9981"}},"level_name":"CRITICAL","channel":"request","datetime":"2026-12-07T11:09:55+00:00","extra":{"request_id":"bbb222"}}`

	if Compute("p", m1) != Compute("p", m2) {
		t.Fatalf("expected identical Monolog JSON fingerprints:\nnorm1=%s\nnorm2=%s", Normalize(m1), Normalize(m2))
	}
}
