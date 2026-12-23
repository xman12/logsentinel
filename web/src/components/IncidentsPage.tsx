import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  Check,
  CheckCircle2,
  ChevronDown,
  ClipboardCopy,
  Eraser,
  Link2,
  RefreshCw,
  Search,
  ShieldAlert,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import { copyIncidentLink, incidentPath } from '../incidentRoute';
import { copyIncidentTask } from '../incidentTask';
import type { Incident, IncidentStats, Project } from '../types';
import { CategoryLabel, formatTime, SeverityBadge, StatusBadge } from './badges';
import { IncidentDetailModal } from './IncidentDetailModal';

const AUTO_REFRESH_STORAGE_KEY = 'logsentinel.incidents.autoRefreshSec';
const SOURCE_STORAGE_KEY = 'logsentinel.incidents.source';

function savedSource(): '' | 'log' | 'metric' {
  const saved = localStorage.getItem(SOURCE_STORAGE_KEY);
  if (saved === 'log' || saved === 'metric') return saved;
  return '';
}

function fixActivity(summary?: string) {
  const lines = (summary || '')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);
  const current = lines.find((line) => line.startsWith('Сейчас:'));
  return current || lines[lines.length - 1] || '';
}

export function IncidentsPage({
  incidentId,
  onOpenIncident,
  onCloseIncident,
}: {
  incidentId?: string;
  onOpenIncident: (id: string) => void;
  onCloseIncident: (replace?: boolean) => void;
}) {
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [stats, setStats] = useState<IncidentStats | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Incident | null>(null);
  const [openError, setOpenError] = useState('');
  const [opening, setOpening] = useState(false);
  useEffect(() => {
    if (!incidentId) {
      setSelected(null);
      setOpenError('');
      setOpening(false);
      return;
    }
    let active = true;
    setOpening(true);
    setOpenError('');
    api.getIncident(incidentId)
      .then((incident) => {
        if (!active) return;
        setSelected(incident);
        setOpening(false);
      })
      .catch(() => {
        if (!active) return;
        setSelected(null);
        setOpening(false);
        setOpenError('Инцидент недоступен. Возможно, он уже удалён.');
      });
    return () => { active = false; };
  }, [incidentId]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [clearMenuOpen, setClearMenuOpen] = useState(false);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [autoRefreshSec, setAutoRefreshSec] = useState<number>(() => {
    const saved = Number(localStorage.getItem(AUTO_REFRESH_STORAGE_KEY));
    if ([0, 5, 10, 30, 60].includes(saved) && localStorage.getItem(AUTO_REFRESH_STORAGE_KEY) !== null) {
      return saved;
    }
    return 10;
  });

  const [projectId, setProjectId] = useState('');
  const [status, setStatus] = useState('');
  const [severity, setSeverity] = useState('');
  const [needsAction, setNeedsAction] = useState('');
  const [search, setSearch] = useState('');
  const [source, setSource] = useState<'' | 'log' | 'metric'>(savedSource);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [copiedLinkId, setCopiedLinkId] = useState<string | null>(null);

  const inFlightRef = useRef(false);
  const clearMenuRef = useRef<HTMLDivElement>(null);

  const load = useCallback(
    async (silent = false) => {
      if (inFlightRef.current) return;
      inFlightRef.current = true;
      if (!silent) setLoading(true);
      try {
        const [incList, st, projs] = await Promise.all([
          api.listIncidents({
            project_id: projectId,
            status,
            severity,
            needs_action: needsAction,
            search,
            source_type: source,
          }),
          api.getIncidentStats(projectId, source),
          api.listProjects(),
        ]);
        setIncidents(incList);
        setStats(st);
        setProjects(projs);
        setLastUpdated(new Date());
        setSelectedIds((prev) => {
          if (prev.size === 0) return prev;
          const alive = new Set(incList.map((x) => x.id));
          const next = new Set<string>();
          prev.forEach((id) => {
            if (alive.has(id)) next.add(id);
          });
          return next;
        });
        setSelected((prev) => {
          if (!prev) return null;
          const fresh = incList.find((x) => x.id === prev.id);
          return fresh || prev;
        });
      } catch {
        // Ignore transient poll errors during silent auto-refresh
      } finally {
        inFlightRef.current = false;
        if (!silent) setLoading(false);
      }
    },
    [projectId, status, severity, needsAction, search, source]
  );

  useEffect(() => {
    localStorage.setItem(SOURCE_STORAGE_KEY, source);
  }, [source]);

  useEffect(() => {
    load(false);
  }, [load]);

  useEffect(() => {
    localStorage.setItem(AUTO_REFRESH_STORAGE_KEY, String(autoRefreshSec));
    if (autoRefreshSec <= 0) return;

    const timer = window.setInterval(() => {
      if (!document.hidden) {
        load(true);
      }
    }, autoRefreshSec * 1000);

    const onVisibility = () => {
      if (!document.hidden) {
        load(true);
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [autoRefreshSec, load]);

  useEffect(() => {
    if (!clearMenuOpen) return;
    const onDocClick = (e: MouseEvent) => {
      if (clearMenuRef.current && !clearMenuRef.current.contains(e.target as Node)) {
        setClearMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [clearMenuOpen]);

  const allVisibleSelected = useMemo(
    () => incidents.length > 0 && incidents.every((inc) => selectedIds.has(inc.id)),
    [incidents, selectedIds]
  );

  const toggleOne = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleAllVisible = () => {
    setSelectedIds((prev) => {
      if (incidents.length === 0) return prev;
      if (incidents.every((inc) => prev.has(inc.id))) {
        const next = new Set(prev);
        incidents.forEach((inc) => next.delete(inc.id));
        return next;
      }
      const next = new Set(prev);
      incidents.forEach((inc) => next.add(inc.id));
      return next;
    });
  };

  const runClear = async (
    body: Parameters<typeof api.clearIncidents>[0],
    confirmMsg: string
  ) => {
    if (!confirm(confirmMsg)) return;
    setBusy(true);
    setClearMenuOpen(false);
    try {
      const res = await api.clearIncidents(body);
      setSelected(null);
      onCloseIncident(true);
      setSelectedIds(new Set());
      await load(false);
      alert(res.deleted > 0 ? `Удалено инцидентов: ${res.deleted}` : 'Нечего удалять');
    } catch (e) {
      alert((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const deleteSelected = async () => {
    if (selectedIds.size === 0) return;
    await runClear(
      { ids: Array.from(selectedIds) },
      `Удалить выбранные инциденты (${selectedIds.size})?\n\nЕсли ошибка снова появится в Loki, она будет проанализирована заново.`
    );
  };

  const copyTask = async (incident: Incident) => {
    const ok = await copyIncidentTask(incident);
    if (!ok) {
      alert('Не удалось скопировать. Разрешите доступ к буферу обмена и повторите.');
      return;
    }
    setCopiedId(incident.id);
    window.setTimeout(() => setCopiedId((id) => (id === incident.id ? null : id)), 2000);
  };

  const copyLink = async (incident: Incident) => {
    const ok = await copyIncidentLink(incident.id);
    if (!ok) {
      alert('Не удалось скопировать ссылку. Разрешите доступ к буферу обмена и повторите.');
      return;
    }
    setCopiedLinkId(incident.id);
    window.setTimeout(() => setCopiedLinkId((id) => (id === incident.id ? null : id)), 2000);
  };

  const openIncident = (incident: Incident, event?: React.MouseEvent) => {
    if (event && (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0)) {
      return;
    }
    event?.preventDefault();
    onOpenIncident(incident.id);
  };

  const hasActiveFilters = Boolean(projectId || status || severity || needsAction || search || source);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold text-slate-100">Инциденты и разбор логов</h1>
          <p className="text-sm text-slate-400 mt-0.5">
            Автоматическая дедупликация ошибок из Grafana Loki и AI-анализ по коду из GitLab
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          {lastUpdated && (
            <span className="text-xs text-slate-500 hidden sm:inline">
              Обновлено в{' '}
              {lastUpdated.toLocaleTimeString('ru-RU', {
                hour: '2-digit',
                minute: '2-digit',
                second: '2-digit',
              })}
            </span>
          )}
          <div className="inline-flex items-center gap-2 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs">
            <span
              className={`w-2 h-2 rounded-full ${
                autoRefreshSec > 0 ? 'bg-emerald-400 animate-pulse' : 'bg-slate-600'
              }`}
            />
            <span className="text-slate-400">Авто:</span>
            <select
              value={autoRefreshSec}
              onChange={(e) => setAutoRefreshSec(Number(e.target.value))}
              className="bg-transparent text-slate-200 font-medium focus:outline-none cursor-pointer"
            >
              <option value={0} className="bg-slate-900">
                Выкл
              </option>
              <option value={5} className="bg-slate-900">
                5 сек
              </option>
              <option value={10} className="bg-slate-900">
                10 сек
              </option>
              <option value={30} className="bg-slate-900">
                30 сек
              </option>
              <option value={60} className="bg-slate-900">
                60 сек
              </option>
            </select>
          </div>

          <div className="relative" ref={clearMenuRef}>
            <button
              disabled={busy}
              onClick={() => setClearMenuOpen((v) => !v)}
              className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg text-sm font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 disabled:opacity-50"
            >
              <Eraser className="w-4 h-4" /> Очистка
              <ChevronDown className="w-3.5 h-3.5 text-slate-400" />
            </button>
            {clearMenuOpen && (
              <div className="absolute right-0 mt-1.5 w-80 z-20 rounded-xl bg-slate-950 border border-slate-700 shadow-xl overflow-hidden">
                <button
                  disabled={busy}
                  onClick={() =>
                    runClear(
                      {
                        statuses: ['resolved', 'ignored'],
                        ...(projectId ? { project_id: projectId } : {}),
                      },
                      projectId
                        ? 'Удалить все решённые и игнорируемые инциденты выбранного проекта?'
                        : 'Удалить все решённые и игнорируемые инциденты во всех проектах?'
                    )
                  }
                  className="w-full text-left px-3.5 py-2.5 text-sm text-slate-200 hover:bg-slate-800 border-b border-slate-800"
                >
                  Очистить решённые и игнорируемые
                  <div className="text-[11px] text-slate-500 mt-0.5">
                    {projectId ? 'Только выбранный проект' : 'По всем проектам'}
                  </div>
                </button>
                <button
                  disabled={busy || !hasActiveFilters}
                  onClick={() =>
                    runClear(
                      {
                        ...(projectId ? { project_id: projectId } : {}),
                        ...(status ? { status } : {}),
                        ...(severity ? { severity } : {}),
                        ...(needsAction ? { needs_action: needsAction === 'true' } : {}),
                        ...(search ? { search } : {}),
                        ...(source ? { source_type: source } : {}),
                      },
                      'Удалить все инциденты, попадающие под текущие фильтры?'
                    )
                  }
                  className="w-full text-left px-3.5 py-2.5 text-sm text-slate-200 hover:bg-slate-800 border-b border-slate-800 disabled:opacity-40 disabled:hover:bg-transparent"
                >
                  Очистить по текущим фильтрам
                  <div className="text-[11px] text-slate-500 mt-0.5">
                    {hasActiveFilters
                      ? 'Удалит только то, что видно с учётом фильтров'
                      : 'Сначала задайте фильтр'}
                  </div>
                </button>
                <button
                  disabled={busy}
                  onClick={() =>
                    runClear(
                      projectId
                        ? { project_id: projectId }
                        : { clear_all: true },
                      projectId
                        ? 'Удалить ВСЕ инциденты выбранного проекта? Это необратимо.'
                        : 'Удалить ВСЕ инциденты во всех проектах? Это необратимо.'
                    )
                  }
                  className="w-full text-left px-3.5 py-2.5 text-sm text-rose-300 hover:bg-rose-500/10"
                >
                  {projectId ? 'Удалить все инциденты проекта' : 'Удалить все инциденты'}
                  <div className="text-[11px] text-rose-400/70 mt-0.5">
                    Повторные ошибки снова попадут в анализ
                  </div>
                </button>
              </div>
            )}
          </div>

          <button
            onClick={() => load(false)}
            className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg text-sm font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700"
          >
            <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} /> Обновить
          </button>
        </div>
      </div>

      {/* Stats */}
      {stats && (
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
          <StatCard label="Требуют реакции" value={stats.needs_action} accent="text-red-400" />
          <StatCard label="Critical / High" value={stats.critical + stats.high} accent="text-orange-400" />
          <StatCard label="Открытых всего" value={stats.open} accent="text-indigo-400" />
          <StatCard label="Решено / Игнор" value={stats.resolved + stats.ignored} accent="text-emerald-400" />
        </div>
      )}

      {openError && (
        <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 text-sm flex items-center justify-between gap-3">
          <span>{openError}</span>
          <button
            type="button"
            onClick={() => {
              setOpenError('');
              onCloseIncident(true);
            }}
            className="text-xs text-rose-100 underline"
          >
            К списку
          </button>
        </div>
      )}

      {opening && !selected && incidentId && !openError && (
        <div className="p-3 rounded-lg bg-slate-900 border border-slate-800 text-sm text-slate-400">
          Открываю инцидент…
        </div>
      )}

      {/* Filters */}
      <div className="p-4 rounded-xl bg-slate-900 border border-slate-800 flex flex-wrap items-center gap-3">
        <div className="relative flex-1 min-w-[200px]">
          <Search className="w-4 h-4 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2" />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Поиск по заголовку, логу, причине..."
            className="w-full pl-9 pr-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
          />
        </div>
        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
        >
          <option value="">Все проекты</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <select
          value={needsAction}
          onChange={(e) => setNeedsAction(e.target.value)}
          className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
        >
          <option value="">Реакция: все</option>
          <option value="true">Только требующие реакции</option>
          <option value="false">Не требуют реакции</option>
        </select>
        <select
          value={severity}
          onChange={(e) => setSeverity(e.target.value)}
          className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
        >
          <option value="">Все severity</option>
          <option value="critical">critical</option>
          <option value="high">high</option>
          <option value="medium">medium</option>
          <option value="low">low</option>
          <option value="ignore">ignore</option>
        </select>
        <select
          value={status}
          onChange={(e) => setStatus(e.target.value)}
          className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
        >
          <option value="">Все статусы</option>
          <option value="open">Открытые</option>
          <option value="ignored">Игнорируемые</option>
          <option value="resolved">Решённые</option>
          <option value="error">Ошибка анализа</option>
        </select>
        <select
          value={source}
          onChange={(e) => setSource(e.target.value as '' | 'log' | 'metric')}
          className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
          aria-label="Источник инцидента"
        >
          <option value="">Источник: все</option>
          <option value="log">Без графиков</option>
          <option value="metric">Только графики</option>
        </select>
      </div>

      {/* Bulk actions */}
      {incidents.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 px-1">
          <label className="inline-flex items-center gap-2 text-sm text-slate-300 cursor-pointer select-none">
            <input
              type="checkbox"
              checked={allVisibleSelected}
              onChange={toggleAllVisible}
              className="rounded border-slate-600 bg-slate-950 text-indigo-500 focus:ring-indigo-500"
            />
            Выбрать все на экране
            {selectedIds.size > 0 && (
              <span className="text-xs text-slate-500">({selectedIds.size} выбрано)</span>
            )}
          </label>
          <button
            disabled={busy || selectedIds.size === 0}
            onClick={deleteSelected}
            className="inline-flex items-center gap-2 px-3 py-1.5 rounded-lg text-sm font-medium text-rose-300 bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 disabled:opacity-40"
          >
            <Trash2 className="w-4 h-4" /> Удалить выбранные
            {selectedIds.size > 0 ? ` (${selectedIds.size})` : ''}
          </button>
        </div>
      )}

      {/* List */}
      {incidents.length === 0 ? (
        <div className="p-12 rounded-xl bg-slate-900/60 border border-slate-800 text-center space-y-2">
          <ShieldAlert className="w-10 h-10 text-slate-600 mx-auto" />
          <div className="text-slate-300 font-medium">
            {hasActiveFilters ? 'По этим фильтрам инцидентов нет' : 'Инцидентов пока нет'}
          </div>
          <p className="text-xs text-slate-500 max-w-md mx-auto">
            Настройте подключение к Grafana и LLM-профиль во вкладке «Подключения», добавьте проект с
            GitLab-репозиторием и запустите сканирование или протестируйте анализ лога вручную.
          </p>
        </div>
      ) : (
        <div className="space-y-2.5">
          {incidents.map((inc) => (
            <div
              key={inc.id}
              className={`flex gap-3 p-4 rounded-xl bg-slate-900 border transition ${
                selectedIds.has(inc.id)
                  ? 'border-indigo-500/50 bg-slate-800/60'
                  : 'border-slate-800 hover:border-slate-700 hover:bg-slate-800/80'
              }`}
            >
              <div className="pt-1">
                <input
                  type="checkbox"
                  checked={selectedIds.has(inc.id)}
                  onChange={() => toggleOne(inc.id)}
                  onClick={(e) => e.stopPropagation()}
                  className="rounded border-slate-600 bg-slate-950 text-indigo-500 focus:ring-indigo-500"
                  aria-label="Выбрать инцидент"
                />
              </div>
              <a
                href={incidentPath(inc.id)}
                onClick={(event) => openIncident(inc, event)}
                className="flex-1 min-w-0 text-left flex flex-col gap-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    {inc.needs_action ? (
                      <span className="inline-flex items-center gap-1 text-xs font-semibold text-red-400">
                        <AlertCircle className="w-4 h-4" /> Нужна реакция
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1 text-xs text-emerald-400">
                        <CheckCircle2 className="w-4 h-4" /> Без срочной реакции
                      </span>
                    )}
                    <SeverityBadge severity={inc.severity} />
                    <StatusBadge status={inc.status} />
                    {inc.source_type === 'metric' && (
                      <span className="px-2 py-0.5 rounded text-[10px] font-semibold bg-orange-500/20 text-orange-300 border border-orange-500/40">
                        ГРАФИК
                      </span>
                    )}
                    <CategoryLabel category={inc.category} />
                    {inc.project_name && (
                      <span className="text-xs text-slate-400 px-2 py-0.5 rounded bg-slate-950 border border-slate-800">
                        {inc.project_name}
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-slate-500 flex items-center gap-3">
                    <span>×{inc.occurrences}</span>
                    <span>{formatTime(inc.last_seen_at)}</span>
                  </div>
                </div>

                <div className="text-sm font-semibold text-slate-100">
                  {inc.summary || inc.raw_log.slice(0, 120)}
                </div>

                {inc.root_cause && (
                  <p className="text-xs text-slate-400 line-clamp-2">{inc.root_cause}</p>
                )}

                {inc.fix_status === 'running' && (
                  <div className="text-xs text-emerald-300 whitespace-pre-wrap line-clamp-3">
                    {fixActivity(inc.fix_summary) || 'Агент выбирает репозиторий и правит ветку…'}
                  </div>
                )}
                {inc.fix_status === 'done' && inc.fix_branch && (
                  <div className="text-xs text-emerald-300">Ветка {inc.fix_branch}</div>
                )}
                {inc.fix_status === 'error' && (
                  <div className="text-xs text-rose-300 whitespace-pre-wrap line-clamp-4">
                    {inc.fix_error || 'Исправление в ветке не удалось'}
                  </div>
                )}

                <div className="text-[11px] font-mono text-slate-500 truncate bg-slate-950/80 px-2.5 py-1.5 rounded border border-slate-800/80">
                  {inc.raw_log}
                </div>
              </a>
              <button
                type="button"
                title="Скопировать ссылку на инцидент"
                onClick={() => void copyLink(inc)}
                className="self-start shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium text-slate-300 bg-slate-950 border border-slate-700 hover:text-white hover:border-slate-500"
              >
                {copiedLinkId === inc.id ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Link2 className="w-3.5 h-3.5" />}
                {copiedLinkId === inc.id ? 'Скопировано' : 'Ссылка'}
              </button>
              <button
                type="button"
                title="Скопировать подробности в задачу"
                onClick={() => void copyTask(inc)}
                className="self-start shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium text-slate-300 bg-slate-950 border border-slate-700 hover:text-white hover:border-slate-500"
              >
                {copiedId === inc.id ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <ClipboardCopy className="w-3.5 h-3.5" />}
                {copiedId === inc.id ? 'Скопировано' : 'В задачу'}
              </button>
              {inc.tracker_issue_url && (
                <a
                  href={inc.tracker_issue_url}
                  target="_blank"
                  rel="noreferrer"
                  title="Открыть задачу в Яндекс Трекере"
                  className="self-start shrink-0 inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-medium text-amber-200 bg-slate-950 border border-amber-500/40 hover:border-amber-400"
                >
                  {inc.tracker_issue_key || 'Трекер'}
                </a>
              )}
            </div>
          ))}
        </div>
      )}

      {selected && (
        <IncidentDetailModal
          incident={selected}
          onClose={() => onCloseIncident()}
          onUpdated={(u) => {
            setSelected(u);
            setIncidents((prev) => prev.map((x) => (x.id === u.id ? u : x)));
            api.getIncidentStats(projectId, source).then(setStats);
          }}
          onDeleted={(id) => {
            setSelected(null);
            onCloseIncident(true);
            setSelectedIds((prev) => {
              const next = new Set(prev);
              next.delete(id);
              return next;
            });
            setIncidents((prev) => prev.filter((x) => x.id !== id));
            api.getIncidentStats(projectId, source).then(setStats);
          }}
        />
      )}
    </div>
  );
}

function StatCard({ label, value, accent }: { label: string; value: number; accent: string }) {
  return (
    <div className="p-4 rounded-xl bg-slate-900 border border-slate-800">
      <div className="text-xs text-slate-400">{label}</div>
      <div className={`text-2xl font-bold mt-1 ${accent}`}>{value}</div>
    </div>
  );
}
