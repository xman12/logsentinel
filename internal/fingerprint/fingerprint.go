package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	reISO8601    = regexp.MustCompile(`\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?`)
	reCLFTime    = regexp.MustCompile(`\d{2}/[A-Za-z]{3}/\d{4}:\d{2}:\d{2}:\d{2}(?:\s*[+-]\d{4})?`)
	reSyslogTime = regexp.MustCompile(`\b(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}\b`)
	reUUID       = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reEmail      = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	reQueryStr   = regexp.MustCompile(`\?[^\s"'}\]]+`)
	reK8sPod     = regexp.MustCompile(`-[0-9a-f]{8,10}-[a-z0-9]{5}\b`)
	reJWT        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	reHexLong    = regexp.MustCompile(`\b0x[0-9a-fA-F]{4,}\b|\b[0-9a-fA-F]{12,}\b`)
	reIPv4       = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	reDuration   = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h)\b`)
	reNumbers    = regexp.MustCompile(`\b\d+\b`)
	reSpaces     = regexp.MustCompile(`\s+`)

	// Matches volatile key-value fields in BOTH plain text (trace_id=abc) and JSON ("traceId": "abc")
	reVolatileKV = regexp.MustCompile(
		`(?i)["']?(?:trace[_-]?id|request[_-]?id|req[_-]?id|span[_-]?id|correlation[_-]?id|session[_-]?id|user[_-]?id|account[_-]?id|order[_-]?id|client[_-]?id|tx[_-]?id|pod(?:_name)?|instance|host(?:name)?|remote[_-]?addr|client[_-]?ip|ip|latency|duration|elapsed(?:_ms)?|timestamp|time|ts)["']?\s*[:=]\s*["']?[^\s"',;}{]+["']?`,
	)
)

// Normalize produces a canonical error signature from raw log text (JSON or plain text)
// so repeated occurrences of the same error class collapse to a single fingerprint.
func Normalize(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	// 1. If the log line is structured JSON (or has a JSON object body), extract only stable semantic fields.
	if canonical, ok := extractStableJSON(trimmed); ok {
		return normalizeText(canonical)
	}

	// 2. Plain text / multiline stacktrace: keep up to first 5 non-empty lines.
	lines := strings.Split(trimmed, "\n")
	kept := make([]string, 0, 5)
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		kept = append(kept, l)
		if len(kept) >= 5 {
			break
		}
	}
	return normalizeText(strings.Join(kept, "\n"))
}

// extractStableJSON parses a JSON log entry and extracts only stable error-identifying fields,
// ignoring volatile per-request metadata (request_id, trace_id, timestamp, user_id, url, duration, etc.).
func extractStableJSON(raw string) (string, bool) {
	jsonStr := raw
	if !strings.HasPrefix(jsonStr, "{") {
		// Some log collectors prefix JSON with a timestamp/stream header: "2026-... stderr F {...}"
		if idx := strings.Index(jsonStr, "{"); idx > 0 && idx < 120 && strings.HasSuffix(jsonStr, "}") {
			jsonStr = jsonStr[idx:]
		} else {
			return "", false
		}
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(jsonStr), &obj); err != nil || len(obj) == 0 {
		return "", false
	}

	// Case-insensitive lookup map
	ci := make(map[string]any, len(obj))
	for k, v := range obj {
		ci[strings.ToLower(k)] = v
	}

	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := ci[k]; ok && v != nil {
				s := stringifyVal(v)
				if s != "" {
					return s
				}
			}
		}
		return ""
	}

	parts := make([]string, 0, 6)
	if lvl := pick("level", "lvl", "severity", "level_name"); lvl != "" {
		parts = append(parts, "lvl="+lvl)
	}
	if ch := pick("logger", "channel", "component", "caller", "source", "file"); ch != "" {
		parts = append(parts, "src="+ch)
	}
	if msg := pick("msg", "message", "short_message", "event"); msg != "" {
		parts = append(parts, "msg="+msg)
	}
	if errVal := pick("error", "err", "error_message", "exception", "error.message", "exception.class"); errVal != "" {
		parts = append(parts, "err="+errVal)
	}
	// Check nested context/extra for exception/error (common in Symfony/Monolog & structured loggers)
	if ctxMap, ok := ci["context"].(map[string]any); ok {
		for _, k := range []string{"exception", "error", "err", "class", "code"} {
			if v, exists := ctxMap[k]; exists && v != nil {
				if s := stringifyVal(v); s != "" {
					parts = append(parts, "ctx."+k+"="+s)
				}
			}
		}
	}
	if code := pick("code", "error_code", "status", "status_code", "http_status"); code != "" {
		parts = append(parts, "code="+code)
	}

	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " | "), true
}

func stringifyVal(v any) string {
	switch val := v.(type) {
	case string:
		// Keep first 2 lines if multi-line stacktrace inside JSON string
		lines := strings.Split(strings.TrimSpace(val), "\n")
		if len(lines) > 2 {
			return strings.Join(lines[:2], "\n")
		}
		return strings.TrimSpace(val)
	case float64:
		return fmt.Sprintf("%g", val)
	case bool:
		return fmt.Sprintf("%v", val)
	case map[string]any:
		// Extract message/class from nested error object (e.g. {"class":"PDOException","message":"..."})
		var bits []string
		for _, k := range []string{"class", "type", "name", "code", "message", "msg", "file"} {
			if sub, ok := val[k]; ok && sub != nil {
				if s, ok := sub.(string); ok && s != "" {
					bits = append(bits, k+"="+s)
				}
			}
		}
		return strings.Join(bits, " ")
	default:
		return ""
	}
}

func normalizeText(s string) string {
	s = reISO8601.ReplaceAllString(s, "<TS>")
	s = reCLFTime.ReplaceAllString(s, "<TS>")
	s = reSyslogTime.ReplaceAllString(s, "<TS>")
	s = reJWT.ReplaceAllString(s, "<JWT>")
	s = reVolatileKV.ReplaceAllString(s, "<KV>")
	s = reUUID.ReplaceAllString(s, "<UUID>")
	s = reEmail.ReplaceAllString(s, "<EMAIL>")
	s = reQueryStr.ReplaceAllString(s, "?<QUERY>")
	s = reK8sPod.ReplaceAllString(s, "-<POD>")
	s = reIPv4.ReplaceAllString(s, "<IP>")
	s = reHexLong.ReplaceAllString(s, "<HEX>")
	s = reDuration.ReplaceAllString(s, "<DUR>")
	s = reNumbers.ReplaceAllString(s, "<N>")
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.TrimSpace(strings.ToLower(s))
	if len(s) > 400 {
		s = s[:400]
	}
	return s
}

// Compute generates a stable fingerprint hash for a project + raw log message.
func Compute(projectID, rawLog string) string {
	norm := Normalize(rawLog)
	sum := sha256.Sum256([]byte(projectID + "|" + norm))
	return hex.EncodeToString(sum[:16]) // 32 hex chars
}
