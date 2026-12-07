import type { IncidentSeverity, IncidentStatus } from '../types';

export function SeverityBadge({ severity }: { severity: IncidentSeverity }) {
  const styles: Record<IncidentSeverity, string> = {
    critical: 'bg-red-500/20 text-red-300 border-red-500/40',
    high: 'bg-orange-500/20 text-orange-300 border-orange-500/40',
    medium: 'bg-amber-500/20 text-amber-300 border-amber-500/40',
    low: 'bg-sky-500/20 text-sky-300 border-sky-500/40',
    ignore: 'bg-slate-700/60 text-slate-400 border-slate-600/50',
  };
  return (
    <span
      className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border uppercase tracking-wide ${
        styles[severity] || styles.medium
      }`}
    >
      {severity}
    </span>
  );
}

export function StatusBadge({ status }: { status: IncidentStatus }) {
  const map: Record<IncidentStatus, { cls: string; label: string }> = {
    open: { cls: 'bg-indigo-500/20 text-indigo-300 border-indigo-500/40', label: 'Открыт' },
    analyzing: { cls: 'bg-purple-500/20 text-purple-300 border-purple-500/40 animate-pulse', label: 'Анализ...' },
    resolved: { cls: 'bg-emerald-500/20 text-emerald-300 border-emerald-500/40', label: 'Решён' },
    ignored: { cls: 'bg-slate-700/60 text-slate-400 border-slate-600/50', label: 'Игнор' },
    error: { cls: 'bg-rose-500/20 text-rose-300 border-rose-500/40', label: 'Ошибка анализа' },
  };
  const cfg = map[status] || map.open;
  return (
    <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium border ${cfg.cls}`}>
      {cfg.label}
    </span>
  );
}

export function CategoryLabel({ category }: { category: string }) {
  const labels: Record<string, string> = {
    code_bug: 'Баг в коде',
    external_dependency: 'Внешняя зависимость',
    client_error: 'Клиентская ошибка',
    infrastructure: 'Инфраструктура',
    config: 'Конфигурация',
    unknown: 'Не определено',
  };
  return (
    <span className="inline-flex items-center px-2 py-0.5 rounded text-xs bg-slate-800 text-slate-300 border border-slate-700">
      {labels[category] || category}
    </span>
  );
}

export function formatTime(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('ru-RU', {
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}
