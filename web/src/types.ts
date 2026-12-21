export type GrafanaAuthType = 'token' | 'basic';

export type TrackerOrgKind = '360' | 'cloud';

export interface TrackerConnection {
  id: string;
  name: string;
  oauth_token?: string;
  has_token: boolean;
  org_id: string;
  org_kind: TrackerOrgKind;
  queue: string;
  issue_type: string;
  base_url?: string;
  created_at: string;
  updated_at: string;
}

export interface TrackerQueue {
  key: string;
  name: string;
}

export interface GrafanaConnection {
  id: string;
  name: string;
  base_url: string;
  auth_type: GrafanaAuthType;
  api_token?: string;
  has_token: boolean;
  username?: string;
  password?: string;
  has_password: boolean;
  created_at: string;
  updated_at: string;
}

export interface LokiDatasource {
  id: number;
  uid: string;
  name: string;
  type: string;
  url: string;
  is_default: boolean;
}

export interface TraceSummary {
  trace_id: string;
  root_service: string;
  root_operation: string;
  start_time: string;
  duration_ms: number;
  span_count: number;
  services: string[];
  has_error: boolean;
  error_message?: string;
  explore_url?: string;
}

export interface TraceSpan {
  span_id: string;
  parent_span_id?: string;
  service: string;
  operation: string;
  start_offset_ms: number;
  duration_ms: number;
  has_error: boolean;
  depth: number;
  tags?: Record<string, string>;
  logs?: string[];
}

export interface TraceDetail extends TraceSummary {
  spans: TraceSpan[];
}

export interface TraceSearchResult {
  ok: boolean;
  traces?: TraceSummary[];
  trace?: TraceDetail;
  error?: string;
}

export interface ProjectLogHits {
  project_id: string;
  project_name: string;
  logql?: string;
  entries: LogEntry[];
  error?: string;
}

export interface TraceLogLink {
  ok: boolean;
  trace_ids: string[];
  trace_id?: string;
  sentry_trace_id?: string;
  match_by?: string;
  match_value?: string;
  attributes?: { key: string; value: string }[];
  trace?: TraceDetail;
  jaeger_uid?: string;
  jaeger_name?: string;
  projects: ProjectLogHits[];
  error?: string;
}

export type LLMProviderType = 'openai_compat' | 'anthropic' | 'codex_cli' | 'cursor_cli';

export interface CodexLoginStatus {
  logged_in: boolean;
  pending: boolean;
  verification_url?: string;
  user_code?: string;
  detail?: string;
  error?: string;
}

export interface LLMProfile {
  id: string;
  name: string;
  provider_type: LLMProviderType;
  is_local: boolean;
  base_url: string;
  model: string;
  api_key?: string;
  has_api_key: boolean;
  use_tools: boolean;
  scrub_pii: boolean;
  temperature: number;
  max_tokens: number;
  context_window: number;
  effective_context_window?: number;
  timeout_sec: number;
  created_at: string;
  updated_at: string;
}

export interface Project {
  id: string;
  name: string;
  grafana_connection_id: string;
  loki_datasource_uid: string;
  logql_query: string;
  exclude_patterns: string[];
  context_window_sec: number;
  context_lines: number;
  gitlab_repo_url: string;
  gitlab_token?: string;
  has_gitlab_token: boolean;
  git_branch: string;
  llm_profile_id: string;
  fix_llm_profile_id?: string;
  related_project_ids?: string[];
  mcp_server_ids?: string[];
  poll_interval_sec: number;
  lookback_minutes: number;
  enabled: boolean;
  last_scan_at?: string;
  last_scan_status: string;
  last_scan_error?: string;
  created_at: string;
  updated_at: string;
}

export interface LogEntry {
  timestamp: string;
  line: string;
  labels?: Record<string, string>;
}

export interface LogSearchHit extends LogEntry {
  matches: number;
}

export interface LogSearchResult {
  ok: boolean;
  logql?: string;
  count?: number;
  occurrences?: number;
  lookback_minutes?: number;
  channel?: string;
  from?: string;
  to?: string;
  entries?: LogSearchHit[];
  error?: string;
}

export interface CodeEvidence {
  file_path: string;
  start_line?: number;
  end_line?: number;
  commit_sha?: string;
  reason: string;
  gitlab_url?: string;
}

export interface AgentStep {
  tool: string;
  input: string;
  output_preview: string;
}

export type IncidentStatus = 'open' | 'analyzing' | 'ignored' | 'resolved' | 'error';
export type IncidentSeverity = 'ignore' | 'low' | 'medium' | 'high' | 'critical';
export type IncidentSourceType = 'log' | 'metric';

export interface MetricPoint {
  timestamp: string;
  value: number;
}

export interface MetricSnapshot {
  monitor_id: string;
  monitor_name: string;
  dashboard_uid?: string;
  panel_title?: string;
  promql: string;
  detector_type: string;
  reason: string;
  direction: string;
  baseline_avg: number;
  recent_avg: number;
  peak_value: number;
  peak_time: string;
  z_score?: number;
  growth_pct?: number;
  series_labels?: Record<string, string>;
  points: MetricPoint[];
}

export type MetricDetectorType = 'spike' | 'threshold' | 'trend';

export interface MetricMonitor {
  id: string;
  project_id: string;
  project_name?: string;
  name: string;
  dashboard_uid?: string;
  dashboard_title?: string;
  panel_id?: number;
  datasource_uid: string;
  promql_query: string;
  detector_type: MetricDetectorType;
  threshold_min?: number | null;
  threshold_max?: number | null;
  sensitivity: number;
  direction: string;
  lookback_minutes: number;
  step_sec: number;
  enabled: boolean;
  last_check_at?: string;
  last_status: string;
  last_value?: number | null;
  last_error?: string;
  created_at: string;
  updated_at: string;
}

export interface DashboardPanelTarget {
  ref_id: string;
  expr: string;
  raw_expr: string;
  legend?: string;
}

export interface DashboardPanel {
  panel_id: number;
  title: string;
  type: string;
  datasource_uid: string;
  targets: DashboardPanelTarget[];
}

export interface DashboardImportResult {
  dashboard_uid: string;
  dashboard_title: string;
  variables: Record<string, string>;
  panels: DashboardPanel[];
}

export interface MetricCheckResult {
  monitor: MetricMonitor;
  evaluation: {
    triggered: boolean;
    latest_value?: number;
    series_count: number;
    snapshot?: MetricSnapshot;
  };
  incident_id?: string;
}

export interface Incident {
  id: string;
  project_id: string;
  project_name?: string;
  source_type?: IncidentSourceType;
  fingerprint: string;
  status: IncidentStatus;
  needs_action: boolean;
  severity: IncidentSeverity;
  category: string;
  summary: string;
  root_cause: string;
  recommended_actions: string[];
  evidence: CodeEvidence[];
  agent_steps: AgentStep[];
  confidence: number;
  raw_log: string;
  context_logs: LogEntry[];
  metric_data?: MetricSnapshot;
  labels: Record<string, string>;
  occurrences: number;
  first_seen_at: string;
  last_seen_at: string;
  analyzed_at?: string;
  analysis_error?: string;
  llm_model_used?: string;
  llm_prompt_tokens?: number;
  llm_completion_tokens?: number;
  llm_total_tokens?: number;
  llm_calls?: number;
  llm_tokens_estimated?: boolean;
  tracker_issue_key?: string;
  tracker_issue_url?: string;
  fix_status?: '' | 'running' | 'done' | 'error' | string;
  fix_branch?: string;
  fix_commit?: string;
  fix_summary?: string;
  fix_error?: string;
  fix_url?: string;
  created_at: string;
  updated_at: string;
}

export interface IncidentStats {
  total: number;
  open: number;
  needs_action: number;
  critical: number;
  high: number;
  ignored: number;
  resolved: number;
}

export interface ScanRun {
  id: string;
  project_id: string;
  project_name?: string;
  started_at: string;
  finished_at?: string;
  status: string;
  logs_fetched: number;
  unique_errors: number;
  new_incidents: number;
  error_message?: string;
}

export interface LLMUsageBucket {
  key: string;
  label?: string;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  calls: number;
  events: number;
  estimated_events: number;
}

export interface LLMUsageEvent {
  id: string;
  created_at: string;
  project_id?: string;
  project_name?: string;
  incident_id?: string;
  llm_profile_id?: string;
  llm_profile_name?: string;
  model: string;
  provider_type?: string;
  is_local: boolean;
  purpose: string;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  calls: number;
  estimated: boolean;
}

export interface LLMUsageStats {
  from: string;
  to: string;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  calls: number;
  events: number;
  estimated_events: number;
  by_day: LLMUsageBucket[];
  by_project: LLMUsageBucket[];
  by_model: LLMUsageBucket[];
  by_purpose: LLMUsageBucket[];
  recent: LLMUsageEvent[];
}

export type MCPTransportType = 'http' | 'stdio';
export type MCPToolPolicy = 'all_except_disabled' | 'allowlist';

export interface MCPToolInfo {
  name: string;
  description?: string;
  input_schema?: Record<string, unknown>;
  read_only_hint?: boolean;
  destructive_hint?: boolean;
}

export interface MCPServer {
  id: string;
  name: string;
  description?: string;
  transport: MCPTransportType;
  url?: string;
  headers?: Record<string, string>;
  header_keys?: string[];
  has_headers: boolean;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  env_keys?: string[];
  has_env: boolean;
  tool_policy: MCPToolPolicy;
  allowed_tools: string[];
  disabled_tools: string[];
  cached_tools: MCPToolInfo[];
  timeout_sec: number;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface MCPTestResult {
  ok: boolean;
  tools?: MCPToolInfo[];
  total_count?: number;
  allowed_count?: number;
  server?: MCPServer;
  error?: string;
}

export interface ChatSession {
  id: string;
  title: string;
  project_id: string;
  project_name?: string;
  extra_project_ids: string[];
  llm_profile_id: string;
  llm_profile_name?: string;
  status: 'idle' | 'running' | 'error' | string;
  status_text?: string;
  live_steps: AgentStep[];
  last_error?: string;
  message_count: number;
  created_at: string;
  updated_at: string;
}

export interface ChatMessage {
  id: string;
  session_id: string;
  role: 'user' | 'assistant';
  content: string;
  steps: AgentStep[];
  model_used?: string;
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  calls?: number;
  tokens_estimated?: boolean;
  error?: string;
  created_at: string;
}

export interface ChatSessionDetail extends ChatSession {
  messages: ChatMessage[];
}
