import { useState } from 'react';
import { Loader2, Sparkles, Waypoints } from 'lucide-react';
import { api } from '../api';
import type { Incident, TraceDetail, TraceLogLink } from '../types';
import { correlationLabel } from '../traceId';
import { SeverityBadge, formatTime } from './badges';
import { TraceView } from './TraceView';

function LogLine({ time, line }: { time?: string; line: string }) {
  const [full, setFull] = useState(false);
  const preview = logPreview(line);
  const long = preview !== line;
  return (
    <div className="text-[11px] font-mono text-slate-400">
      <button type="button" onClick={() => long && setFull((v) => !v)} className="text-left break-all">
        <span className="text-slate-600 mr-2">{formatTime(time)}</span>
        {full ? line : preview}
      </button>
    </div>
  );
}

function logPreview(line: string): string {
  const trimmed = line.trim();
  if (trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed) as Record<string, unknown>;
      const message = parsed.message ?? parsed.msg ?? parsed.error;
      const channel = parsed.channel;
      if (typeof message === 'string' && message) {
        return [typeof channel === 'string' ? channel : '', message].filter(Boolean).join(' · ');
      }
    } catch {
      /* raw line */
    }
  }
  return trimmed.length > 220 ? `${trimmed.slice(0, 220)}…` : trimmed;
}

function analysisText(log: string, trace: TraceDetail): string {
  const spans = trace.spans.slice(0, 30).map((sp) => {
    const tags = sp.tags
      ? Object.entries(sp.tags)
          .slice(0, 4)
          .map(([k, v]) => `${k}=${v}`)
          .join(' ')
      : '';
    return `${'  '.repeat(sp.depth)}${sp.service} ${sp.operation} ${Math.round(sp.duration_ms)}ms${
      sp.has_error ? ' ERROR' : ''
    }${tags ? ' ' + tags : ''}`;
  });
  return [
    log,
    '',
    `### Jaeger trace ${trace.trace_id}`,
    `root: ${trace.root_service} ${trace.root_operation} ${Math.round(trace.duration_ms)}ms${
      trace.has_error ? ' ERROR' : ''
    }`,
    trace.error_message ? `error: ${trace.error_message}` : '',
    ...spans,
  ]
    .filter(Boolean)
    .join('\n');
}

export function TraceCorrelation({
  projectId,
  rawLog,
  labels,
}: {
  projectId: string;
  rawLog: string;
  labels?: Record<string, string>;
}) {
  const label = correlationLabel(rawLog, labels);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [link, setLink] = useState<TraceLogLink | null>(null);
  const [err, setErr] = useState('');
  const [verdict, setVerdict] = useState<Incident | null>(null);
  const [analyzing, setAnalyzing] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);

  if (!label || !projectId) return null;

  const load = async () => {
    setOpen(true);
    if (link || busy) return;
    setBusy(true);
    setErr('');
    try {
      const res = await api.correlateProjectLog(projectId, {
        raw_log: rawLog,
        labels,
        lookback_minutes: 360,
      });
      setLink(res);
      if (res.error && !res.trace) setErr(res.error);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const analyze = async () => {
    if (!link?.trace) return;
    setAnalyzing(true);
    setErr('');
    try {
      const inc = await api.analyzeManualLog(projectId, {
        raw_log: analysisText(rawLog, link.trace),
        labels,
        save_incident: false,
      });
      setVerdict(inc);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setAnalyzing(false);
    }
  };

  const logs = link?.projects?.[0];

  return (
    <div className="rounded-xl border border-indigo-500/30 bg-indigo-500/5 p-3 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={load}
          className="inline-flex items-center gap-1.5 text-xs font-medium text-indigo-200 hover:text-white"
        >
          <Waypoints className="w-3.5 h-3.5" />
          {label}
        </button>
        {link?.trace && (
          <button
            type="button"
            disabled={analyzing}
            onClick={analyze}
            className="inline-flex items-center gap-1 text-xs text-indigo-200 hover:text-white disabled:opacity-50"
          >
            {analyzing ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Sparkles className="w-3.5 h-3.5" />}
            Разобрать вместе с трейсом
          </button>
        )}
      </div>
      {open && busy && <div className="text-xs text-slate-400">Ищем трейс и логи…</div>}
      {err && <div className="text-xs text-rose-300">{err}</div>}
      {link && (
        <div className="text-[11px] text-slate-400">
          {link.match_by === 'tag' && `Jaeger найден по тегу ${link.match_value}. `}
          {link.match_by === 'operation' && `Jaeger найден по операции ${link.match_value}. `}
          {link.match_by === 'trace_id' && `Совпал Jaeger trace id. `}
          {link.sentry_trace_id &&
            !link.trace &&
            'sentry-trace — это идентификатор Sentry, в Jaeger по нему трейса нет. '}
          {link.attributes && link.attributes.length > 0 && (
            <span className="text-slate-500">
              {link.attributes.map((a) => `${a.key}=${a.value}`).join(' · ')}
            </span>
          )}
        </div>
      )}
      {link?.trace && <TraceView key={link.trace.trace_id} trace={link.trace} />}
      {logs && logs.entries.length > 0 && (
        <div className="space-y-1">
          <button
            type="button"
            onClick={() => setLogsOpen((v) => !v)}
            className="text-[11px] uppercase tracking-wide text-slate-500 hover:text-slate-300"
          >
            Связанные логи ({logs.entries.length}) — {logsOpen ? 'скрыть' : 'показать'}
          </button>
          {logsOpen &&
            logs.entries.slice(0, 8).map((entry, i) => (
              <LogLine key={`${entry.timestamp}-${i}`} time={entry.timestamp} line={entry.line} />
            ))}
        </div>
      )}
      {logs?.error && <div className="text-[11px] text-amber-300/90">{logs.error}</div>}
      {verdict && (
        <div className="text-xs text-slate-300 bg-slate-950 border border-slate-800 rounded-lg p-3 space-y-1">
          <div className="flex items-center gap-2">
            <SeverityBadge severity={verdict.severity} />
            <span className="font-medium text-slate-100">{verdict.summary}</span>
          </div>
          {verdict.root_cause && <p className="text-slate-400">{verdict.root_cause}</p>}
        </div>
      )}
    </div>
  );
}
