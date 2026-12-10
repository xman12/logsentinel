import { useEffect, useState, type FormEvent } from 'react';
import { ExternalLink, Loader2, Search, Waypoints } from 'lucide-react';
import { api } from '../api';
import type { GrafanaConnection, LokiDatasource, TraceDetail, TraceLogLink, TraceSearchResult } from '../types';
import { formatTime } from './badges';

function formatDuration(ms: number): string {
  if (!Number.isFinite(ms)) return '—';
  if (ms < 1) return `${ms.toFixed(2)} мс`;
  if (ms < 1000) return `${ms.toFixed(ms < 10 ? 1 : 0)} мс`;
  return `${(ms / 1000).toFixed(2)} с`;
}

export function TracesPage() {
  const [connections, setConnections] = useState<GrafanaConnection[]>([]);
  const [grafanaId, setGrafanaId] = useState('');
  const [datasources, setDatasources] = useState<LokiDatasource[]>([]);
  const [uid, setUid] = useState('');
  const [services, setServices] = useState<string[]>([]);
  const [operations, setOperations] = useState<string[]>([]);
  const [service, setService] = useState('');
  const [operation, setOperation] = useState('');
  const [tags, setTags] = useState('');
  const [traceId, setTraceId] = useState('');
  const [errorsOnly, setErrorsOnly] = useState(false);
  const [lookback, setLookback] = useState(60);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [result, setResult] = useState<TraceSearchResult | null>(null);
  const [open, setOpen] = useState<TraceDetail | null>(null);
  const [loadingTrace, setLoadingTrace] = useState('');
  const [linkedLogs, setLinkedLogs] = useState<TraceLogLink | null>(null);
  const [logsBusy, setLogsBusy] = useState(false);

  useEffect(() => {
    api.listGrafana().then((list) => {
      setConnections(list);
      if (list.length > 0) setGrafanaId(list[0].id);
    });
  }, []);

  useEffect(() => {
    if (!grafanaId) return;
    setDatasources([]);
    setUid('');
    api
      .listJaegerDatasources(grafanaId)
      .then((ds) => {
        setDatasources(ds);
        if (ds.length > 0) setUid(ds[0].uid);
      })
      .catch((e) => setErr((e as Error).message));
  }, [grafanaId]);

  useEffect(() => {
    if (!grafanaId || !uid) return;
    setServices([]);
    setService('');
    api
      .listJaegerServices(grafanaId, uid)
      .then(setServices)
      .catch((e) => setErr((e as Error).message));
  }, [grafanaId, uid]);

  useEffect(() => {
    if (!grafanaId || !uid || !service) {
      setOperations([]);
      setOperation('');
      return;
    }
    api
      .listJaegerOperations(grafanaId, uid, service)
      .then(setOperations)
      .catch(() => setOperations([]));
  }, [grafanaId, uid, service]);

  const search = async (e?: FormEvent) => {
    e?.preventDefault();
    if (!grafanaId || !uid) return;
    if (!traceId.trim() && !service) return;
    setBusy(true);
    setErr('');
    setOpen(null);
    try {
      const res = await api.searchJaegerTraces(grafanaId, uid, {
        trace_id: traceId.trim() || undefined,
        service: traceId.trim() ? undefined : service,
        operation: operation || undefined,
        tags: tags.trim() || undefined,
        lookback_minutes: lookback,
        limit: 20,
        errors_only: errorsOnly,
      });
      setResult(res);
      if (!res.ok) setErr(res.error || 'Ошибка поиска трейсов');
      if (res.trace) {
        setOpen(res.trace);
        void loadLinkedLogs(res.trace.trace_id);
      }
    } catch (error) {
      setResult(null);
      setErr((error as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const loadLinkedLogs = async (id: string) => {
    if (!grafanaId) return;
    setLogsBusy(true);
    try {
      const link = await api.correlateTraceLogs(grafanaId, id, lookback);
      setLinkedLogs(link);
    } catch (error) {
      setErr((error as Error).message);
    } finally {
      setLogsBusy(false);
    }
  };

  const openTrace = async (id: string) => {
    if (!grafanaId || !uid) return;
    setLoadingTrace(id);
    setErr('');
    setLinkedLogs(null);
    try {
      const detail = await api.getJaegerTrace(grafanaId, uid, id);
      setOpen(detail);
      void loadLinkedLogs(detail.trace_id || id);
    } catch (error) {
      setErr((error as Error).message);
    } finally {
      setLoadingTrace('');
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold text-slate-100 flex items-center gap-2">
          <Waypoints className="w-6 h-6 text-indigo-400" /> Трейсы Jaeger
        </h1>
        <p className="text-sm text-slate-400 mt-0.5">
          Поиск трейсов через Jaeger datasource в Grafana: по сервису, операции, тегам или trace ID.
        </p>
      </div>

      <form onSubmit={search} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-3">
        <div className="flex flex-wrap gap-3">
          <select
            value={grafanaId}
            onChange={(e) => setGrafanaId(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
          >
            <option value="">Grafana</option>
            {connections.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
          <select
            value={uid}
            onChange={(e) => setUid(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 min-w-[160px]"
          >
            <option value="">Jaeger datasource</option>
            {datasources.map((ds) => (
              <option key={ds.uid} value={ds.uid}>
                {ds.name}
              </option>
            ))}
          </select>
          <select
            value={lookback}
            onChange={(e) => setLookback(Number(e.target.value))}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
          >
            <option value={15}>15 мин</option>
            <option value={60}>1 час</option>
            <option value={360}>6 часов</option>
            <option value={1440}>24 часа</option>
            <option value={4320}>3 дня</option>
          </select>
          <label className="inline-flex items-center gap-2 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={errorsOnly}
              onChange={(e) => setErrorsOnly(e.target.checked)}
              className="rounded border-slate-600 bg-slate-950 text-indigo-500"
            />
            Только с ошибками
          </label>
        </div>

        <div className="flex flex-wrap gap-3">
          <select
            value={service}
            onChange={(e) => setService(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 min-w-[180px]"
          >
            <option value="">Сервис</option>
            {services.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
          <select
            value={operation}
            onChange={(e) => setOperation(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 min-w-[180px]"
          >
            <option value="">Операция: любая</option>
            {operations.map((op) => (
              <option key={op} value={op}>
                {op}
              </option>
            ))}
          </select>
          <input
            value={tags}
            onChange={(e) => setTags(e.target.value)}
            placeholder="теги: http.status_code=500, error=true"
            className="flex-1 min-w-[220px] px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100"
          />
        </div>

        <div className="flex gap-2">
          <input
            value={traceId}
            onChange={(e) => setTraceId(e.target.value)}
            placeholder="или Trace ID напрямую"
            className="flex-1 px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono text-slate-100"
          />
          <button
            type="submit"
            disabled={busy || !uid || (!traceId.trim() && !service)}
            className="inline-flex items-center gap-2 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
          >
            {busy ? <Loader2 className="w-4 h-4 animate-spin" /> : <Search className="w-4 h-4" />}
            Найти
          </button>
        </div>
        {grafanaId && datasources.length === 0 && (
          <p className="text-xs text-amber-300/90">
            В этом подключении Grafana нет datasource с типом jaeger. Tempo этим экраном не ищется.
          </p>
        )}
      </form>

      {err && (
        <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 text-sm">{err}</div>
      )}

      {result?.ok && (
        <div className="space-y-2">
          <div className="text-sm text-slate-400">Найдено трейсов: {result.traces?.length ?? 0}</div>
          {(result.traces || []).map((tr) => (
            <button
              key={tr.trace_id}
              type="button"
              onClick={() => openTrace(tr.trace_id)}
              className={`w-full text-left p-3 rounded-xl border ${
                open?.trace_id === tr.trace_id
                  ? 'bg-slate-800 border-indigo-500/50'
                  : 'bg-slate-900 border-slate-800 hover:border-slate-700'
              }`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <span className={tr.has_error ? 'text-rose-300 font-medium' : 'text-emerald-300'}>
                    {tr.has_error ? 'error' : 'ok'}
                  </span>
                  <span className="text-slate-100 font-medium">
                    {tr.root_service || '—'} <span className="text-slate-500">/</span> {tr.root_operation || '—'}
                  </span>
                  <span className="text-xs text-slate-400">{formatDuration(tr.duration_ms)}</span>
                  <span className="text-xs text-slate-500">{tr.span_count} spans</span>
                </div>
                <span className="text-xs text-slate-500">{formatTime(tr.start_time)}</span>
              </div>
              <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-slate-500">
                <span className="font-mono">{tr.trace_id}</span>
                {tr.services?.length > 0 && <span>{tr.services.join(' → ')}</span>}
                {loadingTrace === tr.trace_id && <Loader2 className="w-3 h-3 animate-spin" />}
              </div>
              {tr.error_message && <p className="mt-1 text-xs text-rose-200/80">{tr.error_message}</p>}
            </button>
          ))}
          {(result.traces || []).length === 0 && (
            <div className="p-8 rounded-xl bg-slate-900 border border-slate-800 text-center text-sm text-slate-400">
              Трейсов за выбранное окно нет
            </div>
          )}
        </div>
      )}

      {open && (
        <section className="rounded-xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div className="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-3">
            <div>
              <div className="text-sm font-semibold text-slate-100">
                {open.root_service} / {open.root_operation}
              </div>
              <div className="text-[11px] font-mono text-slate-500">{open.trace_id}</div>
            </div>
            {open.explore_url && (
              <a
                href={open.explore_url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 text-xs text-indigo-300 hover:text-indigo-200"
              >
                Grafana <ExternalLink className="w-3.5 h-3.5" />
              </a>
            )}
          </div>
          <div className="divide-y divide-slate-800/80">
            {open.spans.map((sp) => (
              <div key={sp.span_id} className="px-4 py-2.5" style={{ paddingLeft: 16 + sp.depth * 16 }}>
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <span className={sp.has_error ? 'text-rose-300' : 'text-slate-200'}>
                    {sp.service || '—'}
                  </span>
                  <span className="text-slate-400">{sp.operation}</span>
                  <span className="text-xs text-slate-500">{formatDuration(sp.duration_ms)}</span>
                  <span className="text-[11px] text-slate-600">+{formatDuration(sp.start_offset_ms)}</span>
                </div>
                {sp.tags && (
                  <div className="mt-1 flex flex-wrap gap-1.5">
                    {Object.entries(sp.tags).map(([k, v]) => (
                      <span key={k} className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-400">
                        {k}={v}
                      </span>
                    ))}
                  </div>
                )}
                {sp.logs?.map((line, i) => (
                  <div key={i} className="mt-1 text-[11px] font-mono text-slate-500 break-all">
                    {line}
                  </div>
                ))}
              </div>
            ))}
          </div>
          <div className="border-t border-slate-800 px-4 py-3 space-y-2">
            <div className="text-xs font-semibold uppercase tracking-wide text-slate-500">
              Логи с этим trace ID
              {logsBusy && <Loader2 className="inline w-3 h-3 ml-2 animate-spin" />}
            </div>
            {(linkedLogs?.projects || []).every((p) => p.entries.length === 0 && !p.error) && !logsBusy && (
              <p className="text-xs text-slate-500">
                В проектах этого подключения Grafana за выбранное окно строк с trace ID нет.
              </p>
            )}
            {(linkedLogs?.projects || []).map((project) => (
              <div key={project.project_id} className="space-y-1">
                <div className="text-xs text-slate-300">
                  {project.project_name}
                  <span className="text-slate-500"> · {project.entries.length}</span>
                </div>
                {project.error && <div className="text-[11px] text-amber-300/90">{project.error}</div>}
                {project.entries.slice(0, 8).map((entry, i) => (
                  <div key={i} className="text-[11px] font-mono text-slate-400 break-all">
                    <span className="text-slate-600 mr-2">{formatTime(entry.timestamp)}</span>
                    {entry.line}
                  </div>
                ))}
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
