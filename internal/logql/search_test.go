package logql

import "testing"

func TestBuildSearchContains(t *testing.T) {
	base := `{app="orders"} |~ "(?i)error"`
	got, err := BuildSearch(base, `timeout "db"`, "contains", false)
	if err != nil {
		t.Fatal(err)
	}
	want := `{app="orders"} |= "timeout \"db\""`
	if got != want {
		t.Fatalf("got %s", got)
	}

	got, err = BuildSearch(base, `PaymentFailed`, "contains", true)
	if err != nil {
		t.Fatal(err)
	}
	if got != `{app="orders"} |~ "(?i)PaymentFailed"` {
		t.Fatalf("got %s", got)
	}
}

func TestBuildSearchRegex(t *testing.T) {
	got, err := BuildSearch(`{job="api"}`, `user_id=\d+`, "regex", true)
	if err != nil {
		t.Fatal(err)
	}
	if got != `{job="api"} |~ "(?i)user_id=\\d+"` {
		t.Fatalf("got %q", got)
	}
	if _, err := BuildSearch(`{job="api"}`, `(`, "regex", false); err == nil {
		t.Fatal("expected invalid regex")
	}
}

func TestBuildSearchChannelAndEmptyNeedle(t *testing.T) {
	got, err := BuildSearchFiltered(`{app="orders"} |~ "error"`, `PaymentFailed`, "contains", true, "request")
	if err != nil {
		t.Fatal(err)
	}
	want := `{app="orders"} |~ "(?i)(?:\"channel\"\\s*:\\s*\"request\"|channel=request\\b)" |~ "(?i)PaymentFailed"`
	if got != want {
		t.Fatalf("got %s", got)
	}

	got, err = BuildSearchFiltered(`{app="orders"}`, "", "contains", true, "app.http")
	if err != nil {
		t.Fatal(err)
	}
	if got != `{app="orders"} |~ "(?i)(?:\"channel\"\\s*:\\s*\"app\\.http\"|channel=app\\.http\\b)"` {
		t.Fatalf("channel only: %s", got)
	}
	if _, err := BuildSearchFiltered(`{app="orders"}`, "", "contains", false, ""); err == nil {
		t.Fatal("expected empty query error")
	}
}

func TestCountMatches(t *testing.T) {
	line := "Error: timeout then ERROR again timeout"
	if n := CountMatches(line, "timeout", "contains", false); n != 2 {
		t.Fatalf("contains: %d", n)
	}
	if n := CountMatches(line, "error", "contains", true); n != 2 {
		t.Fatalf("ci: %d", n)
	}
	if n := CountMatches(line, `time\w+`, "regex", false); n != 2 {
		t.Fatalf("regex: %d", n)
	}
}

func TestStreamSelectorNested(t *testing.T) {
	sel, err := StreamSelector(`{app="a}b", env="prod"} |= "x"`)
	if err != nil {
		t.Fatal(err)
	}
	if sel != `{app="a}b", env="prod"}` {
		t.Fatalf("sel %s", sel)
	}
}
