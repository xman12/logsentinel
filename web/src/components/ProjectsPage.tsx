import { useEffect, useState } from 'react';
import {
  CheckCircle2,
  Eye,
  FolderGit2,
  Loader2,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  XCircle,
} from 'lucide-react';
import { api } from '../api';
import type { GrafanaConnection, LLMProfile, LogEntry, LokiDatasource, MCPServer, Project, ScanRun } from '../types';
import { formatContextWindow, formatTime } from './badges';

export function ProjectsPage({ onManageModels }: { onManageModels?: () => void }) {
  const [projects, setProjects] = useState<Project[]>([]);
  const [grafanas, setGrafanas] = useState<GrafanaConnection[]>([]);
  const [llms, setLlms] = useState<LLMProfile[]>([]);
  const [mcpServers, setMcpServers] = useState<MCPServer[]>([]);
  const [runs, setRuns] = useState<ScanRun[]>([]);
  const [datasources, setDatasources] = useState<LokiDatasource[]>([]);
  const [localRepos, setLocalRepos] = useState<{
    root: string;
    available: boolean;
    repos: { name: string; path: string; has_git: boolean }[];
  }>({ root: '/repos', available: false, repos: [] });

  // Form state
  const [name, setName] = useState('');
  const [grafanaId, setGrafanaId] = useState('');
  const [lokiUid, setLokiUid] = useState('');
  const [logql, setLogql] = useState('{app="my-service"} |~ "(?i)(error|panic|fatal|exception)"');
  const [excludesText, setExcludesText] = useState('');
  const [repoMode, setRepoMode] = useState<'local' | 'gitlab'>('local');
  const [gitlabUrl, setGitlabUrl] = useState('');
  const [gitlabToken, setGitlabToken] = useState('');
  const [gitBranch, setGitBranch] = useState('main');
  const [llmId, setLlmId] = useState('');
  const [fixLlmId, setFixLlmId] = useState('');
  const [relatedIds, setRelatedIds] = useState<string[]>([]);
  const [mcpIds, setMcpIds] = useState<string[]>([]);
  const [pollSec, setPollSec] = useState(120);
  const [lookbackMin, setLookbackMin] = useState(15);

  const [gitTest, setGitTest] = useState<{ ok: boolean; msg: string } | null>(null);
  const [scanningId, setScanningId] = useState<string | null>(null);
  const [scanMsg, setScanMsg] = useState<Record<string, string>>({});
  const [formErr, setFormErr] = useState('');

  // Loki LogQL helper state
  const [lokiLabels, setLokiLabels] = useState<string[]>([]);
  const [selectedLabel, setSelectedLabel] = useState('');
  const [labelValues, setLabelValues] = useState<string[]>([]);
  const [selectedLabelValue, setSelectedLabelValue] = useState('');
  const [errorFilterPreset, setErrorFilterPreset] = useState<'regex' | 'json' | 'none'>('regex');
  const [loadingLabels, setLoadingLabels] = useState(false);
  const [labelsErr, setLabelsErr] = useState('');
  const [previewBusy, setPreviewBusy] = useState(false);
  const [previewResult, setPreviewResult] = useState<{
    ok: boolean;
    count?: number;
    entries?: LogEntry[];
    error?: string;
  } | null>(null);

  const load = async () => {
    const [p, g, l, r, lr, mcps] = await Promise.all([
      api.listProjects(),
      api.listGrafana(),
      api.listLLMProfiles(),
      api.listScanRuns(),
      api.listLocalRepos().catch(() => ({ root: '/repos', available: false, repos: [] })),
      api.listMCPServers().catch(() => [] as MCPServer[]),
    ]);
    setProjects(p);
    setGrafanas(g);
    setLlms(l);
    setRuns(r);
    setLocalRepos(lr);
    setMcpServers(mcps);
    if (!grafanaId && g.length > 0) setGrafanaId(g[0].id);
    if (!llmId && l.length > 0) setLlmId(l[0].id);
  };

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!grafanaId) {
      setDatasources([]);
      return;
    }
    api
      .listLokiDatasources(grafanaId)
      .then((ds) => {
        setDatasources(ds);
        if (ds.length > 0 && !lokiUid) {
          setLokiUid(ds[0].uid);
        }
      })
      .catch(() => setDatasources([]));
  }, [grafanaId, lokiUid]);

  // Auto-load Loki labels when Grafana + Loki UID are selected
  const fetchLokiLabels = (gId: string, lUid: string) => {
    if (!gId || !lUid) {
      setLokiLabels([]);
      setSelectedLabel('');
      setLabelValues([]);
      setSelectedLabelValue('');
      setLabelsErr('');
      return;
    }
    setLoadingLabels(true);
    setLabelsErr('');
    api
      .listLokiLabels(gId, lUid)
      .then((labels) => {
        setLokiLabels(labels);
        const preferred = ['app', 'service_name', 'service', 'container', 'compose_service', 'job', 'pod', 'namespace'];
        const best = preferred.find((p) => labels.includes(p)) || labels[0] || '';
        setSelectedLabel(best);
      })
      .catch((err) => {
        setLokiLabels([]);
        setSelectedLabel('');
        setLabelsErr((err as Error).message);
      })
      .finally(() => setLoadingLabels(false));
  };

  useEffect(() => {
    fetchLokiLabels(grafanaId, lokiUid);
  }, [grafanaId, lokiUid]);

  // Load values whenever selected label changes
  useEffect(() => {
    if (!grafanaId || !lokiUid || !selectedLabel) {
      setLabelValues([]);
      setSelectedLabelValue('');
      return;
    }
    api
      .listLokiLabelValues(grafanaId, lokiUid, selectedLabel)
      .then((vals) => {
        setLabelValues(vals);
        setSelectedLabelValue('');
      })
      .catch(() => {
        setLabelValues([]);
        setSelectedLabelValue('');
      });
  }, [grafanaId, lokiUid, selectedLabel]);

  const applyLogQLHelper = (label: string, val: string, preset: 'regex' | 'json' | 'none') => {
    if (!label || !val) return;
    const escaped = val.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
    const selector = `{${label}="${escaped}"}`;
    if (preset === 'regex') {
      setLogql(`${selector} |~ "(?i)(error|panic|fatal|exception)"`);
    } else if (preset === 'json') {
      setLogql(`${selector} | json | level=~"(?i)(error|fatal|panic)"`);
    } else {
      setLogql(selector);
    }
    if (!name) setName(val);
    setPreviewResult(null);
  };

  const runLogQLPreview = async () => {
    if (!grafanaId || !lokiUid || !logql.trim()) return;
    setPreviewBusy(true);
    setPreviewResult(null);
    try {
      const res = await api.previewLokiQuery(grafanaId, lokiUid, logql, Math.max(lookbackMin, 60));
      setPreviewResult(res);
    } catch (e) {
      setPreviewResult({ ok: false, error: (e as Error).message });
    } finally {
      setPreviewBusy(false);
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormErr('');
    try {
      const exclude_patterns = excludesText
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean);
      await api.createProject({
        name,
        grafana_connection_id: grafanaId,
        loki_datasource_uid: lokiUid,
        logql_query: logql,
        exclude_patterns,
        gitlab_repo_url: gitlabUrl,
        gitlab_token: gitlabToken,
        git_branch: gitBranch || 'main',
        llm_profile_id: llmId,
        fix_llm_profile_id: fixLlmId,
        related_project_ids: relatedIds,
        mcp_server_ids: mcpIds,
        poll_interval_sec: pollSec,
        lookback_minutes: lookbackMin,
        enabled: true,
      });
      setName('');
      setRelatedIds([]);
      setMcpIds([]);
      setGitlabUrl('');
      setGitlabToken('');
      setExcludesText('');
      setGitTest(null);
      await load();
    } catch (err) {
      setFormErr((err as Error).message);
    }
  };

  const testGitLab = async () => {
    setGitTest(null);
    try {
      const res = await api.testGitLab(
        gitlabUrl,
        repoMode === 'gitlab' ? gitlabToken : '',
        repoMode === 'gitlab' ? gitBranch : ''
      );
      setGitTest({
        ok: res.ok,
        msg: res.ok
          ? res.message || 'Доступ к репозиторию подтверждён!'
          : res.error || 'Нет доступа',
      });
    } catch (e) {
      setGitTest({ ok: false, msg: (e as Error).message });
    }
  };

  const triggerScan = async (id: string) => {
    setScanningId(id);
    setScanMsg((prev) => ({ ...prev, [id]: 'Идёт опрос Loki и анализ...' }));
    try {
      const res = await api.scanProject(id);
      if (res.ok && res.run) {
        setScanMsg((prev) => ({
          ...prev,
          [id]: `Готово: логов ${res.run!.logs_fetched}, уник. ошибок ${res.run!.unique_errors}, новых инцидентов ${res.run!.new_incidents}`,
        }));
      } else {
        setScanMsg((prev) => ({ ...prev, [id]: `Ошибка: ${res.error || 'неизвестно'}` }));
      }
      await load();
    } catch (e) {
      setScanMsg((prev) => ({ ...prev, [id]: `Ошибка: ${(e as Error).message}` }));
    } finally {
      setScanningId(null);
    }
  };

  const toggleEnabled = async (p: Project) => {
    await api.updateProject(p.id, { ...p, enabled: !p.enabled });
    await load();
  };

  const setRelated = async (p: Project, ids: string[]) => {
    try {
      await api.updateProject(p.id, { ...p, related_project_ids: ids });
      await load();
    } catch (e) {
      alert((e as Error).message);
    }
  };

  const setProjectMCPs = async (p: Project, ids: string[]) => {
    try {
      await api.updateProject(p.id, { ...p, mcp_server_ids: ids });
      await load();
    } catch (e) {
      alert((e as Error).message);
    }
  };

  const setFixLLM = async (p: Project, profileID: string) => {
    try {
      await api.updateProject(p.id, { ...p, fix_llm_profile_id: profileID });
      await load();
    } catch (e) {
      alert((e as Error).message);
    }
  };

  return (
    <div className="space-y-8">
      <div>
        <h1 className="text-2xl font-bold text-slate-100">Проекты мониторинга</h1>
        <p className="text-sm text-slate-400 mt-0.5">
          Свяжите LogQL-запрос в Grafana Loki с репозиторием GitLab и профилем LLM
        </p>
      </div>

      {/* Create Project Form */}
      <form onSubmit={handleCreate} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
        <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
          <FolderGit2 className="w-5 h-5 text-indigo-400" /> Добавить проект
        </div>

        {(grafanas.length === 0 || llms.length === 0) && (
          <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-200">
            Перед созданием проекта добавьте хотя бы одно подключение к Grafana и один LLM-профиль во вкладке «Подключения».
          </div>
        )}

        <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Название проекта</label>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Billing API"
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">Grafana</label>
            <select
              required
              value={grafanaId}
              onChange={(e) => {
                setGrafanaId(e.target.value);
                setLokiUid('');
              }}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            >
              <option value="">Выберите Grafana</option>
              {grafanas.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">Loki Datasource UID</label>
            {datasources.length > 0 ? (
              <select
                required
                value={lokiUid}
                onChange={(e) => setLokiUid(e.target.value)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              >
                {datasources.map((d) => (
                  <option key={d.uid} value={d.uid}>
                    {d.name} ({d.uid})
                  </option>
                ))}
              </select>
            ) : (
              <input
                required
                value={lokiUid}
                onChange={(e) => setLokiUid(e.target.value)}
                placeholder="P8E80F9AEF21F6940"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            )}
          </div>
        </div>

        {/* Interactive Loki LogQL Builder + Preview */}
        <div className="space-y-3 p-3.5 rounded-lg bg-slate-950/60 border border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-slate-300">
              Настройка выборки логов (LogQL)
            </span>
            {loadingLabels && (
              <span className="text-[11px] text-slate-400 inline-flex items-center gap-1">
                <Loader2 className="w-3 h-3 animate-spin" /> Загрузка лейблов из Loki...
              </span>
            )}
          </div>

          {lokiLabels.length > 0 ? (
            <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
              <div>
                <label className="block text-[11px] text-slate-400 mb-1">1. Лейбл из вашего Loki</label>
                <select
                  value={selectedLabel}
                  onChange={(e) => setSelectedLabel(e.target.value)}
                  className="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs font-mono text-slate-200"
                >
                  {lokiLabels.map((lb) => (
                    <option key={lb} value={lb}>
                      {lb}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-[11px] text-slate-400 mb-1">
                  2. Имя сервиса ({labelValues.length})
                </label>
                <select
                  value={selectedLabelValue}
                  onChange={(e) => {
                    const v = e.target.value;
                    setSelectedLabelValue(v);
                    applyLogQLHelper(selectedLabel, v, errorFilterPreset);
                  }}
                  className="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs font-mono text-slate-200"
                >
                  <option value="">Выберите значение...</option>
                  {labelValues.map((val) => (
                    <option key={val} value={val}>
                      {val}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-[11px] text-slate-400 mb-1">3. Фильтр ошибок</label>
                <select
                  value={errorFilterPreset}
                  onChange={(e) => {
                    const p = e.target.value as 'regex' | 'json' | 'none';
                    setErrorFilterPreset(p);
                    if (selectedLabel && selectedLabelValue) {
                      applyLogQLHelper(selectedLabel, selectedLabelValue, p);
                    }
                  }}
                  className="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
                >
                  <option value="regex">Слова error / panic / fatal / exception</option>
                  <option value="json">JSON: поле level = error / fatal</option>
                  <option value="none">Без фильтра (показать все логи)</option>
                </select>
              </div>
            </div>
          ) : labelsErr ? (
            <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-300 flex items-center justify-between gap-2">
              <span>Не удалось загрузить лейблы из Loki: {labelsErr}</span>
              <button
                type="button"
                onClick={() => fetchLokiLabels(grafanaId, lokiUid)}
                className="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 shrink-0"
              >
                Повторить
              </button>
            </div>
          ) : (
            <div className="text-xs text-slate-500">
              {!grafanaId || !lokiUid
                ? 'Выберите подключение к Grafana и Loki datasource выше — здесь автоматически появятся выпадающие списки лейблов и имён сервисов из вашего Loki.'
                : loadingLabels
                  ? 'Загружаем список сервисов из Loki...'
                  : 'Лейблы за последние 24 часа не найдены — вы можете ввести LogQL вручную ниже.'}
            </div>
          )}

          <div className="grid grid-cols-1 md:grid-cols-12 gap-3 items-end">
            <div className="md:col-span-6">
              <label className="block text-xs text-slate-400 mb-1">Итоговый LogQL-запрос</label>
              <input
                required
                value={logql}
                onChange={(e) => {
                  setLogql(e.target.value);
                  setPreviewResult(null);
                }}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
            <div className="md:col-span-2">
              <button
                type="button"
                disabled={previewBusy || !grafanaId || !lokiUid || !logql.trim()}
                onClick={runLogQLPreview}
                className="w-full inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 disabled:opacity-50"
              >
                {previewBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Eye className="w-3.5 h-3.5" />}
                Предпросмотр
              </button>
            </div>
            <div className="md:col-span-4">
              <label className="block text-xs text-slate-400 mb-1">LLM для разбора</label>
              <select
                required
                value={llmId}
                onChange={(e) => setLlmId(e.target.value)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              >
                <option value="">Выберите LLM</option>
                {llms.map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.name} ({l.model}
                    {l.provider_type !== 'codex_cli' && l.provider_type !== 'cursor_cli'
                      ? ` · CTX ${formatContextWindow(l.context_window > 0 ? l.context_window : l.effective_context_window)}`
                      : ''}
                    )
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div>
            <label className="block text-xs text-slate-400 mb-1">LLM для исправления в ветке</label>
            <select
              value={fixLlmId}
              onChange={(e) => setFixLlmId(e.target.value)}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            >
              <option value="">Та же, что для разбора</option>
              {llms.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name} ({l.model}
                  {l.provider_type !== 'codex_cli' && l.provider_type !== 'cursor_cli'
                    ? ` · CTX ${formatContextWindow(l.context_window > 0 ? l.context_window : l.effective_context_window)}`
                    : ''}
                  )
                </option>
              ))}
            </select>
            <p className="mt-1 text-[11px] text-slate-500">
              Более сильная модель только для кнопки «Исправить в ветке». Разбор логов остаётся на профиле выше.
              {onManageModels && (
                <>
                  {' '}
                  <button type="button" onClick={onManageModels} className="text-indigo-300 hover:text-white">
                    Добавить модель
                  </button>
                </>
              )}
            </p>
          </div>

          <div>
            <div className="text-xs text-slate-400 mb-1">Связанные проекты</div>
            <p className="text-[11px] text-slate-500 mb-2">
              Лог этого сервиса может быть симптомом сбоя в другом. Тогда ветка создаётся в репозитории связанного проекта. Связь учитывается в обе стороны.
            </p>
            {projects.length === 0 ? (
              <p className="text-[11px] text-slate-500">Связать можно после того, как появится второй проект.</p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {projects.map((project) => (
                  <label
                    key={project.id}
                    className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300"
                  >
                    <input
                      type="checkbox"
                      checked={relatedIds.includes(project.id)}
                      onChange={(e) =>
                        setRelatedIds((prev) =>
                          e.target.checked ? [...prev, project.id] : prev.filter((id) => id !== project.id)
                        )
                      }
                      className="rounded accent-indigo-500"
                    />
                    {project.name}
                  </label>
                ))}
              </div>
            )}
          </div>

          <div>
            <div className="text-xs text-slate-400 mb-1">MCP-серверы проекта</div>
            <p className="text-[11px] text-slate-500 mb-2">
              Продуктовые MCP-серверы, доступные ИИ в чате «Расследование» при разборе обращений по этому проекту.
            </p>
            {mcpServers.length === 0 ? (
              <p className="text-[11px] text-slate-500">
                MCP-серверы пока не добавлены — настройте их во вкладке «Подключения».
              </p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {mcpServers.map((srv) => (
                  <label
                    key={srv.id}
                    className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300"
                  >
                    <input
                      type="checkbox"
                      checked={mcpIds.includes(srv.id)}
                      onChange={(e) =>
                        setMcpIds((prev) =>
                          e.target.checked ? [...prev, srv.id] : prev.filter((id) => id !== srv.id)
                        )
                      }
                      className="rounded accent-emerald-500"
                    />
                    {srv.name}
                    <span className="text-[10px] text-slate-500 uppercase">{srv.transport}</span>
                  </label>
                ))}
              </div>
            )}
          </div>

          {previewResult && (
            <div className="space-y-1.5">
              {!previewResult.ok ? (
                <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-300">
                  Ошибка LogQL: {previewResult.error}
                </div>
              ) : (previewResult.entries || []).length === 0 ? (
                <div className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-200">
                  Запрос валиден, но за последние {Math.max(lookbackMin, 60)} минут строк не найдено. Попробуйте выбрать фильтр «Без фильтра (все логи)», чтобы проверить, что сервис вообще пишет логи.
                </div>
              ) : (
                <div className="p-3 rounded-lg bg-black/60 border border-slate-800 space-y-1 max-h-48 overflow-y-auto">
                  <div className="text-[11px] text-emerald-400 font-medium mb-1">
                    Найдено строк: {previewResult.count} (показаны последние за {Math.max(lookbackMin, 60)} мин)
                  </div>
                  {(previewResult.entries || []).map((entry, i) => (
                    <div key={i} className="text-[11px] font-mono text-slate-300 break-all leading-snug">
                      <span className="text-slate-500 mr-2">[{formatTime(entry.timestamp)}]</span>
                      {entry.line}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>

        <div className="space-y-3 p-3.5 rounded-lg bg-slate-950/60 border border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-slate-300">Источник исходного кода</span>
            <div className="inline-flex rounded-lg bg-slate-900 p-0.5 border border-slate-800">
              <button
                type="button"
                onClick={() => {
                  setRepoMode('local');
                  setGitTest(null);
                }}
                className={`px-3 py-1 rounded-md text-xs font-medium transition ${
                  repoMode === 'local'
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                Локальная папка (без токена)
              </button>
              <button
                type="button"
                onClick={() => {
                  setRepoMode('gitlab');
                  setGitTest(null);
                }}
                className={`px-3 py-1 rounded-md text-xs font-medium transition ${
                  repoMode === 'gitlab'
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                GitLab URL + Token
              </button>
            </div>
          </div>

          {repoMode === 'local' ? (
            <div className="space-y-2.5">
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  Путь к локальной папке проекта (внутри Docker примонтировано в{' '}
                  <code className="text-slate-300">{localRepos.root}</code>)
                </label>
                <input
                  required
                  value={gitlabUrl}
                  onChange={(e) => setGitlabUrl(e.target.value)}
                  placeholder={`${localRepos.root}/my-service`}
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
              {localRepos.available && localRepos.repos.length > 0 && (
                <div>
                  <div className="text-[11px] text-slate-500 mb-1.5">
                    Доступные папки в {localRepos.root} (нажмите для выбора):
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {localRepos.repos.map((r) => (
                      <button
                        key={r.path}
                        type="button"
                        onClick={() => {
                          setGitlabUrl(r.path);
                          if (!name) setName(r.name);
                          setGitTest(null);
                        }}
                        className={`px-2.5 py-1 rounded-md text-xs font-mono border transition ${
                          gitlabUrl === r.path
                            ? 'bg-indigo-600/25 border-indigo-500/60 text-indigo-200'
                            : 'bg-slate-900 border-slate-800 text-slate-300 hover:border-slate-600'
                        }`}
                      >
                        {r.name}
                        {r.has_git ? ' (git)' : ''}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
              <div>
                <label className="block text-xs text-slate-400 mb-1">GitLab Repository URL</label>
                <input
                  required
                  value={gitlabUrl}
                  onChange={(e) => setGitlabUrl(e.target.value)}
                  placeholder="https://gitlab.com/group/service.git"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">GitLab Access Token (read_repository)</label>
                <input
                  type="password"
                  value={gitlabToken}
                  onChange={(e) => setGitlabToken(e.target.value)}
                  placeholder="glpat-..."
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Ветка</label>
                <input
                  value={gitBranch}
                  onChange={(e) => setGitBranch(e.target.value)}
                  placeholder="main"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
            </div>
          )}
        </div>

        <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Интервал опроса (сек)</label>
            <input
              type="number"
              min={15}
              value={pollSec}
              onChange={(e) => setPollSec(Number(e.target.value))}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">Глубина выборки Loki (мин)</label>
            <input
              type="number"
              min={1}
              value={lookbackMin}
              onChange={(e) => setLookbackMin(Number(e.target.value))}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">
              Игнорируемые regex (по одному на строку)
            </label>
            <textarea
              rows={2}
              value={excludesText}
              onChange={(e) => setExcludesText(e.target.value)}
              placeholder="context canceled&#10;healthcheck"
              className="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono"
            />
          </div>
        </div>

        {gitTest && (
          <div
            className={`p-2.5 rounded-lg text-xs flex items-center gap-2 border ${
              gitTest.ok
                ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
                : 'bg-rose-500/10 border-rose-500/30 text-rose-300'
            }`}
          >
            {gitTest.ok ? <CheckCircle2 className="w-4 h-4" /> : <XCircle className="w-4 h-4" />}
            <span>{gitTest.msg}</span>
          </div>
        )}
        {formErr && (
          <div className="p-2.5 rounded-lg text-xs bg-rose-500/10 border border-rose-500/30 text-rose-300">
            {formErr}
          </div>
        )}

        <div className="flex items-center gap-2 pt-1">
          <button
            type="button"
            disabled={!gitlabUrl}
            onClick={testGitLab}
            className="px-3.5 py-2 rounded-lg text-sm bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50"
          >
            {repoMode === 'local' ? 'Проверить папку' : 'Проверить GitLab'}
          </button>
          <button
            type="submit"
            disabled={grafanas.length === 0 || llms.length === 0}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
          >
            <Plus className="w-4 h-4" /> Создать проект
          </button>
        </div>
      </form>

      {/* Projects List */}
      <section className="space-y-3">
        <h2 className="text-sm font-semibold text-slate-300">Активные проекты ({projects.length})</h2>
        {projects.length === 0 ? (
          <div className="p-6 rounded-xl bg-slate-900/50 border border-slate-800 text-xs text-slate-500">
            Проекты пока не добавлены.
          </div>
        ) : (
          projects.map((p) => (
            <div key={p.id} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-2.5">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <div className="flex items-center gap-2">
                    <span className="font-semibold text-base text-slate-100">{p.name}</span>
                    <span
                      className={`px-2 py-0.5 rounded text-[10px] font-semibold border ${
                        p.enabled
                          ? 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30'
                          : 'bg-slate-700 text-slate-400 border-slate-600'
                      }`}
                    >
                      {p.enabled ? 'АКТИВЕН' : 'ПАУЗА'}
                    </span>
                    <span className="text-xs text-slate-500">
                      опрос каждые {p.poll_interval_sec}с • окно {p.lookback_minutes}м
                    </span>
                  </div>
                  <div className="text-xs font-mono text-slate-400 mt-1">
                    LogQL: <span className="text-slate-200">{p.logql_query}</span>
                  </div>
                  <div className="text-xs font-mono text-slate-500 mt-0.5">
                    GitLab: {p.gitlab_repo_url} ({p.git_branch})
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-2 text-xs text-slate-400">
                    <span>
                      Разбор: {llms.find((l) => l.id === p.llm_profile_id)?.name || 'не задана'}
                    </span>
                    <label className="inline-flex items-center gap-2">
                      Исправление
                      <select
                        aria-label="LLM для исправления"
                        value={p.fix_llm_profile_id || ''}
                        onChange={(e) => void setFixLLM(p, e.target.value)}
                        className="px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-slate-200"
                      >
                        <option value="">Та же, что для разбора</option>
                        {llms.map((l) => (
                          <option key={l.id} value={l.id}>
                            {l.name} ({l.model}
                            {l.provider_type !== 'codex_cli' && l.provider_type !== 'cursor_cli'
                              ? ` · CTX ${formatContextWindow(l.context_window > 0 ? l.context_window : l.effective_context_window)}`
                              : ''}
                            )
                          </option>
                        ))}
                      </select>
                    </label>
                    {onManageModels && (
                      <button
                        type="button"
                        onClick={onManageModels}
                        className="px-2 py-1 rounded-lg text-indigo-300 hover:text-white hover:bg-indigo-500/20"
                      >
                        Добавить модель
                      </button>
                    )}
                  </div>
                  <div className="mt-2">
                    <div className="text-xs text-slate-400 mb-1">Если ошибка в другом проекте, править код в</div>
                    {projects.filter((other) => other.id !== p.id).length === 0 ? (
                      <p className="text-[11px] text-slate-500">Других проектов нет.</p>
                    ) : (
                      <div className="flex flex-wrap gap-2">
                        {projects
                          .filter((other) => other.id !== p.id)
                          .map((other) => {
                            const checked = (p.related_project_ids || []).includes(other.id);
                            return (
                              <label
                                key={other.id}
                                className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300"
                              >
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={() => {
                                    const current = p.related_project_ids || [];
                                    const next = checked
                                      ? current.filter((id) => id !== other.id)
                                      : [...current, other.id];
                                    void setRelated(p, next);
                                  }}
                                  className="rounded accent-indigo-500"
                                />
                                {other.name}
                              </label>
                            );
                          })}
                      </div>
                    )}
                  </div>
                  <div className="mt-2">
                    <div className="text-xs text-slate-400 mb-1">MCP-серверы продукта (для чата расследований)</div>
                    {mcpServers.length === 0 ? (
                      <p className="text-[11px] text-slate-500">
                        Нет настроенных MCP-серверов (добавляются во вкладке «Подключения»).
                      </p>
                    ) : (
                      <div className="flex flex-wrap gap-2">
                        {mcpServers.map((srv) => {
                          const checked = (p.mcp_server_ids || []).includes(srv.id);
                          return (
                            <label
                              key={srv.id}
                              className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300"
                            >
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={() => {
                                  const current = p.mcp_server_ids || [];
                                  const next = checked
                                    ? current.filter((id) => id !== srv.id)
                                    : [...current, srv.id];
                                  void setProjectMCPs(p, next);
                                }}
                                className="rounded accent-emerald-500"
                              />
                              {srv.name}
                              {!srv.enabled && <span className="text-[10px] text-slate-500">(выкл)</span>}
                            </label>
                          );
                        })}
                      </div>
                    )}
                  </div>
                </div>

                <div className="flex items-center gap-2">
                  <button
                    disabled={scanningId === p.id}
                    onClick={() => triggerScan(p.id)}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
                  >
                    <RefreshCw className={`w-3.5 h-3.5 ${scanningId === p.id ? 'animate-spin' : ''}`} />
                    Проверить сейчас
                  </button>
                  <button
                    onClick={() => toggleEnabled(p)}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                  >
                    {p.enabled ? <Pause className="w-3.5 h-3.5" /> : <Play className="w-3.5 h-3.5" />}
                    {p.enabled ? 'Пауза' : 'Запустить'}
                  </button>
                  <button
                    onClick={async () => {
                      if (!confirm(`Удалить проект "${p.name}" и все его инциденты?`)) return;
                      await api.deleteProject(p.id);
                      await load();
                    }}
                    className="p-1.5 rounded-lg text-rose-400 hover:bg-rose-500/10"
                  >
                    <Trash2 className="w-4 h-4" />
                  </button>
                </div>
              </div>

              {(p.last_scan_at || scanMsg[p.id]) && (
                <div className="text-xs text-slate-400 flex flex-wrap items-center gap-3 pt-1 border-t border-slate-800/80">
                  {p.last_scan_at && (
                    <span>
                      Последний скан: {formatTime(p.last_scan_at)} ({p.last_scan_status || 'ok'})
                    </span>
                  )}
                  {p.last_scan_error && <span className="text-rose-400">Ошибка: {p.last_scan_error}</span>}
                  {scanMsg[p.id] && <span className="text-indigo-300">{scanMsg[p.id]}</span>}
                </div>
              )}
            </div>
          ))
        )}
      </section>

      {/* Recent Scan Runs */}
      {runs.length > 0 && (
        <section className="space-y-3">
          <h2 className="text-sm font-semibold text-slate-300">История сканирований</h2>
          <div className="overflow-x-auto rounded-xl border border-slate-800 bg-slate-900">
            <table className="w-full text-xs text-left">
              <thead className="bg-slate-950 text-slate-400 border-b border-slate-800">
                <tr>
                  <th className="px-4 py-2.5">Время</th>
                  <th className="px-4 py-2.5">Проект</th>
                  <th className="px-4 py-2.5">Статус</th>
                  <th className="px-4 py-2.5">Логов</th>
                  <th className="px-4 py-2.5">Уник. ошибок</th>
                  <th className="px-4 py-2.5">Новых инцидентов</th>
                  <th className="px-4 py-2.5">Детали</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {runs.map((r) => (
                  <tr key={r.id}>
                    <td className="px-4 py-2 text-slate-400">{formatTime(r.started_at)}</td>
                    <td className="px-4 py-2 font-medium text-slate-200">{r.project_name || r.project_id}</td>
                    <td className="px-4 py-2">
                      <span
                        className={
                          r.status === 'success'
                            ? 'text-emerald-400'
                            : r.status === 'error'
                              ? 'text-rose-400'
                              : 'text-amber-300'
                        }
                      >
                        {r.status}
                      </span>
                    </td>
                    <td className="px-4 py-2">{r.logs_fetched}</td>
                    <td className="px-4 py-2">{r.unique_errors}</td>
                    <td className="px-4 py-2 font-semibold text-indigo-300">{r.new_incidents}</td>
                    <td className="px-4 py-2 text-rose-400 max-w-xs truncate">{r.error_message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </div>
  );
}
