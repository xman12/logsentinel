package traceid

import (
	"regexp"
	"strings"
)

var (
	reKeyed = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:trace[_-]?id|traceid|otel[._]trace[._]id|uber-trace-id)["'\s:=]+([0-9a-f]{16}|[0-9a-f]{32})\b`)
	reW3C   = regexp.MustCompile(`(?i)\b00-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}\b`)
)

var labelKeys = map[string]struct{}{
	"trace_id":      {},
	"traceid":       {},
	"trace-id":      {},
	"otel.trace_id": {},
	"otel_trace_id": {},
}

// Extract returns unique lowercase trace IDs found in a log line and its labels.
func Extract(line string, labels map[string]string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(id string) {
		id = strings.ToLower(strings.TrimSpace(id))
		if len(id) != 16 && len(id) != 32 {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= 3 {
			return
		}
	}
	for _, m := range reW3C.FindAllStringSubmatch(line, 3) {
		add(m[1])
	}
	for _, m := range reKeyed.FindAllStringSubmatch(line, 3) {
		add(m[1])
	}
	for k, v := range labels {
		if _, ok := labelKeys[strings.ToLower(k)]; !ok {
			continue
		}
		add(v)
		if i := strings.IndexByte(v, ':'); i > 0 {
			add(v[:i])
		}
	}
	if len(out) > 3 {
		return out[:3]
	}
	return out
}
