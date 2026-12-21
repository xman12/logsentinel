package model

import "time"

type GrafanaAuthType string

const (
	GrafanaAuthToken GrafanaAuthType = "token"
	GrafanaAuthBasic GrafanaAuthType = "basic"
)

type GrafanaConnection struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	BaseURL     string          `json:"base_url"`
	AuthType    GrafanaAuthType `json:"auth_type"`
	APIToken    string          `json:"api_token,omitempty"`
	HasToken    bool            `json:"has_token"`
	Username    string          `json:"username,omitempty"`
	Password    string          `json:"password,omitempty"`
	HasPassword bool            `json:"has_password"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type TrackerOrgKind string

const (
	TrackerOrg360   TrackerOrgKind = "360"
	TrackerOrgCloud TrackerOrgKind = "cloud"
)

// TrackerConnection is a Yandex Tracker account used to open issues from incidents.
type TrackerConnection struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	OAuthToken string         `json:"oauth_token,omitempty"`
	HasToken   bool           `json:"has_token"`
	OrgID      string         `json:"org_id"`
	OrgKind    TrackerOrgKind `json:"org_kind"`
	Queue      string         `json:"queue"`
	IssueType  string         `json:"issue_type"`
	BaseURL    string         `json:"base_url,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

type TrackerQueue struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type LokiDatasource struct {
	ID        int    `json:"id"`
	UID       string `json:"uid"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	URL       string `json:"url"`
	IsDefault bool   `json:"is_default"`
}

type TraceSearchQuery struct {
	Service         string
	Operation       string
	Tags            string
	LookbackMinutes int
	Limit           int
	ErrorsOnly      bool
}

type TraceSummary struct {
	TraceID       string    `json:"trace_id"`
	RootService   string    `json:"root_service"`
	RootOperation string    `json:"root_operation"`
	StartTime     time.Time `json:"start_time"`
	DurationMs    float64   `json:"duration_ms"`
	SpanCount     int       `json:"span_count"`
	Services      []string  `json:"services"`
	HasError      bool      `json:"has_error"`
	ErrorMessage  string    `json:"error_message,omitempty"`
	ExploreURL    string    `json:"explore_url,omitempty"`
}

type TraceSpan struct {
	SpanID        string            `json:"span_id"`
	ParentSpanID  string            `json:"parent_span_id,omitempty"`
	Service       string            `json:"service"`
	Operation     string            `json:"operation"`
	StartOffsetMs float64           `json:"start_offset_ms"`
	DurationMs    float64           `json:"duration_ms"`
	HasError      bool              `json:"has_error"`
	Depth         int               `json:"depth"`
	Tags          map[string]string `json:"tags,omitempty"`
	Logs          []string          `json:"logs,omitempty"`
}

type TraceDetail struct {
	TraceSummary
	Spans []TraceSpan `json:"spans"`
}

type ProjectLogHits struct {
	ProjectID   string     `json:"project_id"`
	ProjectName string     `json:"project_name"`
	LogQL       string     `json:"logql,omitempty"`
	Entries     []LogEntry `json:"entries"`
	Error       string     `json:"error,omitempty"`
}

type TraceLogLink struct {
	OK            bool                   `json:"ok"`
	TraceIDs      []string               `json:"trace_ids"`
	TraceID       string                 `json:"trace_id,omitempty"`
	SentryTraceID string                 `json:"sentry_trace_id,omitempty"`
	MatchBy       string                 `json:"match_by,omitempty"`
	MatchValue    string                 `json:"match_value,omitempty"`
	Attributes    []CorrelationAttribute `json:"attributes,omitempty"`
	Trace         *TraceDetail           `json:"trace,omitempty"`
	JaegerUID     string                 `json:"jaeger_uid,omitempty"`
	JaegerName    string                 `json:"jaeger_name,omitempty"`
	Projects      []ProjectLogHits       `json:"projects"`
	Error         string                 `json:"error,omitempty"`
}

type CorrelationAttribute struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type LLMProviderType string

const (
	LLMProviderOpenAICompat LLMProviderType = "openai_compat"
	LLMProviderAnthropic    LLMProviderType = "anthropic"
	// LLMProviderCodexCLI uses a local Codex CLI session (ChatGPT device login),
	// not an API key.
	LLMProviderCodexCLI LLMProviderType = "codex_cli"
	// LLMProviderCursorCLI uses a local Cursor CLI session (`agent login`),
	// not an API key.
	LLMProviderCursorCLI LLMProviderType = "cursor_cli"
)

// IsCLI is a profile that signs in through a local agent CLI instead of an API key.
func (t LLMProviderType) IsCLI() bool {
	return t == LLMProviderCodexCLI || t == LLMProviderCursorCLI
}

type LLMProfile struct {
	ID                     string          `json:"id"`
	Name                   string          `json:"name"`
	ProviderType           LLMProviderType `json:"provider_type"`
	IsLocal                bool            `json:"is_local"`
	BaseURL                string          `json:"base_url"`
	Model                  string          `json:"model"`
	APIKey                 string          `json:"api_key,omitempty"`
	HasAPIKey              bool            `json:"has_api_key"`
	UseTools               bool            `json:"use_tools"`
	ScrubPII               bool            `json:"scrub_pii"`
	Temperature            float64         `json:"temperature"`
	MaxTokens              int             `json:"max_tokens"`
	ContextWindow          int             `json:"context_window"`
	EffectiveContextWindow int             `json:"effective_context_window,omitempty"`
	TimeoutSec             int             `json:"timeout_sec"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
}

type Project struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	GrafanaConnectionID string     `json:"grafana_connection_id"`
	LokiDatasourceUID   string     `json:"loki_datasource_uid"`
	LogQLQuery          string     `json:"logql_query"`
	ExcludePatterns     []string   `json:"exclude_patterns"`
	ContextWindowSec    int        `json:"context_window_sec"`
	ContextLines        int        `json:"context_lines"`
	GitLabRepoURL       string     `json:"gitlab_repo_url"`
	GitLabToken         string     `json:"gitlab_token,omitempty"`
	HasGitLabToken      bool       `json:"has_gitlab_token"`
	GitBranch           string     `json:"git_branch"`
	LLMProfileID        string     `json:"llm_profile_id"`
	FixLLMProfileID     string     `json:"fix_llm_profile_id,omitempty"`
	RelatedProjectIDs   []string   `json:"related_project_ids"`
	MCPServerIDs        []string   `json:"mcp_server_ids"`
	PollIntervalSec     int        `json:"poll_interval_sec"`
	LookbackMinutes     int        `json:"lookback_minutes"`
	Enabled             bool       `json:"enabled"`
	LastScanAt          *time.Time `json:"last_scan_at,omitempty"`
	LastScanStatus      string     `json:"last_scan_status"`
	LastScanError       string     `json:"last_scan_error,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type LogEntry struct {
	Timestamp time.Time         `json:"timestamp"`
	Line      string            `json:"line"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type CodeEvidence struct {
	FilePath  string `json:"file_path"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	CommitSHA string `json:"commit_sha,omitempty"`
	Reason    string `json:"reason"`
	GitLabURL string `json:"gitlab_url,omitempty"`
}

type AgentStep struct {
	Tool          string `json:"tool"`
	Input         string `json:"input"`
	OutputPreview string `json:"output_preview"`
}

type IncidentStatus string

const (
	IncidentStatusOpen      IncidentStatus = "open"
	IncidentStatusAnalyzing IncidentStatus = "analyzing"
	IncidentStatusIgnored   IncidentStatus = "ignored"
	IncidentStatusResolved  IncidentStatus = "resolved"
	IncidentStatusError     IncidentStatus = "error"
)

type IncidentSeverity string

const (
	SeverityIgnore   IncidentSeverity = "ignore"
	SeverityLow      IncidentSeverity = "low"
	SeverityMedium   IncidentSeverity = "medium"
	SeverityHigh     IncidentSeverity = "high"
	SeverityCritical IncidentSeverity = "critical"
)

type IncidentSourceType string

const (
	IncidentSourceLog    IncidentSourceType = "log"
	IncidentSourceMetric IncidentSourceType = "metric"
)

type MetricPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

type MetricSeries struct {
	Labels map[string]string `json:"labels"`
	Points []MetricPoint     `json:"points"`
}

type MetricSnapshot struct {
	MonitorID    string            `json:"monitor_id"`
	MonitorName  string            `json:"monitor_name"`
	DashboardUID string            `json:"dashboard_uid,omitempty"`
	PanelTitle   string            `json:"panel_title,omitempty"`
	PromQL       string            `json:"promql"`
	DetectorType string            `json:"detector_type"`
	Reason       string            `json:"reason"`
	Direction    string            `json:"direction"`
	BaselineAvg  float64           `json:"baseline_avg"`
	RecentAvg    float64           `json:"recent_avg"`
	PeakValue    float64           `json:"peak_value"`
	PeakTime     time.Time         `json:"peak_time"`
	ZScore       float64           `json:"z_score,omitempty"`
	GrowthPct    float64           `json:"growth_pct,omitempty"`
	SeriesLabels map[string]string `json:"series_labels,omitempty"`
	Points       []MetricPoint     `json:"points"`
}

type MetricDetectorType string

const (
	DetectorSpike     MetricDetectorType = "spike"
	DetectorThreshold MetricDetectorType = "threshold"
	DetectorTrend     MetricDetectorType = "trend"
)

type MetricMonitor struct {
	ID              string             `json:"id"`
	ProjectID       string             `json:"project_id"`
	ProjectName     string             `json:"project_name,omitempty"`
	Name            string             `json:"name"`
	DashboardUID    string             `json:"dashboard_uid,omitempty"`
	DashboardTitle  string             `json:"dashboard_title,omitempty"`
	PanelID         int                `json:"panel_id,omitempty"`
	DatasourceUID   string             `json:"datasource_uid"`
	PromQLQuery     string             `json:"promql_query"`
	DetectorType    MetricDetectorType `json:"detector_type"`
	ThresholdMin    *float64           `json:"threshold_min,omitempty"`
	ThresholdMax    *float64           `json:"threshold_max,omitempty"`
	Sensitivity     float64            `json:"sensitivity"`
	Direction       string             `json:"direction"` // "both" | "above" | "below"
	LookbackMinutes int                `json:"lookback_minutes"`
	StepSec         int                `json:"step_sec"`
	Enabled         bool               `json:"enabled"`
	LastCheckAt     *time.Time         `json:"last_check_at,omitempty"`
	LastStatus      string             `json:"last_status"`
	LastValue       *float64           `json:"last_value,omitempty"`
	LastError       string             `json:"last_error,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

type DashboardPanelTarget struct {
	RefID   string `json:"ref_id"`
	Expr    string `json:"expr"`
	RawExpr string `json:"raw_expr"`
	Legend  string `json:"legend,omitempty"`
}

type DashboardPanel struct {
	PanelID       int                    `json:"panel_id"`
	Title         string                 `json:"title"`
	Type          string                 `json:"type"`
	DatasourceUID string                 `json:"datasource_uid"`
	Targets       []DashboardPanelTarget `json:"targets"`
}

type DashboardImportResult struct {
	DashboardUID   string            `json:"dashboard_uid"`
	DashboardTitle string            `json:"dashboard_title"`
	Variables      map[string]string `json:"variables"`
	Panels         []DashboardPanel  `json:"panels"`
}

type Incident struct {
	ID                  string             `json:"id"`
	ProjectID           string             `json:"project_id"`
	ProjectName         string             `json:"project_name,omitempty"`
	SourceType          IncidentSourceType `json:"source_type"`
	Fingerprint         string             `json:"fingerprint"`
	Status              IncidentStatus     `json:"status"`
	NeedsAction         bool               `json:"needs_action"`
	Severity            IncidentSeverity   `json:"severity"`
	Category            string             `json:"category"`
	Summary             string             `json:"summary"`
	RootCause           string             `json:"root_cause"`
	RecommendedActions  []string           `json:"recommended_actions"`
	Evidence            []CodeEvidence     `json:"evidence"`
	AgentSteps          []AgentStep        `json:"agent_steps"`
	Confidence          float64            `json:"confidence"`
	RawLog              string             `json:"raw_log"`
	ContextLogs         []LogEntry         `json:"context_logs"`
	MetricData          *MetricSnapshot    `json:"metric_data,omitempty"`
	Labels              map[string]string  `json:"labels"`
	Occurrences         int                `json:"occurrences"`
	FirstSeenAt         time.Time          `json:"first_seen_at"`
	LastSeenAt          time.Time          `json:"last_seen_at"`
	AnalyzedAt          *time.Time         `json:"analyzed_at,omitempty"`
	AnalysisError       string             `json:"analysis_error,omitempty"`
	LLMModelUsed        string             `json:"llm_model_used,omitempty"`
	LLMPromptTokens     int                `json:"llm_prompt_tokens,omitempty"`
	LLMCompletionTokens int                `json:"llm_completion_tokens,omitempty"`
	LLMTotalTokens      int                `json:"llm_total_tokens,omitempty"`
	LLMCalls            int                `json:"llm_calls,omitempty"`
	LLMTokensEstimated  bool               `json:"llm_tokens_estimated,omitempty"`
	TrackerIssueKey     string             `json:"tracker_issue_key,omitempty"`
	TrackerIssueURL     string             `json:"tracker_issue_url,omitempty"`
	FixStatus           string             `json:"fix_status,omitempty"`
	FixBranch           string             `json:"fix_branch,omitempty"`
	FixCommit           string             `json:"fix_commit,omitempty"`
	FixSummary          string             `json:"fix_summary,omitempty"`
	FixError            string             `json:"fix_error,omitempty"`
	FixURL              string             `json:"fix_url,omitempty"`
	CreatedAt           time.Time          `json:"created_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
}

type IncidentFilter struct {
	ProjectID   string
	Status      string
	Statuses    []string // multi-status filter (used by clear/bulk delete)
	Severity    string
	NeedsAction *bool
	Search      string
	// SourceType is "", "log" (everything except chart incidents), or "metric".
	SourceType string
	Limit      int
	Offset     int
}

// ClearIncidentsRequest deletes many incidents by explicit IDs or by filter.
// At least one of IDs / filter fields / ClearAll must be provided.
type ClearIncidentsRequest struct {
	IDs         []string `json:"ids,omitempty"`
	ProjectID   string   `json:"project_id,omitempty"`
	Status      string   `json:"status,omitempty"`
	Statuses    []string `json:"statuses,omitempty"`
	Severity    string   `json:"severity,omitempty"`
	NeedsAction *bool    `json:"needs_action,omitempty"`
	Search      string   `json:"search,omitempty"`
	SourceType  string   `json:"source_type,omitempty"`
	ClearAll    bool     `json:"clear_all,omitempty"`
}

type ClearIncidentsResult struct {
	Deleted int `json:"deleted"`
}

// IncidentFix is the latest attempt to patch the incident on its own git branch.
type IncidentFix struct {
	Status  string
	Branch  string
	Commit  string
	Summary string
	Error   string
	URL     string
}

type IncidentStats struct {
	Total       int `json:"total"`
	Open        int `json:"open"`
	NeedsAction int `json:"needs_action"`
	Critical    int `json:"critical"`
	High        int `json:"high"`
	Ignored     int `json:"ignored"`
	Resolved    int `json:"resolved"`
}

type ScanRun struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	ProjectName  string     `json:"project_name,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	Status       string     `json:"status"`
	LogsFetched  int        `json:"logs_fetched"`
	UniqueErrors int        `json:"unique_errors"`
	NewIncidents int        `json:"new_incidents"`
	ErrorMessage string     `json:"error_message,omitempty"`
}

type LLMUsageEvent struct {
	ID               string    `json:"id"`
	CreatedAt        time.Time `json:"created_at"`
	ProjectID        string    `json:"project_id,omitempty"`
	ProjectName      string    `json:"project_name,omitempty"`
	IncidentID       string    `json:"incident_id,omitempty"`
	LLMProfileID     string    `json:"llm_profile_id,omitempty"`
	LLMProfileName   string    `json:"llm_profile_name,omitempty"`
	Model            string    `json:"model"`
	ProviderType     string    `json:"provider_type,omitempty"`
	IsLocal          bool      `json:"is_local"`
	Purpose          string    `json:"purpose"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	Calls            int       `json:"calls"`
	Estimated        bool      `json:"estimated"`
}

type LLMUsageFilter struct {
	ProjectID string
	From      time.Time
	To        time.Time
	Limit     int
}

type LLMUsageBucket struct {
	Key              string `json:"key"`
	Label            string `json:"label,omitempty"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	Calls            int64  `json:"calls"`
	Events           int64  `json:"events"`
	EstimatedEvents  int64  `json:"estimated_events"`
}

type LLMUsageStats struct {
	From             time.Time        `json:"from"`
	To               time.Time        `json:"to"`
	PromptTokens     int64            `json:"prompt_tokens"`
	CompletionTokens int64            `json:"completion_tokens"`
	TotalTokens      int64            `json:"total_tokens"`
	Calls            int64            `json:"calls"`
	Events           int64            `json:"events"`
	EstimatedEvents  int64            `json:"estimated_events"`
	ByDay            []LLMUsageBucket `json:"by_day"`
	ByProject        []LLMUsageBucket `json:"by_project"`
	ByModel          []LLMUsageBucket `json:"by_model"`
	ByPurpose        []LLMUsageBucket `json:"by_purpose"`
	Recent           []LLMUsageEvent  `json:"recent"`
}

type MCPTransportType string

const (
	MCPTransportHTTP  MCPTransportType = "http"
	MCPTransportStdio MCPTransportType = "stdio"
)

type MCPToolPolicy string

const (
	MCPToolPolicyAllExceptDisabled MCPToolPolicy = "all_except_disabled"
	MCPToolPolicyAllowlist         MCPToolPolicy = "allowlist"
)

type MCPToolInfo struct {
	Name            string         `json:"name"`
	Description     string         `json:"description,omitempty"`
	InputSchema     map[string]any `json:"input_schema,omitempty"`
	ReadOnlyHint    *bool          `json:"read_only_hint,omitempty"`
	DestructiveHint *bool          `json:"destructive_hint,omitempty"`
}

type MCPServer struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	Transport     MCPTransportType  `json:"transport"`
	URL           string            `json:"url,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	HeaderKeys    []string          `json:"header_keys,omitempty"`
	HasHeaders    bool              `json:"has_headers"`
	Command       string            `json:"command,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	EnvKeys       []string          `json:"env_keys,omitempty"`
	HasEnv        bool              `json:"has_env"`
	ToolPolicy    MCPToolPolicy     `json:"tool_policy"`
	AllowedTools  []string          `json:"allowed_tools"`
	DisabledTools []string          `json:"disabled_tools"`
	CachedTools   []MCPToolInfo     `json:"cached_tools"`
	TimeoutSec    int               `json:"timeout_sec"`
	Enabled       bool              `json:"enabled"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type ChatSession struct {
	ID              string      `json:"id"`
	Title           string      `json:"title"`
	ProjectID       string      `json:"project_id"`
	ProjectName     string      `json:"project_name,omitempty"`
	ExtraProjectIDs []string    `json:"extra_project_ids"`
	LLMProfileID    string      `json:"llm_profile_id"`
	LLMProfileName  string      `json:"llm_profile_name,omitempty"`
	Status          string      `json:"status"`
	StatusText      string      `json:"status_text,omitempty"`
	LiveSteps       []AgentStep `json:"live_steps"`
	LastError       string      `json:"last_error,omitempty"`
	MessageCount    int         `json:"message_count"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

type ChatMessage struct {
	ID               string      `json:"id"`
	SessionID        string      `json:"session_id"`
	Role             string      `json:"role"`
	Content          string      `json:"content"`
	Steps            []AgentStep `json:"steps"`
	ModelUsed        string      `json:"model_used,omitempty"`
	PromptTokens     int         `json:"prompt_tokens,omitempty"`
	CompletionTokens int         `json:"completion_tokens,omitempty"`
	TotalTokens      int         `json:"total_tokens,omitempty"`
	Calls            int         `json:"calls,omitempty"`
	TokensEstimated  bool        `json:"tokens_estimated,omitempty"`
	Error            string      `json:"error,omitempty"`
	CreatedAt        time.Time   `json:"created_at"`
}

type ChatSessionDetail struct {
	ChatSession
	Messages []ChatMessage `json:"messages"`
}
