package scrubber

import "regexp"

type rule struct {
	re          *regexp.Regexp
	replacement string
}

var defaultRules = []rule{
	// PEM private keys
	{
		re:          regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		replacement: "[REDACTED_PRIVATE_KEY]",
	},
	// JWT tokens
	{
		re:          regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
		replacement: "[REDACTED_JWT]",
	},
	// Authorization Bearer / Basic headers
	{
		re:          regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
		replacement: "$1 [REDACTED_TOKEN]",
	},
	// GitLab / GitHub / OpenAI / Anthropic / AWS common prefixes
	{
		re:          regexp.MustCompile(`\b(glpat-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|sk-ant-[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16})\b`),
		replacement: "[REDACTED_API_KEY]",
	},
	// URLs with embedded credentials: scheme://user:password@host
	{
		re:          regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^/\s@]+)@`),
		replacement: "$1:[REDACTED_PASSWORD]@",
	},
	// Key-value secrets (password=..., secret: "...", api_key=..., token=...)
	{
		re:          regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|api_key|apikey|access_token|refresh_token|private_key|client_secret)(\s*[:=]\s*["']?)([^\s"',;}{]{4,})`),
		replacement: "$1$2[REDACTED]",
	},
	// Email addresses
	{
		re:          regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`),
		replacement: "[REDACTED_EMAIL]",
	},
}

// Scrub masks sensitive credentials and PII in logs before sending to external LLMs.
func Scrub(input string) string {
	out := input
	for _, r := range defaultRules {
		out = r.re.ReplaceAllString(out, r.replacement)
	}
	return out
}
