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
	return BuildSearchFiltered(baseLogQL, needle, mode, caseInsensitive, "")
}

// BuildSearchFiltered is BuildSearch plus an optional JSON/logfmt channel filter.
// An empty needle with an empty channel returns the project stream selector, so a
// date window can be searched without a text query.
func BuildSearchFiltered(baseLogQL, needle, mode string, caseInsensitive bool, channel string) (string, error) {
	needle = strings.TrimSpace(needle)
	if utf8.RuneCountInString(needle) > 500 {
		return "", fmt.Errorf("запрос длиннее 500 символов")
	}
	selector, err := StreamSelector(baseLogQL)
	if err != nil {
		return "", err
	}
	clause, err := channelClause(channel)
	if err != nil {
		return "", err
	}
	if needle == "" {
		if clause == "" {
			return "", fmt.Errorf("пустой поисковый запрос")
		}
		return selector + clause, nil
	}

	var text string
	switch mode {
	case "", "contains":
		if caseInsensitive {
			text = ` |~ "(?i)` + escapeLogQLRegex(regexp.QuoteMeta(needle)) + `"`
		} else {
			text = ` |= "` + escapeLogQLString(needle) + `"`
		}
	case "regex":
		if _, err := regexp.Compile(needle); err != nil {
			return "", fmt.Errorf("некорректное регулярное выражение: %w", err)
		}
		body := escapeLogQLRegex(needle)
		if caseInsensitive && !strings.HasPrefix(needle, "(?i)") && !strings.HasPrefix(needle, "(?i:") {
			body = "(?i)" + body
		}
		text = ` |~ "` + body + `"`
	default:
		return "", fmt.Errorf("mode must be contains or regex")
	}
	return selector + clause + text, nil
}

func channelClause(channel string) (string, error) {
	channel = strings.TrimSpace(channel)
	if channel == "" {
		return "", nil
	}
	if utf8.RuneCountInString(channel) > 80 {
		return "", fmt.Errorf("channel длиннее 80 символов")
	}
	if strings.ContainsAny(channel, "\"\\\n\r") {
		return "", fmt.Errorf("недопустимые символы в channel")
	}
	quoted := regexp.QuoteMeta(channel)
	body := `(?i)(?:"channel"\s*:\s*"` + quoted + `"|channel=` + quoted + `\b)`
	return ` |~ "` + escapeLogQLRegex(body) + `"`, nil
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
