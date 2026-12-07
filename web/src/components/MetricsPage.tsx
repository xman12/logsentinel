import { useEffect, useState } from 'react';
import {
  Activity,
  CheckSquare,
  Download,
  Loader2,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Square,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import type {
  DashboardImportResult,
  LokiDatasource,
  MetricCheckResult,
  MetricDetectorType,
  MetricMonitor,
  Project,
} from '../types';
import { formatTime } from './badges';
import { MetricChart } from './MetricChart';

interface SelectablePanelItem {
  key: string;
  selected: boolean;
  panel_id: number;
  name: string;
  datasource_uid: string;
  promql_query: string;
  detector_type: MetricDetectorType;
  direction: string;
}

export function MetricsPage() {
  const [projects, setProjects] = useState<Project[]>([]);
  const [selectedProjectId, setSelectedProjectId] = useState('');
  const [monitors, setMonitors] = useState<MetricMonitor[]>([]);
  const [metricDS, setMetricDS] = useState<LokiDatasource[]>([]);

  // Dashboard importer state
  const [dashboardUrl, setDashboardUrl] = useState('');
  const [importing, setImporting] = useState(false);
  const [importErr, setImportErr] = useState('');
  const [imported, setImported] = useState<DashboardImportResult | null>(null);
  const [items, setItems] = useState<SelectablePanelItem[]>([]);
  const [savingBatch, setSavingBatch] = useState(false);

  // Manual monitor form
  const [showManual, setShowManual] = useState(false);
  const [mName, setMName] = useState('');
  const [mDsUid, setMDsUid] = useState('');
  const [mPromql, setMPromql] = useState('');
  const [mDetector, setMDetector] = useState<MetricDetectorType>('spike');
  const [mThMax, setMThMax] = useState('');
  const [mThMin, setMThMin] = useState('');
  const [mLookback, setMLookback] = useState(60);

  // Live check state
  const [checkingId, setCheckingId] = useState<string | null>(null);
  const [checkResults, setCheckResults] = useState<Record<string, MetricCheckResult>>({});
  const [checkErr, setCheckErr] = useState<Record<string, string>>({});

  const load = async () => {
    const [p, m] = await Promise.all([api.listProjects(), api.listMonitors()]);
    setProjects(p);
    setMonitors(m);
    if (!selectedProjectId && p.length > 0) {
      setSelectedProjectId(p[0].id);
    }
  };

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const currentProject = projects.find((p) => p.id === selectedProjectId);

  useEffect(() => {
    if (!currentProject) {
      setMetricDS([]);
      return;
    }
    api
      .listMetricDatasources(currentProject.grafana_connection_id)
      .then((list) => {
        setMetricDS(list);
        if (list.length > 0 && !mDsUid) setMDsUid(list[0].uid);
      })
      .catch(() => setMetricDS([]));
  }, [currentProject, mDsUid]);

  const handleLoadDashboard = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!currentProject || !dashboardUrl.trim()) return;
    setImporting(true);
    setImportErr('');
    setImported(null);
    setItems([]);
    try {
      const res = await api.importGrafanaDashboard(currentProject.grafana_connection_id, dashboardUrl);
      setImported(res);
      const nextItems: SelectablePanelItem[] = [];
      for (const panel of res.panels) {
        panel.targets.forEach((t, idx) => {
          const suffix = panel.targets.length > 1 ? ` (${t.ref_id || idx + 1})` : '';
          nextItems.push({
            key: `${panel.panel_id}-${t.ref_id || idx}`,
            selected: true,
            panel_id: panel.panel_id,
            name: `${panel.title}${suffix}`,
            datasource_uid: panel.datasource_uid || (metricDS[0]?.uid ?? ''),
            promql_query: t.expr,
            detector_type: guessDetector(panel.title),
            direction: 'both',
          });
        });
      }
      setItems(nextItems);
      if (nextItems.length === 0) {
        setImportErr('В этом дашборде не найдено панелей с PromQL-запросами.');
      }
    } catch (err) {
      setImportErr((err as Error).message);
    } finally {
      setImporting(false);
    }
  };

  const handleSaveSelected = async () => {
    if (!currentProject || !imported) return;
    const chosen = items.filter((it) => it.selected && it.promql_query.trim() && it.datasource_uid.trim());
    if (chosen.length === 0) {
      setImportErr('Отметьте хотя бы один график (и убедитесь, что заполнен Datasource UID).');
      return;
    }
    setSavingBatch(true);
    setImportErr('');
    try {
      await api.batchCreateMonitors(
        currentProject.id,
        chosen.map((it) => ({
          name: it.name,
          dashboard_uid: imported.dashboard_uid,
          dashboard_title: imported.dashboard_title,
          panel_id: it.panel_id,
          datasource_uid: it.datasource_uid,
          promql_query: it.promql_query,
          detector_type: it.detector_type,
          direction: it.direction,
          sensitivity: 3.0,
          lookback_minutes: it.detector_type === 'trend' ? 180 : 60,
          step_sec: 60,
          enabled: true,
        }))
      );
      setImported(null);
      setItems([]);
      setDashboardUrl('');
      await load();
    } catch (err) {
      setImportErr((err as Error).message);
    } finally {
      setSavingBatch(false);
    }
  };

  const handleCreateManual = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!currentProject) return;
    try {
      await api.createMonitor(currentProject.id, {
        name: mName,
        datasource_uid: mDsUid,
        promql_query: mPromql,
        detector_type: mDetector,
        threshold_max: mThMax !== '' ? Number(mThMax) : null,
        threshold_min: mThMin !== '' ? Number(mThMin) : null,
        sensitivity: 3.0,
        direction: 'both',
        lookback_minutes: mLookback,
        step_sec: 60,
        enabled: true,
      });
      setMName('');
      setMPromql('');
      setMThMax('');
      setMThMin('');
      setShowManual(false);
      await load();
    } catch (err) {
      alert((err as Error).message);
    }
  };

  const runLiveCheck = async (mon: MetricMonitor) => {
    setCheckingId(mon.id);
    setCheckErr((prev) => ({ ...prev, [mon.id]: '' }));
    try {
      const res = await api.checkMonitor(mon.id, true);
      setCheckResults((prev) => ({ ...prev, [mon.id]: res }));
      await load();
    } catch (err) {
      setCheckErr((prev) => ({ ...prev, [mon.id]: (err as Error).message }));
    } finally {
      setCheckingId(null);
    }
  };

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold text-slate-100 flex items-center gap-2">
            <Activity className="w-6 h-6 text-orange-400" /> Графики и метрики (Prometheus)
          </h1>
          <p className="text-sm text-slate-400 mt-0.5">
            Импортируйте панели прямо из дашборда Grafana — сервис сам отследит всплески, падения и утечки, подтянет логи из Loki и найдёт причину в GitLab
          </p>
        </div>
        <button
          onClick={() => setShowManual((v) => !v)}
          className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg text-sm bg-slate-800 hover:bg-slate-700 border border-slate-700"
        >
          <Plus className="w-4 h-4" /> Добавить PromQL вручную
        </button>
      </div>

      {/* Dashboard Import Wizard */}
      <section className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
        <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
          <Download className="w-5 h-5 text-indigo-400" /> Импорт графиков из дашборда Grafana
        </div>

        {projects.length === 0 ? (
          <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-200">
            Сначала создайте проект во вкладке «Проекты», чтобы привязать к нему графики наблюдаемости.
          </div>
        ) : (
          <form onSubmit={handleLoadDashboard} className="grid grid-cols-1 md:grid-cols-12 gap-3 items-end">
            <div className="md:col-span-3">
              <label className="block text-xs text-slate-400 mb-1">Проект</label>
              <select
                value={selectedProjectId}
                onChange={(e) => setSelectedProjectId(e.target.value)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              >
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="md:col-span-7">
              <label className="block text-xs text-slate-400 mb-1">
                Ссылка на дашборд Grafana (поддерживаются `var-*` параметры из URL) или UID
              </label>
              <input
                required
                value={dashboardUrl}
                onChange={(e) => setDashboardUrl(e.target.value)}
                placeholder="https://grafana.company.local/d/abc123XYZ/service-metrics?var-app=billing"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
            <div className="md:col-span-2">
              <button
                type="submit"
                disabled={importing || !selectedProjectId}
                className="w-full inline-flex items-center justify-center gap-2 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
              >
                {importing ? <Loader2 className="w-4 h-4 animate-spin" /> : <Download className="w-4 h-4" />}
                Загрузить
              </button>
            </div>
          </form>
        )}

        {importErr && (
          <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-300">
            {importErr}
          </div>
        )}

        {/* Imported panels selection list */}
        {imported && items.length > 0 && (
          <div className="space-y-4 pt-3 border-t border-slate-800">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-sm font-semibold text-slate-100">
                  Дашборд: {imported.dashboard_title} ({items.filter((i) => i.selected).length} из {items.length} выбрано)
                </div>
                {Object.keys(imported.variables || {}).length > 0 && (
                  <div className="flex flex-wrap gap-1.5 mt-1">
                    {Object.entries(imported.variables).map(([k, v]) => (
                      <span
                        key={k}
                        className="px-2 py-0.5 rounded text-[11px] font-mono bg-slate-800 text-slate-300"
                      >
                        ${k}={v}
                      </span>
                    ))}
                  </div>
                )}
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    const allSelected = items.every((i) => i.selected);
                    setItems((prev) => prev.map((i) => ({ ...i, selected: !allSelected })));
                  }}
                  className="px-3 py-1.5 rounded-lg text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                >
                  {items.every((i) => i.selected) ? 'Снять все' : 'Выбрать все'}
                </button>
                <button
                  type="button"
                  disabled={savingBatch}
                  onClick={handleSaveSelected}
                  className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg text-xs font-medium bg-emerald-600 hover:bg-emerald-500 text-white disabled:opacity-50"
                >
                  {savingBatch ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
                  Подключить выбранные графики
                </button>
              </div>
            </div>

            <div className="space-y-2.5 max-h-[420px] overflow-y-auto pr-1">
              {items.map((item, idx) => (
                <div
                  key={item.key}
                  className={`p-3.5 rounded-xl border transition space-y-2 ${
                    item.selected
                      ? 'bg-slate-950/90 border-indigo-500/40'
                      : 'bg-slate-950/40 border-slate-800 opacity-60'
                  }`}
                >
                  <div className="flex flex-wrap items-center gap-3">
                    <button
                      type="button"
                      onClick={() =>
                        setItems((prev) =>
                          prev.map((x, i) => (i === idx ? { ...x, selected: !x.selected } : x))
                        )
                      }
                      className="text-indigo-400 hover:text-indigo-300"
                    >
                      {item.selected ? <CheckSquare className="w-5 h-5" /> : <Square className="w-5 h-5 text-slate-500" />}
                    </button>
                    <input
                      value={item.name}
                      onChange={(e) =>
                        setItems((prev) => prev.map((x, i) => (i === idx ? { ...x, name: e.target.value } : x)))
                      }
                      className="flex-1 min-w-[180px] px-2.5 py-1 rounded bg-slate-900 border border-slate-800 text-sm font-medium text-slate-100"
                    />
                    <select
                      value={item.detector_type}
                      onChange={(e) =>
                        setItems((prev) =>
                          prev.map((x, i) =>
                            i === idx ? { ...x, detector_type: e.target.value as MetricDetectorType } : x
                          )
                        )
                      }
                      className="px-2.5 py-1 rounded bg-slate-900 border border-slate-800 text-xs text-slate-200"
                    >
                      <option value="spike">Всплески / падения (Z-score)</option>
                      <option value="trend">Утечка / монотонный рост</option>
                      <option value="threshold">Порог (Threshold)</option>
                    </select>
                    <input
                      value={item.datasource_uid}
                      onChange={(e) =>
                        setItems((prev) =>
                          prev.map((x, i) => (i === idx ? { ...x, datasource_uid: e.target.value } : x))
                        )
                      }
                      placeholder="Prometheus UID"
                      className="w-40 px-2.5 py-1 rounded bg-slate-900 border border-slate-800 text-xs font-mono text-slate-300"
                    />
                  </div>
                  <input
                    value={item.promql_query}
                    onChange={(e) =>
                      setItems((prev) =>
                        prev.map((x, i) => (i === idx ? { ...x, promql_query: e.target.value } : x))
                      )
                    }
                    className="w-full px-2.5 py-1.5 rounded bg-black/50 border border-slate-800 text-xs font-mono text-sky-200"
                  />
                </div>
              ))}
            </div>
          </div>
        )}
      </section>

      {/* Manual PromQL monitor form */}
      {showManual && currentProject && (
        <form onSubmit={handleCreateManual} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
          <div className="text-sm font-semibold text-slate-100">
            Новый PromQL-монитор для проекта «{currentProject.name}»
          </div>
          <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Название графика</label>
              <input
                required
                value={mName}
                onChange={(e) => setMName(e.target.value)}
                placeholder="HTTP p95 Latency"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Prometheus Datasource</label>
              {metricDS.length > 0 ? (
                <select
                  required
                  value={mDsUid}
                  onChange={(e) => setMDsUid(e.target.value)}
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                >
                  {metricDS.map((d) => (
                    <option key={d.uid} value={d.uid}>
                      {d.name} ({d.uid})
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  required
                  value={mDsUid}
                  onChange={(e) => setMDsUid(e.target.value)}
                  placeholder="prometheus-uid"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              )}
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Детектор</label>
              <select
                value={mDetector}
                onChange={(e) => setMDetector(e.target.value as MetricDetectorType)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              >
                <option value="spike">Всплески / падения (Z-score)</option>
                <option value="threshold">Порог (Min / Max)</option>
                <option value="trend">Утечка / тренд роста</option>
              </select>
            </div>
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">PromQL-запрос</label>
            <input
              required
              value={mPromql}
              onChange={(e) => setMPromql(e.target.value)}
              placeholder='histogram_quantile(0.95, sum(rate(http_request_duration_seconds_bucket{app="billing"}[5m])) by (le))'
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono"
            />
          </div>
          <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Окно анализа (мин)</label>
              <input
                type="number"
                min={10}
                value={mLookback}
                onChange={(e) => setMLookback(Number(e.target.value))}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              />
            </div>
            {mDetector === 'threshold' && (
              <>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Порог MAX (алерт если выше)</label>
                  <input
                    type="number"
                    step="any"
                    value={mThMax}
                    onChange={(e) => setMThMax(e.target.value)}
                    placeholder="1.5"
                    className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Порог MIN (алерт если ниже)</label>
                  <input
                    type="number"
                    step="any"
                    value={mThMin}
                    onChange={(e) => setMThMin(e.target.value)}
                    placeholder="0.1"
                    className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
                  />
                </div>
              </>
            )}
          </div>
          <div className="flex gap-2">
            <button
              type="submit"
              className="px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
            >
              Сохранить монитор
            </button>
          </div>
        </form>
      )}

      {/* Monitors List */}
      <section className="space-y-3">
        <h2 className="text-sm font-semibold text-slate-300">Подключённые графики ({monitors.length})</h2>
        {monitors.length === 0 ? (
          <div className="p-8 rounded-xl bg-slate-900/50 border border-slate-800 text-center text-xs text-slate-500">
            Графики ещё не подключены. Вставьте ссылку на дашборд Grafana выше, чтобы выбрать панели галочками.
          </div>
        ) : (
          monitors.map((mon) => {
            const live = checkResults[mon.id];
            return (
              <div key={mon.id} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-3">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-sm text-slate-100">{mon.name}</span>
                      <span className="px-2 py-0.5 rounded text-[10px] font-medium bg-slate-800 text-slate-300 border border-slate-700">
                        {mon.project_name || mon.project_id}
                      </span>
                      <span className="px-2 py-0.5 rounded text-[10px] font-medium bg-indigo-500/15 text-indigo-300 border border-indigo-500/30 uppercase">
                        {mon.detector_type}
                      </span>
                      {mon.last_status === 'anomaly' && (
                        <span className="px-2 py-0.5 rounded text-[10px] font-semibold bg-red-500/20 text-red-300 border border-red-500/40">
                          АНОМАЛИЯ
                        </span>
                      )}
                      {mon.last_status === 'ok' && (
                        <span className="px-2 py-0.5 rounded text-[10px] font-semibold bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                          НОРМА
                        </span>
                      )}
                      {!mon.enabled && (
                        <span className="px-2 py-0.5 rounded text-[10px] bg-slate-700 text-slate-400">ПАУЗА</span>
                      )}
                    </div>
                    <div className="text-xs font-mono text-slate-400 mt-1 break-all">{mon.promql_query}</div>
                    <div className="text-[11px] text-slate-500 mt-1 flex flex-wrap gap-3">
                      {mon.dashboard_title && <span>Дашборд: {mon.dashboard_title}</span>}
                      <span>Окно: {mon.lookback_minutes} мин</span>
                      {mon.last_value !== undefined && mon.last_value !== null && (
                        <span>Последнее значение: {mon.last_value.toFixed(3)}</span>
                      )}
                      {mon.last_check_at && <span>Проверка: {formatTime(mon.last_check_at)}</span>}
                    </div>
                    {mon.last_error && (
                      <div className="text-xs text-rose-400 mt-1">Ошибка: {mon.last_error}</div>
                    )}
                    {checkErr[mon.id] && (
                      <div className="text-xs text-rose-400 mt-1">Ошибка проверки: {checkErr[mon.id]}</div>
                    )}
                  </div>

                  <div className="flex items-center gap-2 shrink-0">
                    <button
                      disabled={checkingId === mon.id}
                      onClick={() => runLiveCheck(mon)}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
                    >
                      <RefreshCw className={`w-3.5 h-3.5 ${checkingId === mon.id ? 'animate-spin' : ''}`} />
                      Проверить сейчас
                    </button>
                    <button
                      onClick={async () => {
                        await api.updateMonitor(mon.id, { ...mon, enabled: !mon.enabled });
                        await load();
                      }}
                      className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700"
                      title={mon.enabled ? 'Пауза' : 'Включить'}
                    >
                      {mon.enabled ? <Pause className="w-3.5 h-3.5" /> : <Play className="w-3.5 h-3.5" />}
                    </button>
                    <button
                      onClick={async () => {
                        if (!confirm(`Удалить график "${mon.name}"?`)) return;
                        await api.deleteMonitor(mon.id);
                        await load();
                      }}
                      className="p-1.5 rounded-lg text-rose-400 hover:bg-rose-500/10"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                </div>

                {live && live.evaluation.snapshot && (
                  <div className="space-y-2 pt-2 border-t border-slate-800">
                    <div
                      className={`text-xs font-medium ${
                        live.evaluation.triggered ? 'text-orange-300' : 'text-emerald-300'
                      }`}
                    >
                      {live.evaluation.triggered
                        ? `Аномалия обнаружена: ${live.evaluation.snapshot.reason}${
                            live.incident_id ? ' (создан инцидент и выполнен AI-разбор!)' : ''
                          }`
                        : `Аномалий не обнаружено (рядов: ${live.evaluation.series_count})`}
                    </div>
                    <MetricChart snapshot={live.evaluation.snapshot} triggered={live.evaluation.triggered} />
                  </div>
                )}
              </div>
            );
          })
        )}
      </section>
    </div>
  );
}

function guessDetector(title: string): MetricDetectorType {
  const t = title.toLowerCase();
  if (t.includes('mem') || t.includes('rss') || t.includes('heap') || t.includes('goroutine') || t.includes('disk') || t.includes('lag')) {
    return 'trend';
  }
  return 'spike';
}
