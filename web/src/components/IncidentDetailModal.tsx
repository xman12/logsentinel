import { useEffect, useState } from 'react';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ClipboardCopy,
  Code2,
  ExternalLink,
  EyeOff,
  GitBranch,
  Link2,
  ListPlus,
  RefreshCw,
  RotateCcw,
  Terminal,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import { copyIncidentLink, incidentUrl } from '../incidentRoute';
import { copyIncidentTask } from '../incidentTask';
import type { Incident, IncidentStatus } from '../types';
import { CategoryLabel, formatTime, SeverityBadge, StatusBadge } from './badges';
import { MetricChart } from './MetricChart';
import { TraceCorrelation } from './TraceCorrelation';

interface Props {
  incident: Incident;
  onClose: () => void;
  onUpdated: (updated: Incident) => void;
  onDeleted: (id: string) => void;
}

export function IncidentDetailModal({ incident, onClose, onUpdated, onDeleted }: Props) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [showSteps, setShowSteps] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copiedLink, setCopiedLink] = useState(false);

  useEffect(() => {
    if (incident.fix_status !== 'running') return;
    const timer = window.setInterval(() => {
      void api.getIncident(incident.id).then(onUpdated).catch(() => {});
    }, 3000);
    return () => window.clearInterval(timer);
  }, [incident.id, incident.fix_status, onUpdated]);

  const startFix = async () => {
    const where = incident.fix_branch
      ? `Уже есть ветка ${incident.fix_branch}. Создать ещё одну?`
      : 'Агент выберет репозиторий: если лог связан с другим проектом, ветка будет создана там. Текущая ветка репозитория не переключится.';
    if (!confirm(where)) return;
    setBusy(true);
    setErr('');
    try {
      const updated = await api.startIncidentFix(incident.id);
      onUpdated(updated);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const createInTracker = async () => {
    if (
      incident.tracker_issue_key &&
      !confirm(`Уже есть задача ${incident.tracker_issue_key}. Создать ещё одну?`)
    ) {
      return;
    }
    setBusy(true);
    setErr('');
    try {
      const updated = await api.createTrackerIssue(incident.id);
      onUpdated(updated);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const copyTask = async () => {
    setErr('');
    const ok = await copyIncidentTask(incident);
    if (!ok) {
      setErr('Не удалось скопировать. Разрешите доступ к буферу обмена и повторите.');
      return;
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 2000);
  };

  const copyLink = async () => {
    setErr('');
    const ok = await copyIncidentLink(incident.id);
    if (!ok) {
      setErr('Не удалось скопировать ссылку. Разрешите доступ к буферу обмена и повторите.');
      return;
    }
    setCopiedLink(true);
    window.setTimeout(() => setCopiedLink(false), 2000);
  };

  const changeStatus = async (status: IncidentStatus) => {
    setBusy(true);
    setErr('');
    try {
      const updated = await api.updateIncidentStatus(incident.id, status);
      onUpdated(updated);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const reanalyze = async () => {
    setBusy(true);
    setErr('');
    try {
      const updated = await api.reanalyzeIncident(incident.id);
      onUpdated(updated);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!confirm('Удалить инцидент? Если ошибка повторится в Loki, он будет проанализирован заново.')) return;
    setBusy(true);
    try {
      await api.deleteIncident(incident.id);
      onDeleted(incident.id);
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/70 backdrop-blur-xs">
      <div className="w-full max-w-4xl bg-slate-900 border-l border-slate-800 h-full overflow-y-auto flex flex-col">
        {/* Header */}
        <div className="sticky top-0 z-10 bg-slate-900/95 backdrop-blur border-b border-slate-800 px-6 py-4 flex items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2 mb-1.5">
              <SeverityBadge severity={incident.severity} />
              <StatusBadge status={incident.status} />
              <CategoryLabel category={incident.category} />
              {incident.project_name && (
                <span className="text-xs text-slate-400">Проект: {incident.project_name}</span>
              )}
              <span className="text-xs text-slate-500">
                Повторений: <strong className="text-slate-300">{incident.occurrences}</strong>
              </span>
            </div>
            <h2 className="text-lg font-semibold text-slate-100 leading-snug">
              {incident.summary || 'Инцидент без заголовка'}
            </h2>
            <a
              href={incidentUrl(incident.id)}
              className="mt-1.5 inline-flex max-w-full items-center gap-1.5 text-xs text-sky-400 hover:text-sky-300"
              title="Постоянная ссылка на этот инцидент"
            >
              <Link2 className="w-3.5 h-3.5 shrink-0" />
              <span className="truncate">{incidentUrl(incident.id)}</span>
            </a>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-slate-100 hover:bg-slate-800"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        {/* Body */}
        <div className="p-6 space-y-6 flex-1">
          {err && (
            <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 text-sm">
              {err}
            </div>
          )}

          {/* Action Verdict Banner */}
          <div
            className={`p-4 rounded-xl border flex items-center justify-between gap-4 ${
              incident.needs_action
                ? 'bg-red-500/10 border-red-500/30'
                : 'bg-emerald-500/10 border-emerald-500/30'
            }`}
          >
            <div className="flex items-center gap-3">
              {incident.needs_action ? (
                <AlertTriangle className="w-6 h-6 text-red-400 shrink-0" />
              ) : (
                <CheckCircle2 className="w-6 h-6 text-emerald-400 shrink-0" />
              )}
              <div>
                <div className="font-semibold text-sm">
                  {incident.needs_action
                    ? 'Требуется реакция команды'
                    : 'Срочной реакции не требуется (шум или ожидаемая ошибка)'}
                </div>
                <div className="text-xs text-slate-400 mt-0.5">
                  Уверенность модели: {Math.round((incident.confidence || 0) * 100)}%
                  {incident.llm_model_used && ` • Модель: ${incident.llm_model_used}`}
                  {incident.analyzed_at && ` • Проанализировано: ${formatTime(incident.analyzed_at)}`}
                  {(incident.llm_total_tokens || 0) > 0 && (
                    <>
                      {' '}
                      • Токены: {incident.llm_total_tokens?.toLocaleString('ru-RU')}
                      {incident.llm_calls ? ` / ${incident.llm_calls} вызов.` : ''}
                      {incident.llm_tokens_estimated ? ' (оценка)' : ''}
                    </>
                  )}
                  {incident.agent_steps?.some((st) => st.tool === 'context_compact' || st.tool === 'контекст') && (
                    <span className="ml-1.5 inline-flex items-center px-1.5 py-0.5 rounded text-[10px] font-mono bg-cyan-500/15 text-cyan-300 border border-cyan-500/30">
                      контекст сжат
                    </span>
                  )}
                </div>
              </div>
            </div>
          </div>

          {incident.analysis_error && (
            <div className="p-4 rounded-xl bg-rose-950/60 border border-rose-500/40 text-sm text-rose-200">
              <div className="font-semibold mb-1">Ошибка при анализе LLM</div>
              <pre className="whitespace-pre-wrap text-xs font-mono">{incident.analysis_error}</pre>
            </div>
          )}

          {/* Actions toolbar */}
          <div className="flex flex-wrap items-center gap-2">
            {incident.status !== 'resolved' && (
              <button
                disabled={busy}
                onClick={() => changeStatus('resolved')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-emerald-600 hover:bg-emerald-500 text-white disabled:opacity-50"
              >
                <CheckCircle2 className="w-4 h-4" /> Решено
              </button>
            )}
            {incident.status !== 'ignored' && (
              <button
                disabled={busy}
                onClick={() => changeStatus('ignored')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-700 hover:bg-slate-600 text-slate-200 disabled:opacity-50"
              >
                <EyeOff className="w-4 h-4" /> Игнорировать шум
              </button>
            )}
            {incident.status !== 'open' && (
              <button
                disabled={busy}
                onClick={() => changeStatus('open')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
              >
                <RotateCcw className="w-4 h-4" /> Вернуть в открытые
              </button>
            )}
            <button
              disabled={busy}
              onClick={reanalyze}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 disabled:opacity-50"
            >
              <RefreshCw className={`w-4 h-4 ${busy ? 'animate-spin' : ''}`} /> Переанализировать
            </button>
            <button
              type="button"
              onClick={() => void copyLink()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700"
            >
              {copiedLink ? <Check className="w-4 h-4 text-emerald-400" /> : <Link2 className="w-4 h-4" />}
              {copiedLink ? 'Ссылка скопирована' : 'Скопировать ссылку'}
            </button>
            <button
              type="button"
              onClick={() => void copyTask()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
            >
              {copied ? <Check className="w-4 h-4" /> : <ClipboardCopy className="w-4 h-4" />}
              {copied ? 'Скопировано' : 'Скопировать в задачу'}
            </button>
            {incident.tracker_issue_url && (
              <a
                href={incident.tracker_issue_url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-amber-200 border border-amber-500/40"
              >
                <ExternalLink className="w-4 h-4" /> {incident.tracker_issue_key || 'Задача в Трекере'}
              </a>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => void createInTracker()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-amber-600 hover:bg-amber-500 text-white disabled:opacity-50"
            >
              <ListPlus className="w-4 h-4" />
              {incident.tracker_issue_key ? 'Ещё задача в Трекере' : 'Создать в Трекере'}
            </button>
            {incident.fix_url && (
              <a
                href={incident.fix_url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-emerald-200 border border-emerald-500/40"
              >
                <GitBranch className="w-4 h-4" /> {incident.fix_branch}
              </a>
            )}
            <button
              type="button"
              disabled={busy || incident.fix_status === 'running'}
              onClick={() => void startFix()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-emerald-700 hover:bg-emerald-600 text-white disabled:opacity-50"
            >
              <GitBranch className={`w-4 h-4 ${incident.fix_status === 'running' ? 'animate-pulse' : ''}`} />
              {incident.fix_status === 'running' ? 'Агент правит ветку…' : 'Исправить в ветке'}
            </button>
            <button
              disabled={busy}
              onClick={remove}
              className="ml-auto inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium text-rose-400 hover:bg-rose-500/10 disabled:opacity-50"
            >
              <Trash2 className="w-4 h-4" /> Удалить
            </button>
          </div>

          {(incident.fix_status === 'running' || incident.fix_status === 'done' || incident.fix_status === 'error') && (
            <div
              className={`p-4 rounded-xl border text-sm ${
                incident.fix_status === 'error'
                  ? 'bg-rose-950/60 border-rose-500/40 text-rose-200'
                  : incident.fix_status === 'running'
                    ? 'bg-emerald-950/40 border-emerald-500/30 text-emerald-100'
                    : 'bg-slate-900 border-slate-700 text-slate-200'
              }`}
            >
              <div className="font-semibold">
                {incident.fix_status === 'running' && 'Агент работает'}
                {incident.fix_status === 'done' && (incident.fix_branch || 'Исправление закоммичено')}
                {incident.fix_status === 'error' && 'Исправление не удалось'}
              </div>
              {incident.fix_status === 'running' && (
                <div className="mt-1 text-[11px] text-emerald-200/80">Ход обновляется каждые несколько секунд</div>
              )}
              {incident.fix_error && (
                <p className="mt-2 whitespace-pre-wrap text-sm font-medium">{incident.fix_error}</p>
              )}
              {incident.fix_commit && (
                <div className="mt-1 text-xs font-mono text-slate-400">{incident.fix_commit.slice(0, 12)}</div>
              )}
              {incident.fix_summary && (
                <pre className="mt-2 max-h-80 overflow-y-auto whitespace-pre-wrap text-xs text-slate-200 font-sans">
                  {incident.fix_summary}
                </pre>
              )}
            </div>
          )}

          {/* Metric Chart (for graph anomaly incidents) */}
          {incident.metric_data && (
            <section className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
                График аномалии (Prometheus)
              </h3>
              <MetricChart snapshot={incident.metric_data} triggered={true} />
            </section>
          )}

          {/* Root Cause */}
          <section className="space-y-2">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
              Разбор причины (Root Cause)
            </h3>
            <div className="p-4 rounded-xl bg-slate-950/70 border border-slate-800 text-sm text-slate-200 whitespace-pre-wrap leading-relaxed">
              {incident.root_cause || 'Причина пока не определена.'}
            </div>
          </section>

          {/* Recommended actions */}
          {incident.recommended_actions && incident.recommended_actions.length > 0 && (
            <section className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
                Как реагировать (Рекомендации)
              </h3>
              <ul className="space-y-2">
                {incident.recommended_actions.map((act, idx) => (
                  <li
                    key={idx}
                    className="p-3 rounded-lg bg-slate-950/70 border border-slate-800 text-sm text-slate-200 flex items-start gap-2.5"
                  >
                    <span className="inline-flex items-center justify-center w-5 h-5 rounded-full bg-indigo-500/20 text-indigo-300 text-xs font-semibold shrink-0 mt-0.5">
                      {idx + 1}
                    </span>
                    <span>{act}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {/* Code Evidence */}
          {incident.evidence && incident.evidence.length > 0 && (
            <section className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400 flex items-center gap-1.5">
                <Code2 className="w-4 h-4" /> Найденные места в репозитории GitLab
              </h3>
              <div className="space-y-2">
                {incident.evidence.map((ev, idx) => (
                  <div
                    key={idx}
                    className="p-3.5 rounded-lg bg-slate-950/70 border border-slate-800 flex flex-col gap-1"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <code className="text-xs text-indigo-300 font-mono">
                        {ev.file_path}
                        {ev.start_line
                          ? `:${ev.start_line}${ev.end_line && ev.end_line > ev.start_line ? `-${ev.end_line}` : ''}`
                          : ''}
                      </code>
                      {ev.gitlab_url && (
                        <a
                          href={ev.gitlab_url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 text-xs text-sky-400 hover:text-sky-300"
                        >
                          Открыть в GitLab <ExternalLink className="w-3.5 h-3.5" />
                        </a>
                      )}
                    </div>
                    {ev.commit_sha && (
                      <div className="text-xs text-amber-300/90 font-mono">Commit: {ev.commit_sha}</div>
                    )}
                    <p className="text-xs text-slate-300">{ev.reason}</p>
                  </div>
                ))}
              </div>
            </section>
          )}

          {/* Raw Error Log */}
          <section className="space-y-2">
            <div className="flex items-center justify-between">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
                Исходный лог ошибки
              </h3>
              <span className="text-xs text-slate-500">
                Первый раз: {formatTime(incident.first_seen_at)} • Последний: {formatTime(incident.last_seen_at)}
              </span>
            </div>
            <pre className="p-4 rounded-xl bg-black/60 border border-slate-800 text-xs font-mono text-rose-200 overflow-x-auto whitespace-pre-wrap">
              {incident.raw_log}
            </pre>
            <TraceCorrelation
              projectId={incident.project_id}
              rawLog={[incident.raw_log, ...(incident.context_logs || []).map((e) => e.line)].join('\n')}
              labels={incident.labels}
            />
            {incident.labels && Object.keys(incident.labels).length > 0 && (
              <div className="flex flex-wrap gap-1.5 pt-1">
                {Object.entries(incident.labels).map(([k, v]) => (
                  <span
                    key={k}
                    className="px-2 py-0.5 rounded text-[11px] font-mono bg-slate-800 text-slate-300 border border-slate-700"
                  >
                    {k}={v}
                  </span>
                ))}
              </div>
            )}
          </section>

          {/* Context Logs */}
          {incident.context_logs && incident.context_logs.length > 0 && (
            <section className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
                Контекстные строки из Loki ({incident.context_logs.length})
              </h3>
              <div className="p-3 rounded-xl bg-black/50 border border-slate-800 text-xs font-mono text-slate-300 overflow-x-auto max-h-64 overflow-y-auto space-y-1">
                {incident.context_logs.map((entry, idx) => (
                  <div key={idx} className="leading-snug">
                    <span className="text-slate-500 mr-2">[{formatTime(entry.timestamp)}]</span>
                    <span className="whitespace-pre-wrap break-all">{entry.line}</span>
                  </div>
                ))}
              </div>
            </section>
          )}

          {/* Agent steps */}
          {incident.agent_steps && incident.agent_steps.length > 0 && (
            <section className="space-y-2">
              <button
                onClick={() => setShowSteps((v) => !v)}
                className="inline-flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-slate-400 hover:text-slate-200"
              >
                <Terminal className="w-4 h-4" />
                Шаги расследования агента ({incident.agent_steps.length}) — {showSteps ? 'скрыть' : 'показать'}
              </button>
              {showSteps && (
                <div className="space-y-2">
                  {incident.agent_steps.map((st, idx) => (
                    <div key={idx} className="p-3 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono">
                      <div className="text-indigo-300 font-semibold">
                        #{idx + 1} {st.tool}({st.input})
                      </div>
                      <pre className="mt-1 text-slate-400 whitespace-pre-wrap overflow-x-auto">
                        {st.output_preview}
                      </pre>
                    </div>
                  ))}
                </div>
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  );
}
