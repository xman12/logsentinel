import { useMemo, useState } from 'react';
import { ChevronDown, ChevronRight, ExternalLink } from 'lucide-react';
import type { TraceDetail, TraceSpan } from '../types';
import { formatTime } from './badges';

const TAG_LABEL: Record<string, string> = {
  'http.method': 'Метод',
  'http.request.method': 'Метод',
  'http.status_code': 'HTTP',
  'http.response.status_code': 'HTTP',
  'http.url': 'URL',
  'http.target': 'URL',
  'url.full': 'URL',
  'url.path': 'Путь',
  'db.system': 'База',
  'db.statement': 'SQL',
  'rpc.method': 'RPC',
  'rpc.service': 'RPC-сервис',
  'exception.message': 'Исключение',
  error: 'Ошибка',
  'otel.status_code': 'Статус',
};

const SERVICE_COLORS = [
  'bg-sky-500/15 text-sky-200 border-sky-500/30',
  'bg-violet-500/15 text-violet-200 border-violet-500/30',
  'bg-emerald-500/15 text-emerald-200 border-emerald-500/30',
  'bg-amber-500/15 text-amber-200 border-amber-500/30',
  'bg-fuchsia-500/15 text-fuchsia-200 border-fuchsia-500/30',
  'bg-cyan-500/15 text-cyan-200 border-cyan-500/30',
];

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms)) return '—';
  if (ms < 1) return `${ms.toFixed(2)} мс`;
  if (ms < 1000) return `${ms.toFixed(ms < 10 ? 1 : 0)} мс`;
  return `${(ms / 1000).toFixed(2)} с`;
}

export function TraceView({ trace }: { trace: TraceDetail }) {
  const model = useMemo(() => indexTrace(trace), [trace]);
  const [openIds, setOpenIds] = useState<Set<string>>(() => initialOpen(model));
  const [selectedId, setSelectedId] = useState<string | null>(model.focus?.span_id ?? null);
  const [expanded, setExpanded] = useState(false);

  const selected = selectedId ? model.byId.get(selectedId) : model.focus;
  const errorSpans = model.spans.filter((sp) => sp.has_error);

  const toggle = (id: string) => {
    setOpenIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const reveal = (id: string) => {
    setSelectedId(id);
    setOpenIds((prev) => {
      const next = new Set(prev);
      let parent = model.byId.get(id)?.parent_span_id;
      let guard = 0;
      while (parent && guard++ < 40) {
        next.add(parent);
        parent = model.byId.get(parent)?.parent_span_id;
      }
      return next;
    });
    requestAnimationFrame(() => {
      document.getElementById(`span-${id}`)?.scrollIntoView({ block: 'nearest' });
    });
  };

  const showAll = () => {
    setExpanded(true);
    setOpenIds(new Set(model.spans.map((sp) => sp.span_id)));
  };

  const showPath = () => {
    setExpanded(false);
    setOpenIds(initialOpen(model));
    if (model.focus) setSelectedId(model.focus.span_id);
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={`px-1.5 py-0.5 rounded text-[10px] font-semibold uppercase tracking-wide ${
                trace.has_error
                  ? 'bg-rose-500/15 text-rose-200 border border-rose-500/40'
                  : 'bg-emerald-500/15 text-emerald-200 border border-emerald-500/30'
              }`}
            >
              {trace.has_error ? 'Ошибка' : 'Без ошибок'}
            </span>
            <span className="text-sm font-medium text-slate-100 truncate">
              {trace.root_service || '—'} <span className="text-slate-500">/</span> {trace.root_operation || '—'}
            </span>
          </div>
          <div className="text-[11px] text-slate-500">
            {formatDuration(trace.duration_ms)}
            {' · '}
            {trace.span_count || model.spans.length} span
            {errorSpans.length > 0 && ` · ${errorSpans.length} с ошибкой`}
            {trace.start_time && ` · ${formatTime(trace.start_time)}`}
          </div>
          {trace.services && trace.services.length > 0 && (
            <div className="text-[11px] text-slate-400">
              {trace.services.slice(0, 6).join(' → ')}
              {trace.services.length > 6 ? ` → +${trace.services.length - 6}` : ''}
            </div>
          )}
        </div>
        <div className="flex items-center gap-3 shrink-0">
          <button type="button" onClick={expanded ? showPath : showAll} className="text-[11px] text-slate-400 hover:text-slate-200">
            {expanded ? (trace.has_error ? 'Свернуть к ошибке' : 'Свернуть') : 'Развернуть всё'}
          </button>
          {trace.explore_url && (
            <a
              href={trace.explore_url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200"
            >
              Grafana <ExternalLink className="w-3.5 h-3.5" />
            </a>
          )}
        </div>
      </div>

      {trace.error_message && (
        <div className="text-xs text-rose-100 bg-rose-500/10 border border-rose-500/30 rounded-lg px-3 py-2">
          {trace.error_message}
        </div>
      )}

      {selected && (
        <FocusCard
          span={selected}
          path={breadcrumb(model, selected.span_id)}
          totalMs={trace.duration_ms}
          selfMs={selfTime(model, selected.span_id)}
          primary={selected.span_id === model.focus?.span_id}
        />
      )}

      {errorSpans.length > 1 && (
        <div className="flex flex-wrap gap-1.5">
          {errorSpans.slice(0, 6).map((sp) => (
            <button
              key={sp.span_id}
              type="button"
              onClick={() => reveal(sp.span_id)}
              className={`text-[11px] px-2 py-1 rounded-md border ${
                selectedId === sp.span_id
                  ? 'border-rose-400/60 bg-rose-500/15 text-rose-100'
                  : 'border-slate-700 bg-slate-950 text-slate-300 hover:border-slate-500'
              }`}
            >
              {sp.service || '—'} · {shortOp(sp.operation)}
            </button>
          ))}
        </div>
      )}

      <div className="rounded-lg border border-slate-800 bg-slate-950/60">
        <div className="px-3 py-2 text-[10px] uppercase tracking-wide text-slate-500 border-b border-slate-800">
          Дерево вызовов
          {model.spans.length < (trace.span_count || 0) ? ` · показаны ${model.spans.length} из ${trace.span_count}` : ''}
        </div>
        <div className="max-h-80 overflow-y-auto py-1">
          {model.roots.map((sp) => (
            <SpanRow
              key={sp.span_id}
              span={sp}
              model={model}
              totalMs={trace.duration_ms}
              openIds={openIds}
              selectedId={selectedId}
              onToggle={toggle}
              onSelect={setSelectedId}
            />
          ))}
        </div>
      </div>

      <div className="text-[10px] font-mono text-slate-600 break-all">{trace.trace_id}</div>
    </div>
  );
}

function FocusCard({
  span,
  path,
  totalMs,
  selfMs,
  primary,
}: {
  span: TraceSpan;
  path: string[];
  totalMs: number;
  selfMs: number;
  primary: boolean;
}) {
  const share = totalMs > 0 ? Math.round((span.duration_ms / totalMs) * 100) : 0;
  return (
    <div className={`rounded-lg border px-3 py-2.5 space-y-2 ${span.has_error ? 'border-rose-500/40 bg-rose-500/5' : 'border-slate-700 bg-slate-950/50'}`}>
      <div className="text-[10px] uppercase tracking-wide text-slate-500">
        {primary && span.has_error ? 'Где сломалось' : primary ? 'Самый долгий участок' : 'Выбранный span'}
      </div>
      <div className="text-[11px] text-slate-400 leading-relaxed">
        {path.map((part, i) => (
          <span key={`${part}-${i}`}>
            {i > 0 && <span className="text-slate-600"> → </span>}
            <span className={i === path.length - 1 ? 'text-slate-200' : ''}>{part}</span>
          </span>
        ))}
      </div>
      <div className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-slate-400">
        <span>длительность {formatDuration(span.duration_ms)}</span>
        <span>своя работа {formatDuration(selfMs)}</span>
        <span>{share}% трейса</span>
        <span>старт +{formatDuration(span.start_offset_ms)}</span>
      </div>
      <TagList tags={span.tags} />
      {span.logs && span.logs.length > 0 && (
        <div className="space-y-1">
          {span.logs.map((line, i) => (
            <div key={i} className="text-[11px] font-mono text-slate-300 whitespace-pre-wrap break-all">
              {line}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function SpanRow({
  span,
  model,
  totalMs,
  openIds,
  selectedId,
  onToggle,
  onSelect,
}: {
  span: TraceSpan;
  model: TraceIndex;
  totalMs: number;
  openIds: Set<string>;
  selectedId: string | null;
  onToggle: (id: string) => void;
  onSelect: (id: string) => void;
}) {
  const children = model.children.get(span.span_id) ?? [];
  const open = openIds.has(span.span_id);
  const stats = model.stats.get(span.span_id);
  const brief = span.has_error ? spanBrief(span) : '';
  return (
    <>
      <div id={`span-${span.span_id}`} style={{ paddingLeft: 8 + Math.min(span.depth, 8) * 14 }}>
        <div
          className={`flex items-center gap-1.5 pr-2 py-1 rounded-md ${
            selectedId === span.span_id ? 'bg-slate-800/80' : 'hover:bg-slate-900'
          }`}
        >
          {children.length > 0 ? (
            <button
              type="button"
              onClick={() => onToggle(span.span_id)}
              className="text-slate-500 hover:text-slate-200 shrink-0"
              aria-label={open ? 'Свернуть' : 'Развернуть'}
            >
              {open ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
            </button>
          ) : (
            <span className="w-3.5 shrink-0" />
          )}
          <button type="button" onClick={() => onSelect(span.span_id)} className="flex items-center gap-2 min-w-0 flex-1 text-left">
            <span className={`shrink-0 max-w-[7.5rem] truncate px-1.5 py-0.5 rounded border text-[10px] ${serviceClass(span.service)}`}>
              {span.service || '—'}
            </span>
            <span className={`truncate text-[12px] ${span.has_error ? 'text-rose-200' : 'text-slate-200'}`}>{span.operation || '—'}</span>
            {!open && stats && stats.count > 0 && (
              <span className="shrink-0 text-[10px] text-slate-500">
                {stats.count} внутри{stats.errors > 0 ? ` · ${stats.errors} ош.` : ''}
              </span>
            )}
            <span className="ml-auto shrink-0 flex items-center gap-2">
              <Bar span={span} totalMs={totalMs} />
              <span className={`w-14 text-right text-[11px] tabular-nums ${span.has_error ? 'text-rose-300' : 'text-slate-400'}`}>
                {formatDuration(span.duration_ms)}
              </span>
            </span>
          </button>
        </div>
        {brief && (
          <div className="pl-5 pr-2 pb-1 text-[11px] text-rose-200/80 truncate" title={brief}>
            {brief}
          </div>
        )}
      </div>
      {open &&
        children.map((child) => (
          <SpanRow
            key={child.span_id}
            span={child}
            model={model}
            totalMs={totalMs}
            openIds={openIds}
            selectedId={selectedId}
            onToggle={onToggle}
            onSelect={onSelect}
          />
        ))}
    </>
  );
}

function TagList({ tags }: { tags?: Record<string, string> }) {
  const entries = Object.entries(tags || {}).filter(
    ([key, value]) => !(key === 'error' && /^(true|false|1|0)$/i.test(value))
  );
  if (entries.length === 0) return null;
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-1.5">
      {entries.map(([key, value]) => (
        <div key={key} className={value.length > 48 ? 'basis-full' : 'min-w-0'}>
          <span className="text-[10px] uppercase tracking-wide text-slate-500 mr-1.5" title={key}>
            {TAG_LABEL[key] || key}
          </span>
          <span className="text-[11px] font-mono text-slate-200 whitespace-pre-wrap break-all">{value}</span>
        </div>
      ))}
    </div>
  );
}

function Bar({ span, totalMs }: { span: TraceSpan; totalMs: number }) {
  const total = totalMs > 0 ? totalMs : 1;
  const left = Math.max(0, Math.min(98, (span.start_offset_ms / total) * 100));
  const width = Math.max(2, Math.min(100 - left, (span.duration_ms / total) * 100));
  return (
    <span className="relative h-1.5 w-16 shrink-0 rounded bg-slate-700/80" title={`+${formatDuration(span.start_offset_ms)}`}>
      <span
        className={`absolute top-0 h-full rounded ${span.has_error ? 'bg-rose-400' : 'bg-indigo-400/90'}`}
        style={{ left: `${left}%`, width: `${width}%`, minWidth: 3 }}
      />
    </span>
  );
}

type TraceIndex = {
  spans: TraceSpan[];
  byId: Map<string, TraceSpan>;
  children: Map<string, TraceSpan[]>;
  roots: TraceSpan[];
  focus: TraceSpan | null;
  stats: Map<string, { count: number; errors: number }>;
};

function indexTrace(trace: TraceDetail): TraceIndex {
  const spans = trace.spans || [];
  const byId = new Map(spans.map((sp) => [sp.span_id, sp]));
  const children = new Map<string, TraceSpan[]>();
  const roots: TraceSpan[] = [];
  for (const sp of spans) {
    const parent = sp.parent_span_id;
    if (parent && byId.has(parent)) {
      const list = children.get(parent) ?? [];
      list.push(sp);
      children.set(parent, list);
    } else {
      roots.push(sp);
    }
  }
  const stats = new Map<string, { count: number; errors: number }>();
  const walk = (sp: TraceSpan): { count: number; errors: number } => {
    let count = 0;
    let errors = 0;
    for (const child of children.get(sp.span_id) ?? []) {
      const sub = walk(child);
      count += 1 + sub.count;
      errors += (child.has_error ? 1 : 0) + sub.errors;
    }
    stats.set(sp.span_id, { count, errors });
    return { count, errors };
  };
  for (const root of roots) walk(root);
  return { spans, byId, children, roots, focus: focusSpan(spans, children), stats };
}

function initialOpen(model: TraceIndex): Set<string> {
  const open = new Set<string>();
  const seeds = model.spans.filter((sp) => sp.has_error);
  const list = seeds.length > 0 ? seeds : model.roots;
  for (const sp of list) {
    let parent = sp.parent_span_id;
    let guard = 0;
    while (parent && guard++ < 40) {
      open.add(parent);
      parent = model.byId.get(parent)?.parent_span_id;
    }
    if (seeds.length === 0) open.add(sp.span_id);
  }
  return open;
}

function focusSpan(spans: TraceSpan[], children: Map<string, TraceSpan[]>): TraceSpan | null {
  let error: TraceSpan | null = null;
  for (const sp of spans) {
    if (!sp.has_error) continue;
    if (!error || sp.depth > error.depth || (sp.depth === error.depth && sp.duration_ms > error.duration_ms)) {
      error = sp;
    }
  }
  if (error) return error;
  let slow: TraceSpan | null = null;
  let slowMs = -1;
  for (const sp of spans) {
    const own = selfTimeOf(sp, children);
    if (own > slowMs) {
      slow = sp;
      slowMs = own;
    }
  }
  return slow;
}

function selfTime(model: TraceIndex, id: string): number {
  const sp = model.byId.get(id);
  if (!sp) return 0;
  return selfTimeOf(sp, model.children);
}

function selfTimeOf(sp: TraceSpan, children: Map<string, TraceSpan[]>): number {
  const nested = (children.get(sp.span_id) ?? []).reduce((sum, child) => sum + child.duration_ms, 0);
  return Math.max(0, sp.duration_ms - nested);
}

function breadcrumb(model: TraceIndex, id: string): string[] {
  const parts: string[] = [];
  let cur = model.byId.get(id);
  let guard = 0;
  while (cur && guard++ < 8) {
    parts.push(`${cur.service || '—'} ${shortOp(cur.operation)}`);
    cur = cur.parent_span_id ? model.byId.get(cur.parent_span_id) : undefined;
  }
  return parts.reverse();
}

function spanBrief(sp: TraceSpan): string {
  const tags = sp.tags || {};
  const exception = meaningful(tags['exception.message']) || meaningful(tags.error);
  return (
    exception ||
    [tags['http.method'] || tags['http.request.method'], tags['http.status_code'] || tags['http.response.status_code'], tags['http.target'] || tags['url.path'] || tags['http.url']]
      .filter(Boolean)
      .join(' ') ||
    tags['db.statement'] ||
    sp.logs?.[0] ||
    ''
  );
}

function meaningful(value?: string): string {
  if (!value) return '';
  if (/^(true|false|1|0)$/i.test(value)) return '';
  return value;
}

function shortOp(op: string): string {
  if (!op) return '—';
  return op.length > 42 ? `${op.slice(0, 40)}…` : op;
}

function serviceClass(name: string): string {
  let hash = 0;
  for (const ch of name || '') hash = (hash + ch.charCodeAt(0)) % SERVICE_COLORS.length;
  return SERVICE_COLORS[hash];
}
