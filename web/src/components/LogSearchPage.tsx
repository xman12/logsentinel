import { useEffect, useState, type FormEvent, type ReactNode } from 'react';
import { Loader2, Search, Sparkles } from 'lucide-react';
import { api } from '../api';
import type { Incident, LogSearchResult, Project } from '../types';
import { formatTime, SeverityBadge } from './badges';
import { TraceCorrelation } from './TraceCorrelation';

export function LogSearchPage() {
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectId, setProjectId] = useState('');
  const [query, setQuery] = useState('');
  const [mode, setMode] = useState<'contains' | 'regex'>('contains');
  const [caseInsensitive, setCaseInsensitive] = useState(true);
  const [lookback, setLookback] = useState(60);
  const [channel, setChannel] = useState('');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [limit, setLimit] = useState(100);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<LogSearchResult | null>(null);
  const [err, setErr] = useState('');
  const [analyzing, setAnalyzing] = useState<number | null>(null);
  const [verdict, setVerdict] = useState<{ index: number; incident: Incident } | null>(null);

  useEffect(() => {
    api.listProjects().then((list) => {
      setProjects(list);
      if (list.length > 0) setProjectId(list[0].id);
    });
  }, []);

  const canSearch = Boolean(projectId && (query.trim() || channel.trim() || from || to));
  const customRange = Boolean(from || to);

  const search = async (e?: FormEvent) => {
    e?.preventDefault();
    if (!projectId || !canSearch) return;
    setBusy(true);
    setErr('');
    setVerdict(null);
    try {
      const res = await api.searchProjectLogs(projectId, {
        query: query.trim(),
        mode,
        case_insensitive: caseInsensitive,
        lookback_minutes: lookback,
        limit,
        channel: channel.trim() || undefined,
        from: localToISO(from),
        to: localToISO(to),
      });
      setResult(res);
      if (!res.ok) setErr(res.error || 'Ошибка поиска');
    } catch (error) {
      setResult(null);
      setErr((error as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const analyze = async (index: number, line: string, labels?: Record<string, string>) => {
    if (!projectId) return;
    setAnalyzing(index);
    setErr('');
    try {
      const inc = await api.analyzeManualLog(projectId, {
        raw_log: line,
        labels,
        save_incident: false,
      });
      setVerdict({ index, incident: inc });
    } catch (error) {
      setErr((error as Error).message);
    } finally {
      setAnalyzing(null);
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold text-slate-100">Поиск по логам</h1>
        <p className="text-sm text-slate-400 mt-0.5">
          Ищет строки в Loki внутри потока проекта. Можно сузить выборку полем channel и интервалом дат. Если даты пустые, используется окно справа.
        </p>
      </div>

      <form onSubmit={search} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-3">
        <div className="flex flex-wrap gap-3">
          <select
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 min-w-[180px]"
          >
            <option value="">Проект</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <select
            value={mode}
            onChange={(e) => setMode(e.target.value as 'contains' | 'regex')}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
          >
            <option value="contains">Подстрока</option>
            <option value="regex">Регулярное выражение</option>
          </select>
          <select
            value={lookback}
            disabled={customRange}
            onChange={(e) => setLookback(Number(e.target.value))}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 disabled:opacity-40"
          >
            <option value={15}>15 мин</option>
            <option value={60}>1 час</option>
            <option value={360}>6 часов</option>
            <option value={1440}>24 часа</option>
            <option value={4320}>3 дня</option>
            <option value={10080}>7 дней</option>
          </select>
          <select
            value={limit}
            onChange={(e) => setLimit(Number(e.target.value))}
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200"
          >
            <option value={50}>50 строк</option>
            <option value={100}>100 строк</option>
            <option value={200}>200 строк</option>
            <option value={500}>500 строк</option>
          </select>
          <label className="inline-flex items-center gap-2 text-xs text-slate-300 px-1">
            <input
              type="checkbox"
              checked={caseInsensitive}
              onChange={(e) => setCaseInsensitive(e.target.checked)}
              className="rounded border-slate-600 bg-slate-950 text-indigo-500"
            />
            Без учёта регистра
          </label>
        </div>
        <div className="flex flex-wrap gap-3">
          <input
            value={channel}
            onChange={(e) => setChannel(e.target.value)}
            placeholder="channel, например request"
            className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 min-w-[220px] focus:outline-none focus:border-indigo-500"
          />
          <label className="flex items-center gap-2 text-xs text-slate-400">
            С
            <input
              type="datetime-local"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
              className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100"
            />
          </label>
          <label className="flex items-center gap-2 text-xs text-slate-400">
            По
            <input
              type="datetime-local"
              value={to}
              onChange={(e) => setTo(e.target.value)}
              className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100"
            />
          </label>
          {customRange && (
            <button
              type="button"
              onClick={() => {
                setFrom('');
                setTo('');
              }}
              className="text-xs text-slate-400 hover:text-slate-200"
            >
              Сбросить даты
            </button>
          )}
        </div>
        <div className="flex gap-2">
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={mode === 'regex' ? 'timeout|deadline exceeded' : 'payment gateway timeout'}
            className="flex-1 px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
          />
          <button
            type="submit"
            disabled={busy || !canSearch}
            className="inline-flex items-center gap-2 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
          >
            {busy ? <Loader2 className="w-4 h-4 animate-spin" /> : <Search className="w-4 h-4" />}
            Найти
          </button>
        </div>
      </form>

      {err && (
        <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 text-sm">{err}</div>
      )}

      {result?.ok && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-slate-300">
            <div>
              Строк: <strong className="text-slate-100">{result.count ?? 0}</strong>
              {query.trim() && (
                <>
                  {' · '}
                  Вхождений: <strong className="text-slate-100">{result.occurrences ?? 0}</strong>
                </>
              )}
              {result.from && result.to && (
                <>
                  {' · '}
                  {formatTime(result.from)} — {formatTime(result.to)}
                </>
              )}
            </div>
            {result.logql && (
              <code className="text-[11px] font-mono text-slate-400 bg-slate-950 border border-slate-800 rounded px-2 py-1 max-w-full truncate">
                {result.logql}
              </code>
            )}
          </div>

          {(result.entries || []).length === 0 ? (
            <div className="p-8 rounded-xl bg-slate-900 border border-slate-800 text-center text-sm text-slate-400">
              Совпадений за выбранное окно нет
            </div>
          ) : (
            <div className="space-y-2">
              {(result.entries || []).map((entry, i) => (
                <article key={`${entry.timestamp}-${i}`} className="p-3 rounded-xl bg-slate-900 border border-slate-800 space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500">
                    <div className="flex flex-wrap items-center gap-2">
                      <span>{formatTime(entry.timestamp)}</span>
                      {query.trim() && <span className="text-indigo-300">×{entry.matches}</span>}
                      {entry.labels &&
                        Object.entries(entry.labels)
                          .slice(0, 4)
                          .map(([k, v]) => (
                            <span key={k} className="px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-400">
                              {k}={v}
                            </span>
                          ))}
                    </div>
                    <button
                      type="button"
                      disabled={analyzing === i}
                      onClick={() => analyze(i, entry.line, entry.labels)}
                      className="inline-flex items-center gap-1 text-indigo-300 hover:text-indigo-200 disabled:opacity-50"
                    >
                      {analyzing === i ? (
                        <Loader2 className="w-3.5 h-3.5 animate-spin" />
                      ) : (
                        <Sparkles className="w-3.5 h-3.5" />
                      )}
                      Разобрать
                    </button>
                  </div>
                  <pre className="text-[12px] leading-relaxed font-mono text-slate-200 whitespace-pre-wrap break-all">
                    <Highlight text={entry.line} query={query} mode={mode} caseInsensitive={caseInsensitive} />
                  </pre>
                  <TraceCorrelation projectId={projectId} rawLog={entry.line} labels={entry.labels} />
                  {verdict?.index === i && (
                    <div className="text-xs text-slate-300 bg-slate-950 border border-slate-800 rounded-lg p-3 space-y-1">
                      <div className="flex items-center gap-2">
                        <SeverityBadge severity={verdict.incident.severity} />
                        <span className="font-medium text-slate-100">{verdict.incident.summary}</span>
                      </div>
                      {verdict.incident.root_cause && <p className="text-slate-400">{verdict.incident.root_cause}</p>}
                    </div>
                  )}
                </article>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function localToISO(value: string): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return undefined;
  return date.toISOString();
}

function Highlight({
  text,
  query,
  mode,
  caseInsensitive,
}: {
  text: string;
  query: string;
  mode: 'contains' | 'regex';
  caseInsensitive: boolean;
}) {
  const needle = query.trim();
  if (!needle) return <>{text}</>;
  let source = needle;
  if (mode !== 'regex') {
    source = needle.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }
  if (caseInsensitive && !source.startsWith('(?i)')) {
    source = `(?i)${source}`;
  }
  let re: RegExp;
  try {
    re = new RegExp(source, 'g');
  } catch {
    return <>{text}</>;
  }
  const parts: ReactNode[] = [];
  let last = 0;
  let m: RegExpExecArray | null;
  let guard = 0;
  while ((m = re.exec(text)) !== null && guard < 200) {
    guard++;
    if (m.index > last) parts.push(text.slice(last, m.index));
    parts.push(
      <mark key={`${m.index}-${guard}`} className="bg-amber-400/30 text-amber-100 rounded px-0.5">
        {m[0]}
      </mark>
    );
    last = m.index + m[0].length;
    if (m[0].length === 0) re.lastIndex++;
  }
  if (last < text.length) parts.push(text.slice(last));
  if (parts.length === 0) return <>{text}</>;
  return <>{parts}</>;
}
