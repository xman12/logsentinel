import type { Incident } from './types';
import { incidentUrl } from './incidentRoute';
import { categoryText, formatTime, statusText } from './components/badges';

function taskTime(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('ru-RU', {
    year: 'numeric',
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

function evidenceLocation(filePath: string, start?: number, end?: number): string {
  if (!start) return filePath;
  if (end && end > start) return `${filePath}:${start}-${end}`;
  return `${filePath}:${start}`;
}

function section(title: string, body: string): string {
  const text = body.trim();
  if (!text) return '';
  return `## ${title}\n\n${text}`;
}

export function formatIncidentTask(incident: Incident): string {
  const title = incident.summary?.trim() || 'Инцидент без заголовка';
  const lines: string[] = [
    `[${(incident.severity || 'medium').toUpperCase()}] ${title}`,
    '',
    section(
      'Контекст',
      [
        incident.project_name ? `- Проект: ${incident.project_name}` : '',
        `- Статус: ${statusText(incident.status)}`,
        `- Severity: ${incident.severity || 'medium'}`,
        `- Категория: ${categoryText(incident.category)}`,
        `- Реакция: ${incident.needs_action ? 'требуется' : 'не требуется'}`,
        incident.source_type === 'metric' ? '- Источник: график' : '- Источник: лог',
        `- Повторений: ${incident.occurrences || 1}`,
        `- Первый раз: ${taskTime(incident.first_seen_at)}`,
        `- Последний раз: ${taskTime(incident.last_seen_at)}`,
        incident.analyzed_at ? `- Проанализировано: ${taskTime(incident.analyzed_at)}` : '',
        Number.isFinite(incident.confidence)
          ? `- Уверенность модели: ${Math.round((incident.confidence || 0) * 100)}%`
          : '',
        incident.llm_model_used ? `- Модель: ${incident.llm_model_used}` : '',
        `- ID: ${incident.id}`,
        `- Ссылка: ${incidentUrl(incident.id)}`,
      ]
        .filter(Boolean)
        .join('\n')
    ),
  ];

  lines.push(
    section('Причина', incident.root_cause?.trim() || 'Причина пока не определена.')
  );

  const actions = (incident.recommended_actions || []).map((act) => act.trim()).filter(Boolean);
  if (actions.length > 0) {
    lines.push(section('Что сделать', actions.map((act) => `- [ ] ${act}`).join('\n')));
  }

  const evidence = incident.evidence || [];
  if (evidence.length > 0) {
    lines.push(
      section(
        'Места в коде',
        evidence
          .map((ev) => {
            const loc = evidenceLocation(ev.file_path, ev.start_line, ev.end_line);
            const bits = [`- \`${loc}\`${ev.reason ? ` — ${ev.reason}` : ''}`];
            if (ev.commit_sha) bits.push(`  Commit: ${ev.commit_sha}`);
            if (ev.gitlab_url) bits.push(`  ${ev.gitlab_url}`);
            return bits.join('\n');
          })
          .join('\n')
      )
    );
  }

  if (incident.metric_data) {
    const m = incident.metric_data;
    const metricLines = [
      m.monitor_name ? `- Монитор: ${m.monitor_name}` : '',
      m.panel_title ? `- Панель: ${m.panel_title}` : '',
      m.dashboard_uid ? `- Дашборд: ${m.dashboard_uid}` : '',
      m.promql ? `- PromQL: \`${m.promql}\`` : '',
      m.detector_type ? `- Детектор: ${m.detector_type}${m.direction ? `, направление ${m.direction}` : ''}` : '',
      m.reason ? `- Почему сработало: ${m.reason}` : '',
      `- Baseline: ${m.baseline_avg}, недавнее: ${m.recent_avg}, пик: ${m.peak_value} (${formatTime(m.peak_time)})`,
      m.z_score ? `- Z-score: ${m.z_score}` : '',
      m.growth_pct ? `- Рост: ${m.growth_pct}%` : '',
      m.series_labels && Object.keys(m.series_labels).length > 0
        ? `- Серия: ${Object.entries(m.series_labels)
            .map(([k, v]) => `${k}=${v}`)
            .join(', ')}`
        : '',
      m.points?.length ? `- Точек на графике: ${m.points.length}` : '',
    ]
      .filter(Boolean)
      .join('\n');
    lines.push(section('Аномалия на графике', metricLines));
  }

  if (incident.analysis_error?.trim()) {
    lines.push(section('Ошибка анализа', incident.analysis_error.trim()));
  }

  if (incident.raw_log?.trim()) {
    lines.push(section('Исходный лог', '```\n' + incident.raw_log.trim() + '\n```'));
  }

  const labels = Object.entries(incident.labels || {});
  if (labels.length > 0) {
    lines.push(section('Метки', labels.map(([k, v]) => `- ${k}=${v}`).join('\n')));
  }

  const context = incident.context_logs || [];
  if (context.length > 0) {
    lines.push(
      section(
        `Контекст Loki (${context.length})`,
        context
          .map((entry) => `[${taskTime(entry.timestamp)}] ${entry.line}`)
          .join('\n')
      )
    );
  }

  const steps = incident.agent_steps || [];
  if (steps.length > 0) {
    lines.push(
      section(
        'Шаги расследования',
        steps
          .map((step, idx) => {
            const head = `${idx + 1}. ${step.tool}(${step.input || ''})`;
            return step.output_preview?.trim() ? `${head}\n${step.output_preview.trim()}` : head;
          })
          .join('\n\n')
      )
    );
  }

  if (incident.fingerprint) {
    lines.push(section('Служебное', `- Fingerprint: ${incident.fingerprint}`));
  }

  return lines.filter(Boolean).join('\n\n').trim() + '\n';
}

export async function copyIncidentTask(incident: Incident): Promise<boolean> {
  const text = formatIncidentTask(incident);
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the textarea path when the page is not allowed to use the async clipboard.
  }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.left = '-9999px';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}
