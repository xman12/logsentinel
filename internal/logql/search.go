package logql

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// StreamSelector returns the leading `{...}` selector of a LogQL query.
func StreamSelector(logql string) (string, error) {
	s := strings.TrimSpace(logql)
	if s == "" || s[0] != '{' {
		return "", fmt.Errorf("LogQL проекта должен начинаться с селектора потока {...}")
	}
	depth := 0
	inStr := false
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1], nil
			}
		}
	}
	return "", fmt.Errorf("не закрыт селектор потока в LogQL проекта")
}

// BuildSearch appends a line filter that matches needle inside the project's stream.
// mode is "contains" (substring) or "regex".
func BuildSearch(baseLogQL, needle, mode string, caseInsensitive bool) (string, error) {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return "", fmt.Errorf("пустой поисковый запрос")
	}
	if utf8.RuneCountInString(needle) > 500 {
		return "", fmt.Errorf("запрос длиннее 500 символов")
	}
	selector, err := StreamSelector(baseLogQL)
	if err != nil {
		return "", err
	}

	switch mode {
	case "", "contains":
		if caseInsensitive {
			return selector + ` |~ "(?i)` + escapeLogQLRegex(regexp.QuoteMeta(needle)) + `"`, nil
		}
		return selector + ` |= "` + escapeLogQLString(needle) + `"`, nil
	case "regex":
		if _, err := regexp.Compile(needle); err != nil {
			return "", fmt.Errorf("некорректное регулярное выражение: %w", err)
		}
		body := escapeLogQLRegex(needle)
		if caseInsensitive && !strings.HasPrefix(needle, "(?i)") && !strings.HasPrefix(needle, "(?i:") {
			body = "(?i)" + body
		}
		return selector + ` |~ "` + body + `"`, nil
	default:
		return "", fmt.Errorf("mode must be contains or regex")
	}
}

// CountMatches returns how many times needle occurs in line.
func CountMatches(line, needle, mode string, caseInsensitive bool) int {
	needle = strings.TrimSpace(needle)
	if needle == "" || line == "" {
		return 0
	}
	var re *regexp.Regexp
	var err error
	switch mode {
	case "regex":
		pat := needle
		if caseInsensitive && !strings.HasPrefix(pat, "(?i)") && !strings.HasPrefix(pat, "(?i:") {
			pat = "(?i)" + pat
		}
		re, err = regexp.Compile(pat)
	default:
		pat := regexp.QuoteMeta(needle)
		if caseInsensitive {
			pat = "(?i)" + pat
		}
		re, err = regexp.Compile(pat)
		if err == nil && !caseInsensitive {
			return strings.Count(line, needle)
		}
	}
	if err != nil || re == nil {
		return 0
	}
	return len(re.FindAllStringIndex(line, -1))
}

func escapeLogQLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", ``)
	return s
}

func escapeLogQLRegex(s string) string {
	// The pattern sits inside a LogQL double-quoted string.
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", ``)
	s = strings.ReplaceAll(s, "\r", ``)
	return s
}
