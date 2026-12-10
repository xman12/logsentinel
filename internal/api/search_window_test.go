package api

import (
	"testing"
	"time"
)

func TestSearchWindow(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	start, end, err := searchWindow("", "", 60, now)
	if err != nil {
		t.Fatal(err)
	}
	if !end.Equal(now) || !start.Equal(now.Add(-time.Hour)) {
		t.Fatalf("lookback: %s .. %s", start, end)
	}

	start, end, err = searchWindow("2026-12-10T08:00:00Z", "2026-12-10T10:30:00Z", 60, now)
	if err != nil {
		t.Fatal(err)
	}
	if start.Format(time.RFC3339) != "2026-12-10T08:00:00Z" || end.Format(time.RFC3339) != "2026-12-10T10:30:00Z" {
		t.Fatalf("range: %s .. %s", start, end)
	}

	if _, _, err = searchWindow("2026-12-10T11:00:00Z", "2026-12-10T10:00:00Z", 60, now); err == nil {
		t.Fatal("expected inverted range")
	}
	if _, _, err = searchWindow("2026-12-01T00:00:00Z", "2026-12-10T00:00:00Z", 60, now); err == nil {
		t.Fatal("expected range over 7 days")
	}
	if _, err = parseSearchTime("not-a-date"); err == nil {
		t.Fatal("expected bad date")
	}
}
