package investigator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"logsentinel/internal/grafana"
	"logsentinel/internal/llm"
	"logsentinel/internal/logql"
	"logsentinel/internal/mcp"
	"logsentinel/internal/model"
	"logsentinel/internal/repo"
	"logsentinel/internal/scrubber"
	"logsentinel/internal/storage"
)

const maxToolOutputChars = 16000

type projectScope struct {
	Project model.Project
	Repo    *repo.Handle
	Grafana *grafana.Client
}

type mcpToolBinding struct {
	ExposedName string
	ServerName  string
	ToolName    string
	Client      *mcp.Client
	Schema      map[string]any
	Description string
}

// Toolkit aggregates code repos, Grafana observability (Loki/Jaeger/Prometheus),
// and connected product MCP servers for a single investigation turn.
type Toolkit struct {
	primary    *projectScope
	projects   []*projectScope
	byName     map[string]*projectScope
	mcpClients []*mcp.Client
	mcpTools   map[string]mcpToolBinding
	mcpOrder   []string
	mcpMeta    []MCPServerSummary
	Warnings   []string
	scrubPII   bool

	mu     sync.Mutex
	steps  []model.AgentStep
	onStep func([]model.AgentStep, string)
}

type MCPServerSummary struct {
	Name        string
	Description string
	ToolNames   []string
}

func BuildToolkit(
	ctx context.Context,
	store *storage.Store,
	repos *repo.Manager,
	primaryProjectID string,
	extraProjectIDs []string,
	scrubPII bool,
	onStep func([]model.AgentStep, string),
) (*Toolkit, error) {
	primary, err := store.GetProject(ctx, primaryProjectID, true)
	if err != nil {
		return nil, fmt.Errorf("load primary project: %w", err)
	}

	tk := &Toolkit{
		byName:   make(map[string]*projectScope),
		mcpTools: make(map[string]mcpToolBinding),
		scrubPII: scrubPII,
		onStep:   onStep,
	}

	// Collect unique project IDs: primary + related + extra.
	orderedIDs := []string{primary.ID}
	seenProj := map[string]bool{primary.ID: true}
	for _, id := range append(append([]string{}, primary.RelatedProjectIDs...), extraProjectIDs...) {
		id = strings.TrimSpace(id)
		if id == "" || seenProj[id] {
			continue
		}
		seenProj[id] = true
		orderedIDs = append(orderedIDs, id)
	}

	grafanaClients := make(map[string]*grafana.Client)
	mcpIDs := make([]string, 0)
	seenMCP := map[string]bool{}

	for i, pid := range orderedIDs {
		var p model.Project
		if i == 0 {
			p = primary
		} else {
			loaded, err := store.GetProject(ctx, pid, true)
			if err != nil {
				tk.Warnings = append(tk.Warnings, fmt.Sprintf("связанный проект %s не найден", pid))
				continue
			}
			p = loaded
		}

		ps := &projectScope{Project: p}

		// Sync or open repo handle (non-fatal).
		if strings.TrimSpace(p.GitLabRepoURL) != "" && repos != nil {
			syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if _, err := repos.Sync(syncCtx, p.ID, p.GitLabRepoURL, p.GitLabToken, p.GitBranch); err != nil {
				tk.Warnings = append(tk.Warnings, fmt.Sprintf("репозиторий проекта %q недоступен: %v", p.Name, err))
			} else {
				ps.Repo = repos.OpenHandle(p.ID, p.GitLabRepoURL, p.GitBranch)
			}
			cancel()
		}

		// Grafana client (cached per connection ID).
		if strings.TrimSpace(p.GrafanaConnectionID) != "" {
			if gc, ok := grafanaClients[p.GrafanaConnectionID]; ok {
				ps.Grafana = gc
			} else if conn, err := store.GetGrafanaConnection(ctx, p.GrafanaConnectionID, true); err == nil {
				gc = grafana.NewClientFromConnection(conn)
				grafanaClients[p.GrafanaConnectionID] = gc
				ps.Grafana = gc
			} else {
				tk.Warnings = append(tk.Warnings, fmt.Sprintf("Grafana проекта %q недоступна: %v", p.Name, err))
			}
		}

		tk.projects = append(tk.projects, ps)
		tk.byName[strings.ToLower(strings.TrimSpace(p.Name))] = ps
		tk.byName[p.ID] = ps
		if i == 0 {
			tk.primary = ps
		}

		for _, mid := range p.MCPServerIDs {
			mid = strings.TrimSpace(mid)
			if mid != "" && !seenMCP[mid] {
				seenMCP[mid] = true
				mcpIDs = append(mcpIDs, mid)
			}
		}
	}

	// Connect to all enabled MCP servers bound to projects in scope.
	usedNames := map[string]bool{}
	for _, mid := range mcpIDs {
		srv, err := store.GetMCPServer(ctx, mid, true)
		if err != nil {
			tk.Warnings = append(tk.Warnings, fmt.Sprintf("MCP-сервер %s не найден", mid))
			continue
		}
		if !srv.Enabled {
			continue
		}
		client, err := mcp.Connect(ctx, srv)
		if err != nil {
			tk.Warnings = append(tk.Warnings, fmt.Sprintf("MCP %q недоступен: %v", srv.Name, err))
			continue
		}
		tools, err := client.ListTools(ctx)
		if err != nil {
			_ = client.Close()
			tk.Warnings = append(tk.Warnings, fmt.Sprintf("MCP %q: не удалось получить список инструментов: %v", srv.Name, err))
			continue
		}
		allowed := mcp.FilterTools(srv, tools)
		tk.mcpClients = append(tk.mcpClients, client)

		summary := MCPServerSummary{
			Name:        srv.Name,
			Description: srv.Description,
		}
		serverSlug := sanitizeToolSegment(srv.Name)
		for _, tool := range allowed {
			exposed := makeUniqueToolName("mcp", serverSlug, tool.Name, usedNames)
			desc := strings.TrimSpace(tool.Description)
			if desc == "" {
				desc = fmt.Sprintf("Tool %s from MCP server %s", tool.Name, srv.Name)
			}
			desc = fmt.Sprintf("[MCP: %s] %s", srv.Name, desc)
			tk.mcpTools[exposed] = mcpToolBinding{
				ExposedName: exposed,
				ServerName:  srv.Name,
				ToolName:    tool.Name,
				Client:      client,
				Schema:      tool.InputSchema,
				Description: desc,
			}
			tk.mcpOrder = append(tk.mcpOrder, exposed)
			summary.ToolNames = append(summary.ToolNames, exposed)
		}
		tk.mcpMeta = append(tk.mcpMeta, summary)
	}

	return tk, nil
}

func (tk *Toolkit) Close() {
	for _, c := range tk.mcpClients {
		_ = c.Close()
	}
}

func (tk *Toolkit) PrimaryRepoDir() string {
	if tk.primary != nil && tk.primary.Repo != nil {
		return tk.primary.Repo.Dir
	}
	for _, p := range tk.projects {
		if p.Repo != nil {
			return p.Repo.Dir
		}
	}
	return ""
}

func (tk *Toolkit) Steps() []model.AgentStep {
	tk.mu.Lock()
	defer tk.mu.Unlock()
	cp := make([]model.AgentStep, len(tk.steps))
	copy(cp, tk.steps)
	return cp
}

func (tk *Toolkit) recordStep(tool, input, output, statusText string) {
	step := model.AgentStep{
		Tool:          tool,
		Input:         clipRunes(strings.TrimSpace(input), 300),
		OutputPreview: clipRunes(strings.TrimSpace(output), 500),
	}
	tk.mu.Lock()
	tk.steps = append(tk.steps, step)
	cp := make([]model.AgentStep, len(tk.steps))
	copy(cp, tk.steps)
	cb := tk.onStep
	tk.mu.Unlock()
	if cb != nil {
		cb(cp, statusText)
	}
}

func (tk *Toolkit) hasAnyRepo() bool {
	for _, p := range tk.projects {
		if p.Repo != nil {
			return true
		}
	}
	return false
}

func (tk *Toolkit) hasAnyGrafana() bool {
	for _, p := range tk.projects {
		if p.Grafana != nil {
			return true
		}
	}
	return false
}

// Definitions returns all tool definitions exposed to the LLM (or MCP bridge).
func (tk *Toolkit) Definitions() []llm.ToolDefinition {
	defs := make([]llm.ToolDefinition, 0, 10+len(tk.mcpOrder))

	projectNames := make([]string, 0, len(tk.projects))
	for _, p := range tk.projects {
		projectNames = append(projectNames, p.Project.Name)
	}
	projHint := fmt.Sprintf("Optional project name (available: %s; defaults to %q)", strings.Join(projectNames, ", "), tk.primary.Project.Name)

	defs = append(defs, llm.ToolDefinition{
		Name:        "list_scope",
		Description: "List all projects, repositories, observability connections, and product MCP servers available in this investigation session.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	})

	if tk.hasAnyRepo() {
		defs = append(defs,
			llm.ToolDefinition{
				Name:        "search_code",
				Description: "Search for a literal string (symbol, endpoint, SQL query, error message, constant) across source code files.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":       map[string]any{"type": "string", "description": "Literal text or symbol to search for"},
						"project":     map[string]any{"type": "string", "description": projHint},
						"path_filter": map[string]any{"type": "string", "description": "Optional subdirectory or file path prefix"},
					},
					"required": []string{"query"},
				},
			},
			llm.ToolDefinition{
				Name:        "read_file",
				Description: "Read lines from a source file with line numbers (max 250 lines per call).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"file_path":  map[string]any{"type": "string", "description": "Relative path to the file inside the repository"},
						"project":    map[string]any{"type": "string", "description": projHint},
						"start_line": map[string]any{"type": "integer", "description": "1-based start line (default 1)"},
						"end_line":   map[string]any{"type": "integer", "description": "1-based end line (default start_line + 140)"},
					},
					"required": []string{"file_path"},
				},
			},
			llm.ToolDefinition{
				Name:        "list_files",
				Description: "List tracked files in a project repository, optionally filtered by directory prefix.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project": map[string]any{"type": "string", "description": projHint},
						"prefix":  map[string]any{"type": "string", "description": "Optional directory prefix, e.g. 'internal/' or 'src/'"},
					},
				},
			},
			llm.ToolDefinition{
				Name:        "git_log",
				Description: "Show recent git commits for a project repository or specific file.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project":   map[string]any{"type": "string", "description": projHint},
						"file_path": map[string]any{"type": "string", "description": "Optional relative file path"},
						"limit":     map[string]any{"type": "integer", "description": "Max commits to return (default 10)"},
					},
				},
			},
		)
	}

	if tk.hasAnyGrafana() {
		defs = append(defs,
			llm.ToolDefinition{
				Name:        "search_logs",
				Description: "Search Grafana Loki logs for a project by substring or regex (e.g. user_id, order_id, trace_id, endpoint, error) within a time window.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project":          map[string]any{"type": "string", "description": projHint},
						"query":            map[string]any{"type": "string", "description": "Text or regex to search for in log lines (optional if from/to or channel provided)"},
						"mode":             map[string]any{"type": "string", "enum": []string{"contains", "regex"}, "description": "Match mode: contains (default) or regex"},
						"case_insensitive": map[string]any{"type": "boolean", "description": "Case-insensitive search (default true)"},
						"channel":          map[string]any{"type": "string", "description": "Optional log channel filter"},
						"lookback_minutes": map[string]any{"type": "integer", "description": "Lookback window in minutes (default 180, max 10080 = 7 days)"},
						"from":             map[string]any{"type": "string", "description": "Optional RFC3339 start timestamp (overrides lookback_minutes)"},
						"to":               map[string]any{"type": "string", "description": "Optional RFC3339 end timestamp (defaults to now)"},
						"limit":            map[string]any{"type": "integer", "description": "Max log lines to return (default 50, max 200)"},
					},
				},
			},
			llm.ToolDefinition{
				Name:        "search_traces",
				Description: "Search Jaeger distributed traces via Grafana by service, operation, tags (e.g. user_id=123), or errors.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project":          map[string]any{"type": "string", "description": projHint},
						"service":          map[string]any{"type": "string", "description": "Jaeger service name (leave empty to list available services)"},
						"operation":        map[string]any{"type": "string", "description": "Optional operation/span name"},
						"tags":             map[string]any{"type": "string", "description": "Optional space-separated tags like 'http.status_code=500 user_id=42'"},
						"errors_only":      map[string]any{"type": "boolean", "description": "Only return traces with errors"},
						"lookback_minutes": map[string]any{"type": "integer", "description": "Lookback minutes (default 180)"},
						"limit":            map[string]any{"type": "integer", "description": "Max traces (default 15)"},
					},
				},
			},
			llm.ToolDefinition{
				Name:        "get_trace",
				Description: "Fetch full span tree, tags, durations, and error logs for a specific Jaeger trace_id.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"trace_id": map[string]any{"type": "string", "description": "Jaeger trace ID"},
						"project":  map[string]any{"type": "string", "description": projHint},
					},
					"required": []string{"trace_id"},
				},
			},
			llm.ToolDefinition{
				Name:        "query_metrics",
				Description: "Run a PromQL range query against Grafana's Prometheus/VictoriaMetrics datasource and get series statistics.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"promql":           map[string]any{"type": "string", "description": "PromQL expression"},
						"project":          map[string]any{"type": "string", "description": projHint},
						"lookback_minutes": map[string]any{"type": "integer", "description": "Lookback window in minutes (default 60)"},
						"step_sec":         map[string]any{"type": "integer", "description": "Step in seconds (default 60)"},
					},
					"required": []string{"promql"},
				},
			},
		)
	}

	for _, name := range tk.mcpOrder {
		b := tk.mcpTools[name]
		defs = append(defs, llm.ToolDefinition{
			Name:        b.ExposedName,
			Description: b.Description,
			Parameters:  b.Schema,
		})
	}

	return defs
}

// Execute dispatches a tool call by name and records an investigation step.
func (tk *Toolkit) Execute(ctx context.Context, name string, rawArgs json.RawMessage) (string, error) {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}

	var out string
	var err error
	statusLabel := "Выполняю инструмент " + name

	switch name {
	case "list_scope":
		statusLabel = "Изучаю доступные проекты, логи и MCP"
		out = tk.execListScope()
	case "search_code":
		statusLabel = "Ищу в исходном коде"
		out, err = tk.execSearchCode(ctx, rawArgs)
	case "read_file":
		statusLabel = "Читаю файл проекта"
		out, err = tk.execReadFile(rawArgs)
	case "list_files":
		statusLabel = "Просматриваю файлы репозитория"
		out, err = tk.execListFiles(ctx, rawArgs)
	case "git_log":
		statusLabel = "Смотрю историю коммитов"
		out, err = tk.execGitLog(ctx, rawArgs)
	case "search_logs":
		statusLabel = "Ищу логи в Grafana Loki"
		out, err = tk.execSearchLogs(ctx, rawArgs)
	case "search_traces":
		statusLabel = "Ищу трейсы в Jaeger"
		out, err = tk.execSearchTraces(ctx, rawArgs)
	case "get_trace":
		statusLabel = "Загружаю трейс Jaeger"
		out, err = tk.execGetTrace(ctx, rawArgs)
	case "query_metrics":
		statusLabel = "Запрашиваю метрики Prometheus"
		out, err = tk.execQueryMetrics(ctx, rawArgs)
	default:
		if binding, ok := tk.mcpTools[name]; ok {
			statusLabel = fmt.Sprintf("Запрашиваю MCP «%s»: %s", binding.ServerName, binding.ToolName)
			out, err = tk.execMCPTool(ctx, binding, rawArgs)
			displayName := fmt.Sprintf("mcp:%s/%s", binding.ServerName, binding.ToolName)
			preview := out
			if err != nil {
				preview = "error: " + err.Error()
			}
			tk.recordStep(displayName, string(rawArgs), preview, statusLabel)
			if err != nil {
				return "", err
			}
			return clipRunes(out, maxToolOutputChars), nil
		}
		return "", fmt.Errorf("unknown tool: %s", name)
	}

	preview := out
	if err != nil {
		preview = "error: " + err.Error()
	}
	tk.recordStep(name, string(rawArgs), preview, statusLabel)
	if err != nil {
		return "", err
	}
	return clipRunes(out, maxToolOutputChars), nil
}

func (tk *Toolkit) resolveProject(name string) (*projectScope, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return tk.primary, nil
	}
	if p, ok := tk.byName[strings.ToLower(name)]; ok {
		return p, nil
	}
	if p, ok := tk.byName[name]; ok {
		return p, nil
	}
	avail := make([]string, 0, len(tk.projects))
	for _, p := range tk.projects {
		avail = append(avail, p.Project.Name)
	}
	return nil, fmt.Errorf("project %q not in scope (available: %s)", name, strings.Join(avail, ", "))
}

func (tk *Toolkit) execListScope() string {
	var b strings.Builder
	b.WriteString("Projects in investigation scope:\n")
	for i, ps := range tk.projects {
		tag := "related"
		if i == 0 {
			tag = "primary"
		}
		b.WriteString(fmt.Sprintf("- %s (%s): repo=%v, loki=%v, logql=%q\n",
			ps.Project.Name, tag, ps.Repo != nil, ps.Grafana != nil && ps.Project.LokiDatasourceUID != "", ps.Project.LogQLQuery))
	}
	if len(tk.mcpMeta) > 0 {
		b.WriteString("\nConnected product MCP servers:\n")
		for _, m := range tk.mcpMeta {
			b.WriteString(fmt.Sprintf("- %s", m.Name))
			if m.Description != "" {
				b.WriteString(" — " + m.Description)
			}
			b.WriteString(fmt.Sprintf(" (tools: %s)\n", strings.Join(m.ToolNames, ", ")))
		}
	} else {
		b.WriteString("\nConnected product MCP servers: none\n")
	}
	if len(tk.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range tk.Warnings {
			b.WriteString("- " + w + "\n")
		}
	}
	return b.String()
}

func (tk *Toolkit) execSearchCode(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		Query      string `json:"query"`
		Project    string `json:"project"`
		PathFilter string `json:"path_filter"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Repo == nil {
		return "", fmt.Errorf("project %q has no repository configured", ps.Project.Name)
	}
	return ps.Repo.SearchCode(ctx, args.Query, args.PathFilter, 60)
}

func (tk *Toolkit) execReadFile(rawArgs json.RawMessage) (string, error) {
	var args struct {
		FilePath  string `json:"file_path"`
		Project   string `json:"project"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Repo == nil {
		return "", fmt.Errorf("project %q has no repository configured", ps.Project.Name)
	}
	return ps.Repo.ReadFile(args.FilePath, args.StartLine, args.EndLine)
}

func (tk *Toolkit) execListFiles(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		Project string `json:"project"`
		Prefix  string `json:"prefix"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Repo == nil {
		return "", fmt.Errorf("project %q has no repository configured", ps.Project.Name)
	}
	return ps.Repo.ListFiles(ctx, args.Prefix, 150)
}

func (tk *Toolkit) execGitLog(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		Project  string `json:"project"`
		FilePath string `json:"file_path"`
		Limit    int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Repo == nil {
		return "", fmt.Errorf("project %q has no repository configured", ps.Project.Name)
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	return ps.Repo.GitLog(ctx, args.FilePath, args.Limit)
}

func (tk *Toolkit) execSearchLogs(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		Project         string `json:"project"`
		Query           string `json:"query"`
		Mode            string `json:"mode"`
		CaseInsensitive *bool  `json:"case_insensitive"`
		Channel         string `json:"channel"`
		LookbackMinutes int    `json:"lookback_minutes"`
		From            string `json:"from"`
		To              string `json:"to"`
		Limit           int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Grafana == nil || strings.TrimSpace(ps.Project.LokiDatasourceUID) == "" {
		return "", fmt.Errorf("project %q has no Grafana/Loki datasource configured", ps.Project.Name)
	}

	caseInsensitive := true
	if args.CaseInsensitive != nil {
		caseInsensitive = *args.CaseInsensitive
	}
	if args.Mode == "" {
		args.Mode = "contains"
	}
	if args.Limit <= 0 {
		args.Limit = 50
	}
	if args.Limit > 200 {
		args.Limit = 200
	}

	var expr string
	if strings.TrimSpace(args.Query) == "" && strings.TrimSpace(args.Channel) == "" {
		expr, err = logql.StreamSelector(ps.Project.LogQLQuery)
		if err != nil {
			return "", err
		}
	} else {
		expr, err = logql.BuildSearchFiltered(ps.Project.LogQLQuery, args.Query, args.Mode, caseInsensitive, args.Channel)
		if err != nil {
			return "", err
		}
	}

	end := time.Now().UTC()
	if strings.TrimSpace(args.To) != "" {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(args.To)); err == nil {
			end = parsed.UTC()
		}
	}
	var start time.Time
	if strings.TrimSpace(args.From) != "" {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(args.From)); err == nil {
			start = parsed.UTC()
		}
	}
	if start.IsZero() {
		lb := args.LookbackMinutes
		if lb <= 0 {
			lb = 180
		}
		if lb > 10080 {
			lb = 10080
		}
		start = end.Add(-time.Duration(lb) * time.Minute)
	}

	entries, err := ps.Grafana.QueryRange(ctx, ps.Project.LokiDatasourceUID, expr, start, end, args.Limit)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return fmt.Sprintf("No log lines found in project %q for LogQL `%s` between %s and %s.",
			ps.Project.Name, expr, start.Format(time.RFC3339), end.Format(time.RFC3339)), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d log lines in project %q (LogQL: %s, window: %s .. %s):\n",
		len(entries), ps.Project.Name, expr, start.Format(time.RFC3339), end.Format(time.RFC3339)))
	for _, e := range entries {
		line := e.Line
		if tk.scrubPII {
			line = scrubber.Scrub(line)
		}
		b.WriteString(fmt.Sprintf("[%s] %s\n", e.Timestamp.UTC().Format(time.RFC3339), line))
	}
	return b.String(), nil
}

func (tk *Toolkit) execSearchTraces(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		Project         string `json:"project"`
		Service         string `json:"service"`
		Operation       string `json:"operation"`
		Tags            string `json:"tags"`
		ErrorsOnly      bool   `json:"errors_only"`
		LookbackMinutes int    `json:"lookback_minutes"`
		Limit           int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Grafana == nil {
		return "", fmt.Errorf("project %q has no Grafana connection", ps.Project.Name)
	}
	dsList, err := ps.Grafana.ListJaegerDatasources(ctx)
	if err != nil {
		return "", err
	}
	if len(dsList) == 0 {
		return "No Jaeger datasource found in Grafana.", nil
	}
	uid := dsList[0].UID
	if strings.TrimSpace(args.Service) == "" {
		services, err := ps.Grafana.ListJaegerServices(ctx, uid)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Available Jaeger services (%s): %s. Call search_traces again with a service name.",
			dsList[0].Name, strings.Join(services, ", ")), nil
	}
	if args.LookbackMinutes <= 0 {
		args.LookbackMinutes = 180
	}
	if args.Limit <= 0 {
		args.Limit = 15
	}
	traces, err := ps.Grafana.SearchJaegerTraces(ctx, uid, model.TraceSearchQuery{
		Service:         args.Service,
		Operation:       args.Operation,
		Tags:            args.Tags,
		ErrorsOnly:      args.ErrorsOnly,
		LookbackMinutes: args.LookbackMinutes,
		Limit:           args.Limit,
	})
	if err != nil {
		return "", err
	}
	if len(traces) == 0 {
		return fmt.Sprintf("No Jaeger traces found for service=%q (tags=%q, lookback=%dm).", args.Service, args.Tags, args.LookbackMinutes), nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d Jaeger traces:\n", len(traces)))
	for _, tr := range traces {
		errTag := ""
		if tr.HasError {
			errTag = " [ERROR]"
			if tr.ErrorMessage != "" {
				errTag += " " + tr.ErrorMessage
			}
		}
		b.WriteString(fmt.Sprintf("- trace_id=%s | %s %s | %.1fms | spans=%d | %s%s\n",
			tr.TraceID, tr.RootService, tr.RootOperation, tr.DurationMs, tr.SpanCount, tr.StartTime.UTC().Format(time.RFC3339), errTag))
	}
	return b.String(), nil
}

func (tk *Toolkit) execGetTrace(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		TraceID string `json:"trace_id"`
		Project string `json:"project"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	traceID := strings.TrimSpace(args.TraceID)
	if traceID == "" {
		return "", fmt.Errorf("trace_id is required")
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Grafana == nil {
		return "", fmt.Errorf("project %q has no Grafana connection", ps.Project.Name)
	}
	dsList, err := ps.Grafana.ListJaegerDatasources(ctx)
	if err != nil {
		return "", err
	}
	if len(dsList) == 0 {
		return "No Jaeger datasource found in Grafana.", nil
	}
	var detail model.TraceDetail
	var lastErr error
	for _, ds := range dsList {
		d, err := ps.Grafana.GetJaegerTrace(ctx, ds.UID, traceID)
		if err == nil {
			detail = d
			lastErr = nil
			break
		}
		lastErr = err
	}
	if lastErr != nil {
		return "", lastErr
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Trace %s: root=%s/%s duration=%.1fms spans=%d error=%v\n",
		detail.TraceID, detail.RootService, detail.RootOperation, detail.DurationMs, detail.SpanCount, detail.HasError))
	maxSpans := 80
	for i, sp := range detail.Spans {
		if i >= maxSpans {
			b.WriteString(fmt.Sprintf("... (%d more spans truncated)\n", len(detail.Spans)-maxSpans))
			break
		}
		indent := strings.Repeat("  ", min(sp.Depth, 8))
		errMark := ""
		if sp.HasError {
			errMark = " [ERROR]"
		}
		b.WriteString(fmt.Sprintf("%s- %s :: %s (+%.1fms, dur=%.1fms)%s\n",
			indent, sp.Service, sp.Operation, sp.StartOffsetMs, sp.DurationMs, errMark))
		if len(sp.Tags) > 0 {
			pairs := make([]string, 0, len(sp.Tags))
			for k, v := range sp.Tags {
				if tk.scrubPII {
					v = scrubber.Scrub(v)
				}
				pairs = append(pairs, fmt.Sprintf("%s=%s", k, clipRunes(v, 120)))
			}
			b.WriteString(fmt.Sprintf("%s  tags: %s\n", indent, strings.Join(pairs, ", ")))
		}
		for _, lg := range sp.Logs {
			if tk.scrubPII {
				lg = scrubber.Scrub(lg)
			}
			b.WriteString(fmt.Sprintf("%s  log: %s\n", indent, clipRunes(lg, 300)))
		}
	}
	return b.String(), nil
}

func (tk *Toolkit) execQueryMetrics(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args struct {
		PromQL          string `json:"promql"`
		Project         string `json:"project"`
		LookbackMinutes int    `json:"lookback_minutes"`
		StepSec         int    `json:"step_sec"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.PromQL) == "" {
		return "", fmt.Errorf("promql is required")
	}
	ps, err := tk.resolveProject(args.Project)
	if err != nil {
		return "", err
	}
	if ps.Grafana == nil {
		return "", fmt.Errorf("project %q has no Grafana connection", ps.Project.Name)
	}
	dsList, err := ps.Grafana.ListMetricDatasources(ctx)
	if err != nil {
		return "", err
	}
	if len(dsList) == 0 {
		return "No Prometheus/metric datasource found in Grafana.", nil
	}
	lb := args.LookbackMinutes
	if lb <= 0 {
		lb = 60
	}
	if lb > 10080 {
		lb = 10080
	}
	step := args.StepSec
	if step <= 0 {
		step = 60
	}
	end := time.Now().UTC()
	start := end.Add(-time.Duration(lb) * time.Minute)
	series, err := ps.Grafana.QueryPrometheusRange(ctx, dsList[0].UID, args.PromQL, start, end, step)
	if err != nil {
		return "", err
	}
	if len(series) == 0 {
		return fmt.Sprintf("No metric series returned for PromQL `%s` over last %d min.", args.PromQL, lb), nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("PromQL `%s` (%d series, last %d min):\n", args.PromQL, len(series), lb))
	for i, s := range series {
		if i >= 20 {
			b.WriteString(fmt.Sprintf("... (%d more series truncated)\n", len(series)-20))
			break
		}
		minV, maxV, sum := math.Inf(1), math.Inf(-1), 0.0
		for _, pt := range s.Points {
			if pt.Value < minV {
				minV = pt.Value
			}
			if pt.Value > maxV {
				maxV = pt.Value
			}
			sum += pt.Value
		}
		avg := sum / float64(len(s.Points))
		last := s.Points[len(s.Points)-1]
		labelsRaw, _ := json.Marshal(s.Labels)
		b.WriteString(fmt.Sprintf("- %s: points=%d, min=%.4g, avg=%.4g, max=%.4g, latest=%.4g (at %s)\n",
			string(labelsRaw), len(s.Points), minV, avg, maxV, last.Value, last.Timestamp.Format(time.RFC3339)))
	}
	return b.String(), nil
}

func (tk *Toolkit) execMCPTool(ctx context.Context, binding mcpToolBinding, rawArgs json.RawMessage) (string, error) {
	var args map[string]any
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		args = map[string]any{}
	}
	text, isErr, err := binding.Client.CallTool(ctx, binding.ToolName, args)
	if err != nil {
		return "", err
	}
	if tk.scrubPII {
		text = scrubber.Scrub(text)
	}
	if isErr {
		return "MCP tool returned error:\n" + text, nil
	}
	return text, nil
}

var nonIdentRE = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func sanitizeToolSegment(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = nonIdentRE.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_-")
	if s == "" {
		return "srv"
	}
	if len(s) > 18 {
		s = s[:18]
	}
	return s
}

func makeUniqueToolName(prefix, serverSlug, toolName string, used map[string]bool) string {
	cleanTool := nonIdentRE.ReplaceAllString(strings.TrimSpace(toolName), "_")
	cleanTool = strings.Trim(cleanTool, "_-")
	if cleanTool == "" {
		cleanTool = "tool"
	}
	base := fmt.Sprintf("%s__%s__%s", prefix, serverSlug, cleanTool)
	if len(base) > 60 {
		base = base[:60]
	}
	cand := base
	for i := 2; used[cand]; i++ {
		suffix := fmt.Sprintf("_%d", i)
		if len(base)+len(suffix) > 64 {
			cand = base[:64-len(suffix)] + suffix
		} else {
			cand = base + suffix
		}
	}
	used[cand] = true
	return cand
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
