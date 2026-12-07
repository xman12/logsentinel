package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var (
	reISO8601   = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?`)
	reUUID      = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reHexLong   = regexp.MustCompile(`\b0x[0-9a-fA-F]{4,}\b|\b[0-9a-fA-F]{16,}\b`)
	reIPv4      = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	reDuration  = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h)\b`)
	reNumbers   = regexp.MustCompile(`\b\d+\b`)
	reSpaces    = regexp.MustCompile(`\s+`)
	reTraceKeys = regexp.MustCompile(`(?i)\b(trace_id|request_id|req_id|span_id|correlation_id|session_id|user_id)\s*[:=]\s*["']?[^\s"',;}{]+["']?`)
)

// Normalize strips volatile identifiers (timestamps, UUIDs, IPs, hex, numbers)
// so identical error classes collapse to the same signature.
func Normalize(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	// Keep up to first 6 non-empty lines (error message + top stack frames)
	kept := make([]string, 0, 6)
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		kept = append(kept, l)
		if len(kept) >= 6 {
			break
		}
	}
	s := strings.Join(kept, "\n")
	s = reISO8601.ReplaceAllString(s, "<TS>")
	s = reTraceKeys.ReplaceAllString(s, "$1=<ID>")
	s = reUUID.ReplaceAllString(s, "<UUID>")
	s = reIPv4.ReplaceAllString(s, "<IP>")
	s = reHexLong.ReplaceAllString(s, "<HEX>")
	s = reDuration.ReplaceAllString(s, "<DUR>")
	s = reNumbers.ReplaceAllString(s, "<N>")
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.TrimSpace(strings.ToLower(s))
	if len(s) > 512 {
		s = s[:512]
	}
	return s
}

// Compute generates a stable fingerprint hash for a project + raw log message.
func Compute(projectID, rawLog string) string {
	norm := Normalize(rawLog)
	sum := sha256.Sum256([]byte(projectID + "|" + norm))
	return hex.EncodeToString(sum[:16]) // 32 hex chars
}
