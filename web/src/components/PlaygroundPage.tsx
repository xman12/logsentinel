import { useEffect, useState } from 'react';
import { FlaskConical, Loader2, Sparkles } from 'lucide-react';
import { api } from '../api';
import type { Incident, Project } from '../types';
import { CategoryLabel, SeverityBadge } from './badges';

export function PlaygroundPage() {
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectId, setProjectId] = useState('');
  const [rawLog, setRawLog] = useState('');
  const [saveIncident, setSaveIncident] = useState(true);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [result, setResult] = useState<Incident | null>(null);

  useEffect(() => {
    api.listProjects().then((list) => {
      setProjects(list);
      if (list.length > 0) setProjectId(list[0].id);
    });
  }, []);

  const runAnalysis = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!projectId || !rawLog.trim()) return;
    setBusy(true);
    setErr('');
    setResult(null);
    try {
      const inc = await api.analyzeManualLog(projectId, {
        raw_log: rawLog,
        save_incident: saveIncident,
      });
      setResult(inc);
    } catch (error) {
      setErr((error as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold text-slate-100 flex items-center gap-2">
          <FlaskConical className="w-6 h-6 text-indigo-400" /> Ручной тест анализа
        </h1>
        <p className="text-sm text-slate-400 mt-0.5">
          Вставьте любой лог или stacktrace, чтобы проверить, как AI-агент находит причину в GitLab-репозитории выбранного проекта
        </p>
      </div>

      <form onSubmit={runAnalysis} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 items-end">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Проект (GitLab + LLM)</label>
            <select
              required
              value={projectId}
              onChange={(e) => setProjectId(e.target.value)}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            >
              <option value="">Выберите проект</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
          <label className="inline-flex items-center gap-2 text-xs text-slate-300 cursor-pointer pb-2">
            <input
              type="checkbox"
              checked={saveIncident}
              onChange={(e) => setSaveIncident(e.target.checked)}
              className="rounded accent-indigo-500"
            />
            Сохранить результат в ленту инцидентов
          </label>
        </div>

        <div>
          <label className="block text-xs text-slate-400 mb-1">Текст ошибки / Stacktrace</label>
          <textarea
            required
            rows={7}
            value={rawLog}
            onChange={(e) => setRawLog(e.target.value)}
            placeholder={'level=error msg="failed to charge invoice" err="pq: duplicate key value violates unique constraint" file=internal/billing/charge.go:88'}
            className="w-full p-3 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono text-slate-100 focus:outline-none focus:border-indigo-500"
          />
        </div>

        {err && (
          <div className="p-3 rounded-lg bg-rose-500/15 border border-rose-500/40 text-xs text-rose-200">
            {err}
          </div>
        )}

        <button
          type="submit"
          disabled={busy || !projectId}
          className="inline-flex items-center gap-2 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
        >
          {busy ? <Loader2 className="w-4 h-4 animate-spin" /> : <Sparkles className="w-4 h-4" />}
          {busy ? 'Синхронизация GitLab и анализ LLM...' : 'Запустить анализ'}
        </button>
      </form>

      {result && (
        <div className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
          <div className="flex flex-wrap items-center gap-2">
            <SeverityBadge severity={result.severity} />
            <CategoryLabel category={result.category} />
            <span
              className={`text-xs font-semibold ${
                result.needs_action ? 'text-red-400' : 'text-emerald-400'
              }`}
            >
              {result.needs_action ? 'Требуется реакция' : 'Реакция не требуется'}
            </span>
            <span className="text-xs text-slate-500 ml-auto">
              Модель: {result.llm_model_used} • Уверенность: {Math.round(result.confidence * 100)}%
            </span>
          </div>

          <h2 className="text-lg font-semibold text-slate-100">{result.summary}</h2>
          <div className="p-4 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 whitespace-pre-wrap">
            {result.root_cause}
          </div>

          {result.recommended_actions.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs font-semibold uppercase text-slate-400">Рекомендуемые действия</div>
              <ul className="list-disc pl-5 text-sm text-slate-200 space-y-1">
                {result.recommended_actions.map((a, i) => (
                  <li key={i}>{a}</li>
                ))}
              </ul>
            </div>
          )}

          {result.evidence.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs font-semibold uppercase text-slate-400">Найденный код</div>
              {result.evidence.map((ev, i) => (
                <div key={i} className="text-xs p-2.5 rounded bg-slate-950 border border-slate-800">
                  <div className="font-mono text-indigo-300">
                    {ev.file_path}
                    {ev.start_line ? `:${ev.start_line}` : ''}
                    {ev.gitlab_url && (
                      <a
                        href={ev.gitlab_url}
                        target="_blank"
                        rel="noreferrer"
                        className="ml-2 text-sky-400 underline"
                      >
                        GitLab
                      </a>
                    )}
                  </div>
                  <div className="text-slate-400 mt-0.5">{ev.reason}</div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
