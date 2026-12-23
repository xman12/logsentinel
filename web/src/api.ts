import type {
  DashboardImportResult,
  GrafanaConnection,
  Incident,
  IncidentStats,
  IncidentStatus,
  CodexLoginStatus,
  LLMProfile,
  LLMUsageStats,
  LogEntry,
  LogSearchResult,
  LokiDatasource,
  TraceDetail,
  TraceLogLink,
  TraceSearchResult,
  MetricCheckResult,
  MetricMonitor,
  Project,
  ScanRun,
  TrackerConnection,
  TrackerQueue,
  MCPServer,
  MCPTestResult,
  ChatSession,
  ChatSessionDetail,
} from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
  });
  if (res.status === 204) {
    return undefined as T;
  }
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    const errMsg =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `HTTP ${res.status}`;
    throw new Error(errMsg);
  }
  return data as T;
}

export const api = {
  // Grafana connections
  listGrafana: () => request<GrafanaConnection[]>('/api/grafana-connections'),
  createGrafana: (body: Partial<GrafanaConnection>) =>
    request<GrafanaConnection>('/api/grafana-connections', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateGrafana: (id: string, body: Partial<GrafanaConnection>) =>
    request<GrafanaConnection>(`/api/grafana-connections/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteGrafana: (id: string) =>
    request<void>(`/api/grafana-connections/${id}`, { method: 'DELETE' }),
  testGrafanaDirect: (body: Partial<GrafanaConnection>) =>
    request<{ ok: boolean; loki_datasources?: LokiDatasource[]; error?: string }>(
      '/api/grafana-connections/test',
      { method: 'POST', body: JSON.stringify(body) }
    ),
  testGrafanaSaved: (id: string) =>
    request<{ ok: boolean; loki_datasources?: LokiDatasource[]; error?: string }>(
      `/api/grafana-connections/${id}/test`,
      { method: 'POST' }
    ),
  listLokiDatasources: (grafanaId: string) =>
    request<LokiDatasource[]>(`/api/grafana-connections/${grafanaId}/datasources`),
  listLokiLabels: (grafanaId: string, lokiUid: string) =>
    request<string[]>(`/api/grafana-connections/${grafanaId}/loki/${encodeURIComponent(lokiUid)}/labels`),
  listLokiLabelValues: (grafanaId: string, lokiUid: string, label: string) =>
    request<string[]>(
      `/api/grafana-connections/${grafanaId}/loki/${encodeURIComponent(lokiUid)}/labels/${encodeURIComponent(label)}/values`
    ),
  previewLokiQuery: (grafanaId: string, lokiUid: string, logql: string, lookback_minutes = 60) =>
    request<{ ok: boolean; count?: number; entries?: LogEntry[]; error?: string }>(
      `/api/grafana-connections/${grafanaId}/loki/${encodeURIComponent(lokiUid)}/preview`,
      {
        method: 'POST',
        body: JSON.stringify({ logql, lookback_minutes, limit: 10 }),
      }
    ),
  listMetricDatasources: (grafanaId: string) =>
    request<LokiDatasource[]>(`/api/grafana-connections/${grafanaId}/metric-datasources`),
  listJaegerDatasources: (grafanaId: string) =>
    request<LokiDatasource[]>(`/api/grafana-connections/${grafanaId}/jaeger-datasources`),
  listJaegerServices: (grafanaId: string, uid: string) =>
    request<string[]>(
      `/api/grafana-connections/${grafanaId}/jaeger/${encodeURIComponent(uid)}/services`
    ),
  listJaegerOperations: (grafanaId: string, uid: string, service: string) =>
    request<string[]>(
      `/api/grafana-connections/${grafanaId}/jaeger/${encodeURIComponent(uid)}/operations?service=${encodeURIComponent(service)}`
    ),
  searchJaegerTraces: (
    grafanaId: string,
    uid: string,
    body: {
      service?: string;
      operation?: string;
      tags?: string;
      lookback_minutes?: number;
      limit?: number;
      errors_only?: boolean;
      trace_id?: string;
    }
  ) =>
    request<TraceSearchResult>(
      `/api/grafana-connections/${grafanaId}/jaeger/${encodeURIComponent(uid)}/search`,
      { method: 'POST', body: JSON.stringify(body) }
    ),
  getJaegerTrace: (grafanaId: string, uid: string, traceId: string) =>
    request<TraceDetail>(
      `/api/grafana-connections/${grafanaId}/jaeger/${encodeURIComponent(uid)}/traces/${encodeURIComponent(traceId)}`
    ),
  importGrafanaDashboard: (grafanaId: string, dashboard_url: string) =>
    request<DashboardImportResult>(`/api/grafana-connections/${grafanaId}/import-dashboard`, {
      method: 'POST',
      body: JSON.stringify({ dashboard_url }),
    }),

  // Metric monitors
  listMonitors: (projectId?: string) =>
    request<MetricMonitor[]>(
      projectId ? `/api/projects/${projectId}/monitors` : '/api/monitors'
    ),
  createMonitor: (projectId: string, body: Partial<MetricMonitor>) =>
    request<MetricMonitor>(`/api/projects/${projectId}/monitors`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  batchCreateMonitors: (projectId: string, monitors: Partial<MetricMonitor>[]) =>
    request<MetricMonitor[]>(`/api/projects/${projectId}/monitors/batch`, {
      method: 'POST',
      body: JSON.stringify({ monitors }),
    }),
  updateMonitor: (id: string, body: Partial<MetricMonitor>) =>
    request<MetricMonitor>(`/api/monitors/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteMonitor: (id: string) =>
    request<void>(`/api/monitors/${id}`, { method: 'DELETE' }),
  checkMonitor: (id: string, analyze = true) =>
    request<MetricCheckResult>(`/api/monitors/${id}/check?analyze=${analyze ? 'true' : 'false'}`, {
      method: 'POST',
    }),

  // LLM profiles
  listLLMProfiles: () => request<LLMProfile[]>('/api/llm-profiles'),
  createLLMProfile: (body: Partial<LLMProfile>) =>
    request<LLMProfile>('/api/llm-profiles', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateLLMProfile: (id: string, body: Partial<LLMProfile>) =>
    request<LLMProfile>(`/api/llm-profiles/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteLLMProfile: (id: string) =>
    request<void>(`/api/llm-profiles/${id}`, { method: 'DELETE' }),
  testLLMDirect: (body: Partial<LLMProfile>) =>
    request<{ ok: boolean; reply?: string; error?: string }>('/api/llm-profiles/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  testLLMSaved: (id: string) =>
    request<{ ok: boolean; reply?: string; error?: string }>(`/api/llm-profiles/${id}/test`, {
      method: 'POST',
    }),
  codexStatus: () => request<CodexLoginStatus>('/api/codex/status'),
  codexLogin: () => request<CodexLoginStatus>('/api/codex/login', { method: 'POST' }),
  codexLogout: () => request<CodexLoginStatus>('/api/codex/logout', { method: 'POST' }),
  cursorStatus: () => request<CodexLoginStatus>('/api/cursor/status'),
  cursorLogin: () => request<CodexLoginStatus>('/api/cursor/login', { method: 'POST' }),
  cursorLogout: () => request<CodexLoginStatus>('/api/cursor/logout', { method: 'POST' }),

  // Projects
  listProjects: () => request<Project[]>('/api/projects'),
  createProject: (body: Partial<Project>) =>
    request<Project>('/api/projects', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateProject: (id: string, body: Partial<Project>) =>
    request<Project>(`/api/projects/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteProject: (id: string) =>
    request<void>(`/api/projects/${id}`, { method: 'DELETE' }),
  testGitLab: (gitlab_repo_url: string, gitlab_token: string, git_branch: string) =>
    request<{ ok: boolean; message?: string; error?: string }>('/api/projects/test-gitlab', {
      method: 'POST',
      body: JSON.stringify({ gitlab_repo_url, gitlab_token, git_branch }),
    }),
  listLocalRepos: () =>
    request<{
      root: string;
      available: boolean;
      repos: { name: string; path: string; has_git: boolean }[];
    }>('/api/local-repos'),
  scanProject: (id: string) =>
    request<{ ok: boolean; run?: ScanRun; error?: string }>(`/api/projects/${id}/scan`, {
      method: 'POST',
    }),
  correlateProjectLog: (
    projectId: string,
    body: { raw_log?: string; labels?: Record<string, string>; trace_id?: string; lookback_minutes?: number }
  ) =>
    request<TraceLogLink>(`/api/projects/${projectId}/correlate`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  correlateTraceLogs: (grafanaId: string, traceId: string, lookbackMinutes = 360) =>
    request<TraceLogLink>(
      `/api/grafana-connections/${grafanaId}/traces/${encodeURIComponent(traceId)}/logs`,
      { method: 'POST', body: JSON.stringify({ lookback_minutes: lookbackMinutes }) }
    ),
  searchProjectLogs: (
    projectId: string,
    body: {
      query?: string;
      mode?: 'contains' | 'regex';
      case_insensitive?: boolean;
      lookback_minutes?: number;
      limit?: number;
      channel?: string;
      from?: string;
      to?: string;
    }
  ) =>
    request<LogSearchResult>(`/api/projects/${projectId}/search-logs`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  analyzeManualLog: (
    projectId: string,
    body: { raw_log: string; labels?: Record<string, string>; save_incident: boolean }
  ) =>
    request<Incident>(`/api/projects/${projectId}/analyze-log`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  listScanRuns: (projectId?: string) => {
    const qs = projectId ? `?project_id=${encodeURIComponent(projectId)}&limit=25` : '?limit=25';
    return request<ScanRun[]>(`/api/scan-runs${qs}`);
  },

  // Incidents
  listIncidents: (params: {
    project_id?: string;
    status?: string;
    severity?: string;
    needs_action?: string;
    search?: string;
    source_type?: string;
    limit?: number;
  }) => {
    const sp = new URLSearchParams();
    Object.entries(params).forEach(([k, v]) => {
      if (v) sp.set(k, String(v));
    });
    const qs = sp.toString();
    return request<Incident[]>(`/api/incidents${qs ? `?${qs}` : ''}`);
  },
  getIncidentStats: (projectId?: string, sourceType?: string) => {
    const sp = new URLSearchParams();
    if (projectId) sp.set('project_id', projectId);
    if (sourceType) sp.set('source_type', sourceType);
    const qs = sp.toString();
    return request<IncidentStats>(`/api/incidents/stats${qs ? `?${qs}` : ''}`);
  },
  getIncident: (id: string) => request<Incident>(`/api/incidents/${encodeURIComponent(id)}`),
  updateIncidentStatus: (id: string, status: IncidentStatus) =>
    request<Incident>(`/api/incidents/${encodeURIComponent(id)}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status }),
    }),
  reanalyzeIncident: (id: string) =>
    request<Incident>(`/api/incidents/${encodeURIComponent(id)}/reanalyze`, { method: 'POST' }),
  createTrackerIssue: (id: string) =>
    request<Incident>(`/api/incidents/${encodeURIComponent(id)}/tracker`, {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  startIncidentFix: (id: string) =>
    request<Incident>(`/api/incidents/${encodeURIComponent(id)}/fix`, {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  deleteIncident: (id: string) =>
    request<void>(`/api/incidents/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  clearIncidents: (body: {
    ids?: string[];
    project_id?: string;
    status?: string;
    statuses?: string[];
    severity?: string;
    needs_action?: boolean;
    search?: string;
    source_type?: string;
    clear_all?: boolean;
  }) =>
    request<{ deleted: number }>('/api/incidents/clear', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  getUsageStats: (params?: { project_id?: string; days?: number; from?: string; to?: string }) => {
    const sp = new URLSearchParams();
    if (params?.project_id) sp.set('project_id', params.project_id);
    if (params?.days) sp.set('days', String(params.days));
    if (params?.from) sp.set('from', params.from);
    if (params?.to) sp.set('to', params.to);
    const qs = sp.toString();
    return request<LLMUsageStats>(`/api/usage/stats${qs ? `?${qs}` : ''}`);
  },

  listTracker: () => request<TrackerConnection[]>('/api/tracker-connections'),
  createTracker: (body: Partial<TrackerConnection>) =>
    request<TrackerConnection>('/api/tracker-connections', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateTracker: (id: string, body: Partial<TrackerConnection>) =>
    request<TrackerConnection>(`/api/tracker-connections/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteTracker: (id: string) =>
    request<void>(`/api/tracker-connections/${id}`, { method: 'DELETE' }),
  testTrackerDirect: (body: Partial<TrackerConnection>) =>
    request<{ ok: boolean; display?: string; queues?: TrackerQueue[]; error?: string }>(
      '/api/tracker-connections/test',
      { method: 'POST', body: JSON.stringify(body) }
    ),
  testTrackerSaved: (id: string) =>
    request<{ ok: boolean; display?: string; queues?: TrackerQueue[]; error?: string }>(
      `/api/tracker-connections/${id}/test`,
      { method: 'POST' }
    ),

  // MCP servers
  listMCPServers: () => request<MCPServer[]>('/api/mcp-servers'),
  createMCPServer: (body: Partial<MCPServer>) =>
    request<MCPServer>('/api/mcp-servers', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateMCPServer: (id: string, body: Partial<MCPServer>) =>
    request<MCPServer>(`/api/mcp-servers/${id}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteMCPServer: (id: string) =>
    request<void>(`/api/mcp-servers/${id}`, { method: 'DELETE' }),
  testMCPServerDirect: (body: Partial<MCPServer>) =>
    request<MCPTestResult>('/api/mcp-servers/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  testMCPServerSaved: (id: string) =>
    request<MCPTestResult>(`/api/mcp-servers/${id}/test`, { method: 'POST' }),

  // Investigation chat
  listChatSessions: () => request<ChatSession[]>('/api/chat/sessions'),
  createChatSession: (body: {
    project_id: string;
    extra_project_ids?: string[];
    llm_profile_id?: string;
    title?: string;
  }) =>
    request<ChatSessionDetail>('/api/chat/sessions', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  getChatSession: (id: string) => request<ChatSessionDetail>(`/api/chat/sessions/${id}`),
  updateChatSession: (
    id: string,
    body: {
      title?: string;
      project_id?: string;
      extra_project_ids?: string[];
      llm_profile_id?: string;
    }
  ) =>
    request<ChatSession>(`/api/chat/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  deleteChatSession: (id: string) =>
    request<void>(`/api/chat/sessions/${id}`, { method: 'DELETE' }),
  sendChatMessage: (id: string, body: { content: string; llm_profile_id?: string }) =>
    request<ChatSessionDetail>(`/api/chat/sessions/${id}/messages`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  cancelChatSession: (id: string) =>
    request<ChatSessionDetail>(`/api/chat/sessions/${id}/cancel`, { method: 'POST' }),
};
