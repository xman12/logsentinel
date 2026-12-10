package traceid

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	reKeyed     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:trace[_-]?id|traceid|otel[._]trace[._]id|uber-trace-id)["'\s:=]+([0-9a-f]{16}|[0-9a-f]{32})\b`)
	reW3C       = regexp.MustCompile(`(?i)\b00-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}\b`)
	reSentry    = regexp.MustCompile(`(?i)sentry-trace["'\s:=]+([0-9a-f]{32})-([0-9a-f]{16})(?:-([01]))?`)
	reSentryBag = regexp.MustCompile(`(?i)sentry-trace[_-]id["'\s:=]+([0-9a-f]{32})\b`)
	reBaggage   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])baggage["'\s:=]+([^"\n\\]{1,500})`)
	// traceId / trace_id as written in logs, including UUID with dashes.
	reTraceField = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(trace[_-]?id)["'\s:=]+"?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{32}|[0-9a-f]{16})\b`)
)

var jaegerLabelKeys = map[string]struct{}{
	"trace_id":      {},
	"traceid":       {},
	"trace-id":      {},
	"otel.trace_id": {},
	"otel_trace_id": {},
}

var serviceLabelKeys = []string{"service", "service_name", "app", "container", "app_name", "job"}

var requestKeys = []string{"requestId", "request_id", "request-id", "request.id", "x-request-id"}
var correlationKeys = []string{"x-correlation-id", "correlation_id", "correlation-id", "correlation.id"}

// Hint is everything we can use to connect a log line with a Jaeger trace.
// Sentry-trace is kept separate: that id belongs to Sentry and is not a Jaeger trace id.
type Hint struct {
	JaegerIDs     []string
	TraceIDRaw    string // value as it appears in the log, used to find sibling lines
	SentryTraceID string
	SentrySpanID  string
	Service       string
	RequestID     string
	CorrelationID string
	HTTPMethod    string
	Transaction   string
	Attributes    []Attribute
}

type Attribute struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (h Hint) HasLink() bool {
	return len(h.JaegerIDs) > 0 || h.SentryTraceID != "" || h.RequestID != "" || h.CorrelationID != "" || h.Transaction != ""
}

// Extract returns Jaeger/W3C trace ids. sentry-trace is not included.
func Extract(line string, labels map[string]string) []string {
	return Parse(line, labels).JaegerIDs
}

func Parse(line string, labels map[string]string) Hint {
	var hint Hint
	sentryIDs := map[string]struct{}{}

	if m := reSentry.FindStringSubmatch(line); len(m) >= 3 {
		hint.SentryTraceID = strings.ToLower(m[1])
		hint.SentrySpanID = strings.ToLower(m[2])
		sentryIDs[hint.SentryTraceID] = struct{}{}
	}
	if m := reSentryBag.FindStringSubmatch(line); len(m) == 2 {
		id := strings.ToLower(m[1])
		sentryIDs[id] = struct{}{}
		if hint.SentryTraceID == "" {
			hint.SentryTraceID = id
		}
	}

	seen := map[string]struct{}{}
	addJaeger := func(id string) {
		id = strings.ToLower(strings.TrimSpace(id))
		if len(id) != 16 && len(id) != 32 {
			return
		}
		if _, sentry := sentryIDs[id]; sentry {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		hint.JaegerIDs = append(hint.JaegerIDs, id)
	}
	for _, m := range reW3C.FindAllStringSubmatch(line, 3) {
		addJaeger(m[1])
	}
	for _, m := range reKeyed.FindAllStringSubmatch(line, 4) {
		addJaeger(m[1])
	}
	for k, v := range labels {
		lk := strings.ToLower(k)
		if _, ok := jaegerLabelKeys[lk]; ok && !strings.Contains(lk, "sentry") {
			addJaeger(v)
			if i := strings.IndexByte(v, ':'); i > 0 {
				addJaeger(v[:i])
			}
		}
	}
	if raw, norm := traceField(line, labels); norm != "" && !isSentryID(norm, sentryIDs) {
		hint.TraceIDRaw = raw
		hint.JaegerIDs = prependID(hint.JaegerIDs, norm)
	}
	if len(hint.JaegerIDs) > 3 {
		hint.JaegerIDs = hint.JaegerIDs[:3]
	}

	hint.RequestID = firstField(line, labels, requestKeys)
	hint.CorrelationID = firstField(line, labels, correlationKeys)
	hint.HTTPMethod = strings.ToUpper(firstField(line, labels, []string{"http.method", "http.request.method", "method"}))
	hint.Transaction = firstField(line, labels, []string{"sentry-transaction", "transaction", "http.route", "http.target"})
	hint.Service = firstField(line, labels, serviceLabelKeys)
	parseBaggage(line, &hint)

	if hint.TraceIDRaw != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "traceId", Value: hint.TraceIDRaw})
	}
	if hint.SentryTraceID != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "sentry-trace", Value: hint.SentryTraceID})
	}
	if hint.RequestID != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "request_id", Value: hint.RequestID})
	}
	if hint.CorrelationID != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "correlation_id", Value: hint.CorrelationID})
	}
	if hint.Transaction != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "transaction", Value: hint.Transaction})
	}
	if hint.Service != "" {
		hint.Attributes = append(hint.Attributes, Attribute{Key: "service", Value: hint.Service})
	}
	return hint
}

func traceField(line string, labels map[string]string) (raw, normalized string) {
	for _, key := range []string{"traceId", "trace_id", "trace-id"} {
		if v := fieldInLabels(labels, key); v != "" && !strings.Contains(strings.ToLower(key), "sentry") {
			if norm, ok := normalizeTraceValue(v); ok {
				return v, norm
			}
		}
	}
	for _, loc := range reTraceField.FindAllStringSubmatchIndex(line, 6) {
		if len(loc) < 6 {
			continue
		}
		key := line[loc[2]:loc[3]]
		if strings.Contains(strings.ToLower(prefix(line, loc[2])), "sentry") {
			continue
		}
		_ = key
		raw = line[loc[4]:loc[5]]
		if norm, ok := normalizeTraceValue(raw); ok {
			return raw, norm
		}
	}
	return "", ""
}

func prefix(s string, end int) string {
	start := end - 16
	if start < 0 {
		start = 0
	}
	return s[start:end]
}

func normalizeTraceValue(v string) (string, bool) {
	compact := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), "-", ""))
	if len(compact) != 16 && len(compact) != 32 {
		return "", false
	}
	for _, c := range compact {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return compact, true
}

func isSentryID(id string, sentryIDs map[string]struct{}) bool {
	_, ok := sentryIDs[id]
	return ok
}

func prependID(ids []string, id string) []string {
	out := []string{id}
	for _, existing := range ids {
		if existing == id {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func parseBaggage(line string, hint *Hint) {
	m := reBaggage.FindStringSubmatch(line)
	if len(m) < 2 {
		return
	}
	raw := strings.Trim(m[1], `"' `)
	for _, part := range strings.Split(raw, ",") {
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val, _ = url.QueryUnescape(strings.TrimSpace(val))
		val = strings.Trim(val, `"'`)
		if val == "" {
			continue
		}
		switch strings.ToLower(key) {
		case "sentry-transaction":
			hint.Transaction = val
		case "sentry-trace_id":
			if hint.SentryTraceID == "" && len(val) == 32 {
				hint.SentryTraceID = strings.ToLower(val)
			}
		}
	}
}

func firstField(line string, labels map[string]string, keys []string) string {
	for _, key := range keys {
		if v := fieldInLabels(labels, key); v != "" {
			return v
		}
	}
	for _, key := range keys {
		if v := fieldInLine(line, key); v != "" {
			return v
		}
	}
	return ""
}

func fieldInLabels(labels map[string]string, key string) string {
	for k, v := range labels {
		if strings.EqualFold(k, key) {
			return cleanValue(v)
		}
	}
	return ""
}

func fieldInLine(line, key string) string {
	re := regexp.MustCompile(`(?i)(?:^|[^a-z0-9])` + regexp.QuoteMeta(key) + `["'\s:=]+"?([^"'\s,;}\\]{1,160})`)
	m := re.FindStringSubmatch(line)
	if len(m) < 2 {
		return ""
	}
	return cleanValue(m[1])
}

func cleanValue(v string) string {
	v = strings.Trim(strings.TrimSpace(v), `"'`)
	if len(v) > 160 {
		v = v[:160]
	}
	return v
}
