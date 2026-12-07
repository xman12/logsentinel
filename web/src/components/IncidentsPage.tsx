import { useCallback, useEffect, useRef, useState } from 'react';
import { AlertCircle, CheckCircle2, RefreshCw, Search, ShieldAlert } from 'lucide-react';
import { api } from '../api';
import type { Incident, IncidentStats, Project } from '../types';
import { CategoryLabel, formatTime, SeverityBadge, StatusBadge } from './badges';
import { IncidentDetailModal } from './IncidentDetailModal';

const AUTO_REFRESH_STORAGE_KEY = 'logsentinel.incidents.autoRefreshSec';

export function IncidentsPage() {
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [stats, setStats] = useState<IncidentStats | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [loading, setLoading] = useState(true);
  const [selected, setSelected] = useState<Incident | null>(null);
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

  const inFlightRef = useRef(false);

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
          }),
          api.getIncidentStats(projectId),
          api.listProjects(),
        ]);
        setIncidents(incList);
        setStats(st);
        setProjects(projs);
        setLastUpdated(new Date());
        // Keep open detail modal in sync (e.g. while an incident transitions from analyzing -> open)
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
    [projectId, status, severity, needsAction, search]
  );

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
      </div>

      {/* List */}
      {incidents.length === 0 ? (
        <div className="p-12 rounded-xl bg-slate-900/60 border border-slate-800 text-center space-y-2">
          <ShieldAlert className="w-10 h-10 text-slate-600 mx-auto" />
          <div className="text-slate-300 font-medium">Инцидентов пока нет</div>
          <p className="text-xs text-slate-500 max-w-md mx-auto">
            Настройте подключение к Grafana и LLM-профиль во вкладке «Подключения», добавьте проект с GitLab-репозиторием и запустите сканирование или протестируйте анализ лога вручную.
          </p>
        </div>
      ) : (
        <div className="space-y-2.5">
          {incidents.map((inc) => (
            <button
              key={inc.id}
              onClick={() => setSelected(inc)}
              className="w-full text-left p-4 rounded-xl bg-slate-900 hover:bg-slate-800/80 border border-slate-800 hover:border-slate-700 transition flex flex-col gap-2"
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

              <div className="text-[11px] font-mono text-slate-500 truncate bg-slate-950/80 px-2.5 py-1.5 rounded border border-slate-800/80">
                {inc.raw_log}
              </div>
            </button>
          ))}
        </div>
      )}

      {selected && (
        <IncidentDetailModal
          incident={selected}
          onClose={() => setSelected(null)}
          onUpdated={(u) => {
            setSelected(u);
            setIncidents((prev) => prev.map((x) => (x.id === u.id ? u : x)));
            api.getIncidentStats(projectId).then(setStats);
          }}
          onDeleted={(id) => {
            setSelected(null);
            setIncidents((prev) => prev.filter((x) => x.id !== id));
            api.getIncidentStats(projectId).then(setStats);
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
