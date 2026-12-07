import type { MetricSnapshot } from '../types';

function fmtVal(n: number): string {
  if (!Number.isFinite(n)) return '—';
  const abs = Math.abs(n);
  if (abs >= 1e9) return `${(n / 1e9).toFixed(2)}G`;
  if (abs >= 1e6) return `${(n / 1e6).toFixed(2)}M`;
  if (abs >= 1e3) return `${(n / 1e3).toFixed(2)}K`;
  if (abs >= 10) return n.toFixed(1);
  return n.toFixed(3);
}

export function MetricChart({ snapshot, triggered = true }: { snapshot: MetricSnapshot; triggered?: boolean }) {
  const pts = snapshot.points || [];
  if (pts.length < 2) {
    return (
      <div className="p-4 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-500">
        Недостаточно точек для построения графика.
      </div>
    );
  }

  const width = 640;
  const height = 160;
  const padX = 12;
  const padY = 14;

  const vals = pts.map((p) => p.value);
  let minV = Math.min(...vals, snapshot.baseline_avg);
  let maxV = Math.max(...vals, snapshot.baseline_avg);
  if (maxV - minV < 1e-9) {
    minV -= 1;
    maxV += 1;
  }

  const xOf = (i: number) => padX + (i / (pts.length - 1)) * (width - padX * 2);
  const yOf = (v: number) => height - padY - ((v - minV) / (maxV - minV)) * (height - padY * 2);

  const linePath = pts
    .map((p, i) => `${i === 0 ? 'M' : 'L'} ${xOf(i).toFixed(1)} ${yOf(p.value).toFixed(1)}`)
    .join(' ');
  const areaPath = `${linePath} L ${xOf(pts.length - 1).toFixed(1)} ${(height - padY).toFixed(1)} L ${xOf(0).toFixed(1)} ${(height - padY).toFixed(1)} Z`;

  const baseY = yOf(snapshot.baseline_avg);

  // Locate peak point closest to peak_value
  let peakIdx = pts.length - 1;
  let bestDiff = Infinity;
  pts.forEach((p, i) => {
    const d = Math.abs(p.value - snapshot.peak_value);
    if (d <= bestDiff) {
      bestDiff = d;
      peakIdx = i;
    }
  });

  const strokeColor = triggered ? '#f97316' : '#38bdf8';
  const fillId = triggered ? 'grad-anomaly' : 'grad-normal';

  const startLabel = new Date(pts[0].timestamp).toLocaleTimeString('ru-RU', {
    hour: '2-digit',
    minute: '2-digit',
  });
  const endLabel = new Date(pts[pts.length - 1].timestamp).toLocaleTimeString('ru-RU', {
    hour: '2-digit',
    minute: '2-digit',
  });

  return (
    <div className="p-4 rounded-xl bg-slate-950 border border-slate-800 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="font-semibold text-slate-200">{snapshot.monitor_name || snapshot.panel_title}</div>
        <div className="flex flex-wrap gap-3 text-slate-400">
          <span>
            Baseline: <strong className="text-slate-200">{fmtVal(snapshot.baseline_avg)}</strong>
          </span>
          <span>
            Недавнее: <strong className="text-slate-200">{fmtVal(snapshot.recent_avg)}</strong>
          </span>
          <span>
            Пик:{' '}
            <strong className={triggered ? 'text-orange-400' : 'text-sky-300'}>
              {fmtVal(snapshot.peak_value)}
            </strong>
          </span>
          {snapshot.z_score ? (
            <span>
              Z-score: <strong className="text-orange-300">{snapshot.z_score.toFixed(1)}σ</strong>
            </span>
          ) : null}
          {snapshot.growth_pct ? (
            <span>
              Рост: <strong className="text-orange-300">+{snapshot.growth_pct.toFixed(0)}%</strong>
            </span>
          ) : null}
        </div>
      </div>

      <svg viewBox={`0 0 ${width} ${height}`} className="w-full h-40 overflow-visible">
        <defs>
          <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={strokeColor} stopOpacity="0.32" />
            <stop offset="100%" stopColor={strokeColor} stopOpacity="0.02" />
          </linearGradient>
        </defs>

        {/* Baseline dashed line */}
        <line
          x1={padX}
          y1={baseY}
          x2={width - padX}
          y2={baseY}
          stroke="#64748b"
          strokeWidth="1"
          strokeDasharray="4 4"
        />

        {/* Area + Line */}
        <path d={areaPath} fill={`url(#${fillId})`} />
        <path d={linePath} fill="none" stroke={strokeColor} strokeWidth="2" strokeLinejoin="round" />

        {/* Peak highlight */}
        <circle
          cx={xOf(peakIdx)}
          cy={yOf(pts[peakIdx].value)}
          r="4.5"
          fill={triggered ? '#ef4444' : '#38bdf8'}
          stroke="#0f172a"
          strokeWidth="1.5"
        />
      </svg>

      <div className="flex items-center justify-between text-[11px] font-mono text-slate-500">
        <span>
          {startLabel} • min {fmtVal(minV)}
        </span>
        <span className="truncate max-w-md px-2 text-slate-400">{snapshot.promql}</span>
        <span>
          max {fmtVal(maxV)} • {endLabel}
        </span>
      </div>
    </div>
  );
}
