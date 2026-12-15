package tracker

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"logsentinel/internal/model"
)

const maxDescriptionRunes = 48000

var categoryNames = map[string]string{
	"code_bug":            "Баг в коде",
	"external_dependency": "Внешняя зависимость",
	"client_error":        "Клиентская ошибка",
	"infrastructure":      "Инфраструктура",
	"config":              "Конфигурация",
	"unknown":             "Не определено",
}

var statusNames = map[model.IncidentStatus]string{
	model.IncidentStatusOpen:      "Открыт",
	model.IncidentStatusAnalyzing: "Анализ...",
	model.IncidentStatusResolved:  "Решён",
	model.IncidentStatusIgnored:   "Игнор",
	model.IncidentStatusError:     "Ошибка анализа",
}

// Summary is the Tracker issue title, capped at the API limit.
func Summary(inc model.Incident) string {
	title := strings.TrimSpace(inc.Summary)
	if title == "" {
		title = "Инцидент без заголовка"
	}
	sev := strings.ToUpper(strings.TrimSpace(string(inc.Severity)))
	if sev == "" {
		sev = "MEDIUM"
	}
	return truncateRunes("["+sev+"] "+title, 255)
}

// PriorityKey maps incident severity onto a default Tracker priority key.
func PriorityKey(sev model.IncidentSeverity) string {
	switch sev {
	case model.SeverityCritical:
		return "blocker"
	case model.SeverityHigh:
		return "critical"
	case model.SeverityLow:
		return "minor"
	case model.SeverityIgnore:
		return "trivial"
	default:
		return "normal"
	}
}

// Description is the issue body in Markdown. Tracker is asked to render it as md.
func Description(inc model.Incident) string {
	var parts []string
	parts = append(parts, section("Контекст", contextBody(inc)))
	cause := strings.TrimSpace(inc.RootCause)
	if cause == "" {
		cause = "Причина пока не определена."
	}
	parts = append(parts, section("Причина", cause))

	var actions []string
	for _, act := range inc.RecommendedActions {
		act = strings.TrimSpace(act)
		if act != "" {
			actions = append(actions, "- [ ] "+act)
		}
	}
	if len(actions) > 0 {
		parts = append(parts, section("Что сделать", strings.Join(actions, "\n")))
	}

	if text := evidenceBody(inc.Evidence); text != "" {
		parts = append(parts, section("Места в коде", text))
	}
	if inc.MetricData != nil {
		if text := metricBody(inc.MetricData); text != "" {
			parts = append(parts, section("Аномалия на графике", text))
		}
	}
	if errText := strings.TrimSpace(inc.AnalysisError); errText != "" {
		parts = append(parts, section("Ошибка анализа", errText))
	}
	if logText := strings.TrimSpace(inc.RawLog); logText != "" {
		parts = append(parts, section("Исходный лог", "```\n"+logText+"\n```"))
	}
	if text := labelsBody(inc.Labels); text != "" {
		parts = append(parts, section("Метки", text))
	}
	if text := contextLogsBody(inc.ContextLogs); text != "" {
		parts = append(parts, section(fmt.Sprintf("Контекст Loki (%d)", len(inc.ContextLogs)), text))
	}
	if text := stepsBody(inc.AgentSteps); text != "" {
		parts = append(parts, section("Шаги расследования", text))
	}
	if fp := strings.TrimSpace(inc.Fingerprint); fp != "" {
		parts = append(parts, section("Служебное", "- Fingerprint: "+fp))
	}

	body := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if utf8.RuneCountInString(body) > maxDescriptionRunes {
		body = truncateRunes(body, maxDescriptionRunes) + "\n\n…описание обрезано из-за размера"
	}
	return body + "\n"
}

func contextBody(inc model.Incident) string {
	var lines []string
	if name := strings.TrimSpace(inc.ProjectName); name != "" {
		lines = append(lines, "- Проект: "+name)
	}
	status := statusNames[inc.Status]
	if status == "" {
		status = string(inc.Status)
	}
	sev := strings.TrimSpace(string(inc.Severity))
	if sev == "" {
		sev = "medium"
	}
	category := categoryNames[inc.Category]
	if category == "" {
		category = inc.Category
		if category == "" {
			category = "Не определено"
		}
	}
	reaction := "не требуется"
	if inc.NeedsAction {
		reaction = "требуется"
	}
	source := "лог"
	if inc.SourceType == model.IncidentSourceMetric {
		source = "график"
	}
	occurrences := inc.Occurrences
	if occurrences <= 0 {
		occurrences = 1
	}
	lines = append(lines,
		"- Статус: "+status,
		"- Severity: "+sev,
		"- Категория: "+category,
		"- Реакция: "+reaction,
		"- Источник: "+source,
		fmt.Sprintf("- Повторений: %d", occurrences),
		"- Первый раз: "+formatTime(inc.FirstSeenAt),
		"- Последний раз: "+formatTime(inc.LastSeenAt),
	)
	if inc.AnalyzedAt != nil {
		lines = append(lines, "- Проанализировано: "+formatTime(*inc.AnalyzedAt))
	}
	lines = append(lines, fmt.Sprintf("- Уверенность модели: %d%%", int(inc.Confidence*100+0.5)))
	if modelName := strings.TrimSpace(inc.LLMModelUsed); modelName != "" {
		lines = append(lines, "- Модель: "+modelName)
	}
	lines = append(lines, "- ID: "+inc.ID)
	return strings.Join(lines, "\n")
}

func evidenceBody(items []model.CodeEvidence) string {
	var blocks []string
	for _, ev := range items {
		path := strings.TrimSpace(ev.FilePath)
		if path == "" {
			continue
		}
		loc := path
		if ev.StartLine > 0 && ev.EndLine > ev.StartLine {
			loc = fmt.Sprintf("%s:%d-%d", path, ev.StartLine, ev.EndLine)
		} else if ev.StartLine > 0 {
			loc = fmt.Sprintf("%s:%d", path, ev.StartLine)
		}
		line := "- `" + loc + "`"
		if reason := strings.TrimSpace(ev.Reason); reason != "" {
			line += " — " + reason
		}
		if sha := strings.TrimSpace(ev.CommitSHA); sha != "" {
			line += "\n  Commit: " + sha
		}
		if link := strings.TrimSpace(ev.GitLabURL); link != "" {
			line += "\n  " + link
		}
		blocks = append(blocks, line)
	}
	return strings.Join(blocks, "\n")
}

func metricBody(m *model.MetricSnapshot) string {
	if m == nil {
		return ""
	}
	var lines []string
	if v := strings.TrimSpace(m.MonitorName); v != "" {
		lines = append(lines, "- Монитор: "+v)
	}
	if v := strings.TrimSpace(m.PanelTitle); v != "" {
		lines = append(lines, "- Панель: "+v)
	}
	if v := strings.TrimSpace(m.DashboardUID); v != "" {
		lines = append(lines, "- Дашборд: "+v)
	}
	if v := strings.TrimSpace(m.PromQL); v != "" {
		lines = append(lines, "- PromQL: `"+v+"`")
	}
	if v := strings.TrimSpace(m.DetectorType); v != "" {
		line := "- Детектор: " + v
		if dir := strings.TrimSpace(m.Direction); dir != "" {
			line += ", направление " + dir
		}
		lines = append(lines, line)
	}
	if v := strings.TrimSpace(m.Reason); v != "" {
		lines = append(lines, "- Почему сработало: "+v)
	}
	if m.BaselineAvg != 0 || m.RecentAvg != 0 || m.PeakValue != 0 || !m.PeakTime.IsZero() {
		line := fmt.Sprintf("- Baseline: %g, недавнее: %g, пик: %g", m.BaselineAvg, m.RecentAvg, m.PeakValue)
		if !m.PeakTime.IsZero() && m.PeakTime.Year() > 1971 {
			line += " (" + formatTime(m.PeakTime) + ")"
		}
		lines = append(lines, line)
	}
	if m.ZScore != 0 {
		lines = append(lines, fmt.Sprintf("- Z-score: %g", m.ZScore))
	}
	if m.GrowthPct != 0 {
		lines = append(lines, fmt.Sprintf("- Рост: %g%%", m.GrowthPct))
	}
	if len(m.SeriesLabels) > 0 {
		pairs := make([]string, 0, len(m.SeriesLabels))
		for k, v := range m.SeriesLabels {
			pairs = append(pairs, k+"="+v)
		}
		lines = append(lines, "- Серия: "+strings.Join(pairs, ", "))
	}
	if n := len(m.Points); n > 0 {
		lines = append(lines, fmt.Sprintf("- Точек на графике: %d", n))
	}
	return strings.Join(lines, "\n")
}

func labelsBody(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	lines := make([]string, 0, len(labels))
	for k, v := range labels {
		lines = append(lines, "- "+k+"="+v)
	}
	return strings.Join(lines, "\n")
}

func contextLogsBody(logs []model.LogEntry) string {
	var lines []string
	for _, entry := range logs {
		line := strings.TrimSpace(entry.Line)
		if line == "" {
			continue
		}
		lines = append(lines, "["+formatTime(entry.Timestamp)+"] "+line)
	}
	return strings.Join(lines, "\n")
}

func stepsBody(steps []model.AgentStep) string {
	var blocks []string
	for i, step := range steps {
		tool := strings.TrimSpace(step.Tool)
		if tool == "" {
			tool = "step"
		}
		head := fmt.Sprintf("%d. %s(%s)", i+1, tool, strings.TrimSpace(step.Input))
		if preview := strings.TrimSpace(step.OutputPreview); preview != "" {
			head += "\n" + preview
		}
		blocks = append(blocks, head)
	}
	return strings.Join(blocks, "\n\n")
}

func section(title, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	return "## " + title + "\n\n" + body
}

func formatTime(t time.Time) string {
	if t.IsZero() || t.Year() < 1971 {
		return "—"
	}
	return t.UTC().Format("02.01.2006 15:04:05 UTC")
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	if max < 1 {
		return ""
	}
	return string(runes[:max])
}
