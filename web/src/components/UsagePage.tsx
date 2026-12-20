import { useCallback, useEffect, useMemo, useState } from 'react';
import { Coins, RefreshCw } from 'lucide-react';
import { api } from '../api';
import type { LLMUsageBucket, LLMUsageStats, Project } from '../types';
import { formatTime } from './badges';

const PURPOSE_LABELS: Record<string, string> = {
  analyze: 'Скан логов',
  reanalyze: 'Переанализ',
  manual: 'Ручной тест',
  metric_analyze: 'Аномалии графиков',
  investigation_chat: 'Чат расследований',
};

function formatTokens(n: number): string {
  if (!Number.isFinite(n)) return '0';
  if (Math.abs(n) >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (Math.abs(n) >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(Math.round(n));
}

function formatExact(n: number): string {
  return new Intl.NumberFormat('ru-RU').format(Math.round(n || 0));
}

export function UsagePage() {
  const [stats, setStats] = useState<LLMUsageStats | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectId, setProjectId] = useState('');
  const [days, setDays] = useState(30);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [st, projs] = await Promise.all([
        api.getUsageStats({
          project_id: projectId || undefined,
          days,
        }),
        api.listProjects(),
      ]);
      setStats(st);
      setProjects(projs);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, [projectId, days]);

  useEffect(() => {
    load();
  }, [load]);

  const maxDayTokens = useMemo(() => {
    if (!stats?.by_day?.length) return 1;
    return Math.max(1, ...stats.by_day.map((d) => d.total_tokens));
  }, [stats]);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold text-slate-100">Расход токенов</h1>
          <p className="text-sm text-slate-400 mt-0.5">
            Статистика обращений к LLM: prompt / completion / total. Для локальных моделей без
            usage API значения оцениваются (~4 символа ≈ 1 токен).
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          <select
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
            className="px-3 py-2 rounded-lg bg-slate-900 border border-slate-800 text-sm text-slate-200"
          >
            <option value="">Все проекты</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
            className="px-3 py-2 rounded-lg bg-slate-900 border border-slate-800 text-sm text-slate-200"
          >
            <option value={7}>7 дней</option>
            <option value={14}>14 дней</option>
            <option value={30}>30 дней</option>
            <option value={90}>90 дней</option>
          </select>
          <button
            onClick={load}
            className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg text-sm font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700"
          >
            <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} /> Обновить
          </button>
        </div>
      </div>

      {error && (
        <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 text-sm">
          {error}
        </div>
      )}

      {!stats ? (
        <div className="p-12 rounded-xl bg-slate-900/60 border border-slate-800 text-center text-slate-400">
          {loading ? 'Загрузка…' : 'Нет данных'}
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
            <StatCard
              label="Всего токенов"
              value={formatTokens(stats.total_tokens)}
              hint={formatExact(stats.total_tokens)}
              accent="text-indigo-300"
            />
            <StatCard
              label="Prompt"
              value={formatTokens(stats.prompt_tokens)}
              hint={formatExact(stats.prompt_tokens)}
              accent="text-sky-300"
            />
            <StatCard
              label="Completion"
              value={formatTokens(stats.completion_tokens)}
              hint={formatExact(stats.completion_tokens)}
              accent="text-emerald-300"
            />
            <StatCard
              label="Вызовы LLM"
              value={formatExact(stats.calls)}
              hint={`${formatExact(stats.events)} анализов${
                stats.estimated_events
                  ? ` · ${formatExact(stats.estimated_events)} с оценкой`
                  : ''
              }`}
              accent="text-amber-300"
            />
          </div>

          <section className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-sm font-semibold text-slate-200">По дням</h2>
              <span className="text-[11px] text-slate-500">
                {new Date(stats.from).toLocaleDateString('ru-RU')} —{' '}
                {new Date(stats.to).toLocaleDateString('ru-RU')}
              </span>
            </div>
            {stats.by_day.length === 0 ? (
              <EmptyHint />
            ) : (
              <div className="flex items-end gap-1.5 h-36 overflow-x-auto pb-1">
                {stats.by_day.map((d) => {
                  const h = Math.max(4, Math.round((d.total_tokens / maxDayTokens) * 100));
                  return (
                    <div
                      key={d.key}
                      className="flex flex-col items-center gap-1 min-w-[28px] flex-1"
                      title={`${d.label || d.key}: ${formatExact(d.total_tokens)} tok · ${d.calls} calls`}
                    >
                      <div className="text-[10px] text-slate-500">{formatTokens(d.total_tokens)}</div>
                      <div
                        className="w-full rounded-t bg-indigo-500/70 hover:bg-indigo-400 transition-colors"
                        style={{ height: `${h}%` }}
                      />
                      <div className="text-[10px] text-slate-500 truncate w-full text-center">
                        {(d.label || d.key).slice(5)}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>

          <div className="grid md:grid-cols-3 gap-4">
            <Breakdown title="По проектам" rows={stats.by_project} total={stats.total_tokens} />
            <Breakdown title="По моделям" rows={stats.by_model} total={stats.total_tokens} />
            <Breakdown
              title="По типу анализа"
              rows={stats.by_purpose.map((r) => ({
                ...r,
                label: PURPOSE_LABELS[r.key] || r.label || r.key,
              }))}
              total={stats.total_tokens}
            />
          </div>

          <section className="rounded-xl bg-slate-900 border border-slate-800 overflow-hidden">
            <div className="px-4 py-3 border-b border-slate-800 flex items-center gap-2">
              <Coins className="w-4 h-4 text-slate-400" />
              <h2 className="text-sm font-semibold text-slate-200">Последние анализы</h2>
            </div>
            {stats.recent.length === 0 ? (
              <div className="p-8">
                <EmptyHint />
              </div>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead className="text-xs text-slate-500 border-b border-slate-800">
                    <tr>
                      <th className="text-left font-medium px-4 py-2">Время</th>
                      <th className="text-left font-medium px-3 py-2">Проект</th>
                      <th className="text-left font-medium px-3 py-2">Модель</th>
                      <th className="text-left font-medium px-3 py-2">Тип</th>
                      <th className="text-right font-medium px-3 py-2">Calls</th>
                      <th className="text-right font-medium px-3 py-2">Prompt</th>
                      <th className="text-right font-medium px-3 py-2">Completion</th>
                      <th className="text-right font-medium px-4 py-2">Total</th>
                    </tr>
                  </thead>
                  <tbody>
                    {stats.recent.map((ev) => (
                      <tr key={ev.id} className="border-b border-slate-800/70 hover:bg-slate-800/40">
                        <td className="px-4 py-2.5 text-slate-400 whitespace-nowrap">
                          {formatTime(ev.created_at)}
                        </td>
                        <td className="px-3 py-2.5 text-slate-300">
                          {ev.project_name || '—'}
                        </td>
                        <td className="px-3 py-2.5">
                          <div className="text-slate-200 font-mono text-xs">{ev.model || '—'}</div>
                          <div className="text-[11px] text-slate-500">
                            {ev.llm_profile_name || ev.provider_type}
                            {ev.is_local ? ' · local' : ''}
                            {ev.estimated ? ' · оценка' : ''}
                          </div>
                        </td>
                        <td className="px-3 py-2.5 text-slate-300">
                          {PURPOSE_LABELS[ev.purpose] || ev.purpose}
                        </td>
                        <td className="px-3 py-2.5 text-right text-slate-300">{ev.calls}</td>
                        <td className="px-3 py-2.5 text-right text-slate-400">
                          {formatExact(ev.prompt_tokens)}
                        </td>
                        <td className="px-3 py-2.5 text-right text-slate-400">
                          {formatExact(ev.completion_tokens)}
                        </td>
                        <td className="px-4 py-2.5 text-right font-medium text-slate-100">
                          {formatExact(ev.total_tokens)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}

function StatCard({
  label,
  value,
  hint,
  accent,
}: {
  label: string;
  value: string;
  hint?: string;
  accent: string;
}) {
  return (
    <div className="p-4 rounded-xl bg-slate-900 border border-slate-800">
      <div className="text-xs text-slate-400">{label}</div>
      <div className={`text-2xl font-bold mt-1 ${accent}`}>{value}</div>
      {hint && <div className="text-[11px] text-slate-500 mt-1">{hint}</div>}
    </div>
  );
}

function Breakdown({
  title,
  rows,
  total,
}: {
  title: string;
  rows: LLMUsageBucket[];
  total: number;
}) {
  return (
    <section className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-3">
      <h2 className="text-sm font-semibold text-slate-200">{title}</h2>
      {rows.length === 0 ? (
        <EmptyHint />
      ) : (
        <div className="space-y-2.5">
          {rows.slice(0, 8).map((r) => {
            const pct = total > 0 ? Math.round((r.total_tokens / total) * 100) : 0;
            return (
              <div key={r.key} className="space-y-1">
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="text-slate-300 truncate">{r.label || r.key}</span>
                  <span className="text-slate-400 shrink-0">
                    {formatTokens(r.total_tokens)} · {pct}%
                  </span>
                </div>
                <div className="h-1.5 rounded-full bg-slate-950 overflow-hidden">
                  <div
                    className="h-full rounded-full bg-indigo-500/70"
                    style={{ width: `${Math.max(pct, pct > 0 ? 2 : 0)}%` }}
                  />
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

function EmptyHint() {
  return (
    <p className="text-xs text-slate-500">
      Пока нет данных. После следующих анализов инцидентов расход появится здесь автоматически.
    </p>
  );
}
