package scrubber

import (
	"strings"
	"testing"
)

func TestScrubRedactsSecrets(t *testing.T) {
	in := `2026-12-05 ERROR auth failed for user@example.com header="Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U" dsn=postgres://admin:supersecret99@db.local:5432/app token=glpat-abcdefghijklmnopqrst`
	out := Scrub(in)

	for _, forbidden := range []string{"user@example.com", "eyJhbGciOiJIUzI1Ni", "supersecret99", "glpat-abcdefghijklmnopqrst"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("expected %q to be redacted, got: %s", forbidden, out)
		}
	}
	if !strings.Contains(out, "[REDACTED_EMAIL]") {
		t.Errorf("expected email placeholder in: %s", out)
	}
	if !strings.Contains(out, "[REDACTED_PASSWORD]") {
		t.Errorf("expected password placeholder in: %s", out)
	}
}
