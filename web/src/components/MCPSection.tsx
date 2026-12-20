import { useEffect, useMemo, useState } from 'react';
import {
  Blocks,
  CheckCircle2,
  Globe,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  ShieldCheck,
  Terminal,
  Trash2,
  XCircle,
} from 'lucide-react';
import { api } from '../api';
import type {
  MCPServer,
  MCPToolInfo,
  MCPToolPolicy,
  MCPTransportType,
  Project,
} from '../types';

interface KVRow {
  key: string;
  value: string;
  saved?: boolean;
}

const WRITE_LIKE_RE =
  /(^|[_\-.])(create|update|delete|remove|drop|set|write|put|post|patch|insert|upsert|exec|execute|run|refund|cancel|revoke|modify|edit|send|trigger|restart|kill|apply|publish)([_\-.]|$)/i;

function isLikelyWriteTool(tool: MCPToolInfo): boolean {
  if (tool.destructive_hint === true) return true;
  if (tool.read_only_hint === true) return false;
  if (tool.read_only_hint === false) return true;
  return WRITE_LIKE_RE.test(tool.name);
}

function parseArgsText(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);
}

function kvToMap(rows: KVRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of rows) {
    const k = row.key.trim();
    if (!k) continue;
    out[k] = row.value;
  }
  return out;
}

export function MCPSection({ projects }: { projects: Project[] }) {
  const [servers, setServers] = useState<MCPServer[]>([]);
  const [editing, setEditing] = useState<MCPServer | null>(null);

  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [transport, setTransport] = useState<MCPTransportType>('http');
  const [url, setUrl] = useState('');
  const [headers, setHeaders] = useState<KVRow[]>([]);
  const [command, setCommand] = useState('');
  const [argsText, setArgsText] = useState('');
  const [envRows, setEnvRows] = useState<KVRow[]>([]);
  const [timeoutSec, setTimeoutSec] = useState(30);
  const [enabled, setEnabled] = useState(true);

  const [toolPolicy, setToolPolicy] = useState<MCPToolPolicy>('all_except_disabled');
  const [allowedTools, setAllowedTools] = useState<string[]>([]);
  const [disabledTools, setDisabledTools] = useState<string[]>([]);
  const [discoveredTools, setDiscoveredTools] = useState<MCPToolInfo[]>([]);
  const [toolSearch, setToolSearch] = useState('');

  const [testBusy, setTestBusy] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [saving, setSaving] = useState(false);
  const [savedTestMsg, setSavedTestMsg] = useState<Record<string, { ok: boolean; msg: string }>>({});
  const [testingId, setTestingId] = useState<string | null>(null);

  const load = async () => {
    const list = await api.listMCPServers();
    setServers(list);
  };

  useEffect(() => {
    void load();
  }, []);

  const resetForm = () => {
    setEditing(null);
    setName('');
    setDescription('');
    setTransport('http');
    setUrl('');
    setHeaders([]);
    setCommand('');
    setArgsText('');
    setEnvRows([]);
    setTimeoutSec(30);
    setEnabled(true);
    setToolPolicy('all_except_disabled');
    setAllowedTools([]);
    setDisabledTools([]);
    setDiscoveredTools([]);
    setToolSearch('');
    setTestResult(null);
  };

  const startEdit = (srv: MCPServer) => {
    setEditing(srv);
    setName(srv.name);
    setDescription(srv.description || '');
    setTransport(srv.transport || 'http');
    setUrl(srv.url || '');
    setHeaders((srv.header_keys || []).map((k) => ({ key: k, value: '', saved: true })));
    setCommand(srv.command || '');
    setArgsText((srv.args || []).join('\n'));
    setEnvRows((srv.env_keys || []).map((k) => ({ key: k, value: '', saved: true })));
    setTimeoutSec(srv.timeout_sec || 30);
    setEnabled(srv.enabled);
    setToolPolicy(srv.tool_policy || 'all_except_disabled');
    setAllowedTools(srv.allowed_tools || []);
    setDisabledTools(srv.disabled_tools || []);
    setDiscoveredTools(srv.cached_tools || []);
    setToolSearch('');
    setTestResult(null);
  };

  const buildPayload = (): Partial<MCPServer> => ({
    id: editing?.id,
    name: name.trim(),
    description: description.trim(),
    transport,
    url: transport === 'http' ? url.trim() : '',
    headers: transport === 'http' ? kvToMap(headers) : {},
    command: transport === 'stdio' ? command.trim() : '',
    args: transport === 'stdio' ? parseArgsText(argsText) : [],
    env: transport === 'stdio' ? kvToMap(envRows) : {},
    tool_policy: toolPolicy,
    allowed_tools: allowedTools,
    disabled_tools: disabledTools,
    cached_tools: discoveredTools,
    timeout_sec: timeoutSec,
    enabled,
  });

  const handleTest = async () => {
    setTestBusy(true);
    setTestResult(null);
    try {
      const res = await api.testMCPServerDirect(buildPayload());
      if (res.ok) {
        const tools = res.tools || [];
        setDiscoveredTools(tools);
        setTestResult({
          ok: true,
          msg: `Подключено! Найдено инструментов: ${tools.length} (разрешено текущими настройками: ${res.allowed_count ?? tools.length})`,
        });
      } else {
        setTestResult({ ok: false, msg: res.error || 'Не удалось подключиться к MCP' });
      }
    } catch (err) {
      setTestResult({ ok: false, msg: (err as Error).message });
    } finally {
      setTestBusy(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setTestResult(null);
    try {
      const payload = buildPayload();
      if (editing) {
        await api.updateMCPServer(editing.id, payload);
      } else {
        await api.createMCPServer(payload);
      }
      resetForm();
      await load();
    } catch (err) {
      setTestResult({ ok: false, msg: (err as Error).message });
    } finally {
      setSaving(false);
    }
  };

  const isToolEnabled = (toolName: string) => {
    if (toolPolicy === 'allowlist') {
      return allowedTools.includes(toolName);
    }
    return !disabledTools.includes(toolName);
  };

  const toggleTool = (toolName: string) => {
    if (toolPolicy === 'allowlist') {
      setAllowedTools((prev) =>
        prev.includes(toolName) ? prev.filter((x) => x !== toolName) : [...prev, toolName]
      );
    } else {
      setDisabledTools((prev) =>
        prev.includes(toolName) ? prev.filter((x) => x !== toolName) : [...prev, toolName]
      );
    }
  };

  const applyReadOnlyPreset = () => {
    if (discoveredTools.length === 0) return;
    const ro = discoveredTools.filter((t) => !isLikelyWriteTool(t)).map((t) => t.name);
    const wr = discoveredTools.filter((t) => isLikelyWriteTool(t)).map((t) => t.name);
    if (toolPolicy === 'allowlist') {
      setAllowedTools(ro);
    } else {
      setDisabledTools(wr);
    }
  };

  const enableAllTools = () => {
    if (toolPolicy === 'allowlist') {
      setAllowedTools(discoveredTools.map((t) => t.name));
    } else {
      setDisabledTools([]);
    }
  };

  const disableAllTools = () => {
    if (toolPolicy === 'allowlist') {
      setAllowedTools([]);
    } else {
      setDisabledTools(discoveredTools.map((t) => t.name));
    }
  };

  const filteredTools = useMemo(() => {
    const q = toolSearch.trim().toLowerCase();
    if (!q) return discoveredTools;
    return discoveredTools.filter(
      (t) =>
        t.name.toLowerCase().includes(q) ||
        (t.description || '').toLowerCase().includes(q)
    );
  }, [discoveredTools, toolSearch]);

  const countAllowedForServer = (srv: MCPServer) => {
    const tools = srv.cached_tools || [];
    if (tools.length === 0) return null;
    if (srv.tool_policy === 'allowlist') {
      const set = new Set(srv.allowed_tools || []);
      return { allowed: tools.filter((t) => set.has(t.name)).length, total: tools.length };
    }
    const disabled = new Set(srv.disabled_tools || []);
    return { allowed: tools.filter((t) => !disabled.has(t.name)).length, total: tools.length };
  };

  return (
    <section className="grid grid-cols-1 lg:grid-cols-2 gap-6 pt-4 border-t border-slate-800">
      <form onSubmit={handleSubmit} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
            <Blocks className="w-5 h-5 text-emerald-400" />
            {editing ? `Изменение MCP: ${editing.name}` : 'MCP-серверы продуктов'}
          </div>
          {editing && (
            <button
              type="button"
              onClick={resetForm}
              className="text-xs text-slate-400 hover:text-slate-200"
            >
              Отменить
            </button>
          )}
        </div>
        <p className="text-xs text-slate-500">
          Подключите MCP-сервер продукта (удалённый HTTP/SSE или локальный stdio), чтобы ИИ в чате расследований
          мог получать реальные бизнес-данные (заказы, пользователей, биллинг, БД) и сопоставлять их с кодом и логами.
          Секреты заголовков и env шифруются в SQLite.
        </p>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Название</label>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Billing MCP / Admin API"
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 focus:outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">Таймаут (сек)</label>
            <input
              type="number"
              min={5}
              max={300}
              value={timeoutSec}
              onChange={(e) => setTimeoutSec(Number(e.target.value) || 30)}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 focus:outline-none focus:border-emerald-500"
            />
          </div>
        </div>

        <div>
          <label className="block text-xs text-slate-400 mb-1">Описание для ИИ (опционально)</label>
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Данные о пользователях, заказах, подписках и балансах в проде"
            className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-100 focus:outline-none focus:border-emerald-500"
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="inline-flex rounded-lg bg-slate-950 p-0.5 border border-slate-800">
            <button
              type="button"
              onClick={() => setTransport('http')}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium transition ${
                transport === 'http'
                  ? 'bg-emerald-600 text-white'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <Globe className="w-3.5 h-3.5" /> HTTP / SSE
            </button>
            <button
              type="button"
              onClick={() => setTransport('stdio')}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium transition ${
                transport === 'stdio'
                  ? 'bg-emerald-600 text-white'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <Terminal className="w-3.5 h-3.5" /> Локальный (stdio)
            </button>
          </div>
          <label className="inline-flex items-center gap-2 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={enabled}
              onChange={(e) => setEnabled(e.target.checked)}
              className="rounded accent-emerald-500"
            />
            Включён
          </label>
        </div>

        {transport === 'http' ? (
          <div className="space-y-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">URL MCP-сервера (Streamable HTTP или /sse)</label>
              <input
                required
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://mcp.internal.example.com/mcp"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono text-slate-100 focus:outline-none focus:border-emerald-500"
              />
            </div>

            <KVEditor
              title="HTTP-заголовки (шифруются)"
              keyPlaceholder="Authorization"
              valuePlaceholder="Bearer ..."
              rows={headers}
              onChange={setHeaders}
            />
          </div>
        ) : (
          <div className="space-y-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Команда запуска</label>
              <input
                required
                value={command}
                onChange={(e) => setCommand(e.target.value)}
                placeholder="npx / uvx / python3 / /usr/local/bin/my-mcp"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono text-slate-100 focus:outline-none focus:border-emerald-500"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Аргументы (по одному на строку)</label>
              <textarea
                rows={3}
                value={argsText}
                onChange={(e) => setArgsText(e.target.value)}
                placeholder={'-y\n@modelcontextprotocol/server-postgres\npostgres://...'}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono text-slate-100 focus:outline-none focus:border-emerald-500"
              />
            </div>
            <KVEditor
              title="Переменные окружения (шифруются)"
              keyPlaceholder="DATABASE_URL"
              valuePlaceholder="postgres://..."
              rows={envRows}
              onChange={setEnvRows}
            />
          </div>
        )}

        {/* Tool Restrictions */}
        <div className="p-3.5 rounded-lg bg-slate-950/80 border border-slate-800 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-200">
              <ShieldCheck className="w-4 h-4 text-emerald-400" />
              Доступные инструменты MCP
            </div>
            <select
              value={toolPolicy}
              onChange={(e) => setToolPolicy(e.target.value as MCPToolPolicy)}
              className="px-2 py-1 rounded bg-slate-900 border border-slate-700 text-xs text-slate-200"
            >
              <option value="all_except_disabled">Разрешить все (кроме выключенных)</option>
              <option value="allowlist">Только выбранные (allowlist)</option>
            </select>
          </div>

          {discoveredTools.length === 0 ? (
            <p className="text-[11px] text-slate-500">
              Нажмите «Проверить и загрузить инструменты», чтобы увидеть список tools сервера и при необходимости
              отключить изменяющие (write) инструменты.
            </p>
          ) : (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  value={toolSearch}
                  onChange={(e) => setToolSearch(e.target.value)}
                  placeholder="Фильтр инструментов…"
                  className="flex-1 min-w-[140px] px-2.5 py-1 rounded bg-slate-900 border border-slate-800 text-xs text-slate-200 focus:outline-none focus:border-emerald-500"
                />
                <button
                  type="button"
                  onClick={applyReadOnlyPreset}
                  className="px-2 py-1 rounded text-[11px] bg-emerald-500/15 text-emerald-300 border border-emerald-500/30 hover:bg-emerald-500/25"
                >
                  Только read-only
                </button>
                <button
                  type="button"
                  onClick={enableAllTools}
                  className="px-2 py-1 rounded text-[11px] bg-slate-800 text-slate-300 hover:bg-slate-700"
                >
                  Все
                </button>
                <button
                  type="button"
                  onClick={disableAllTools}
                  className="px-2 py-1 rounded text-[11px] bg-slate-800 text-slate-400 hover:bg-slate-700"
                >
                  Ни одного
                </button>
              </div>
              <div className="max-h-52 overflow-y-auto space-y-1 pr-1">
                {filteredTools.map((tool) => {
                  const checked = isToolEnabled(tool.name);
                  const writeLike = isLikelyWriteTool(tool);
                  return (
                    <label
                      key={tool.name}
                      className={`flex items-start gap-2 p-2 rounded-lg border text-xs cursor-pointer transition ${
                        checked
                          ? 'bg-slate-900/90 border-slate-700 text-slate-200'
                          : 'bg-slate-950/60 border-slate-800/70 text-slate-500'
                      }`}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleTool(tool.name)}
                        className="mt-0.5 rounded accent-emerald-500"
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-mono font-medium break-all">{tool.name}</span>
                          {writeLike ? (
                            <span className="px-1.5 py-0.5 rounded text-[10px] bg-amber-500/15 text-amber-300 border border-amber-500/30">
                              write?
                            </span>
                          ) : (
                            <span className="px-1.5 py-0.5 rounded text-[10px] bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                              read-only
                            </span>
                          )}
                        </div>
                        {tool.description && (
                          <p className="text-[11px] text-slate-400 mt-0.5 line-clamp-2">{tool.description}</p>
                        )}
                      </div>
                    </label>
                  );
                })}
              </div>
            </div>
          )}
        </div>

        {testResult && (
          <div
            className={`p-2.5 rounded-lg text-xs flex items-start gap-2 border ${
              testResult.ok
                ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
                : 'bg-rose-500/10 border-rose-500/30 text-rose-300'
            }`}
          >
            {testResult.ok ? (
              <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" />
            ) : (
              <XCircle className="w-4 h-4 shrink-0 mt-0.5" />
            )}
            <span className="break-all">{testResult.msg}</span>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2 pt-1">
          <button
            type="button"
            disabled={testBusy}
            onClick={handleTest}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 disabled:opacity-50"
          >
            {testBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
            Проверить и загрузить инструменты
          </button>
          <button
            type="submit"
            disabled={saving}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-medium bg-emerald-600 hover:bg-emerald-500 text-white disabled:opacity-50"
          >
            <Plus className="w-3.5 h-3.5" />
            {editing ? 'Сохранить MCP' : 'Добавить MCP'}
          </button>
        </div>
      </form>

      <div className="space-y-3">
        <h2 className="text-sm font-semibold text-slate-300">Сохранённые MCP-серверы ({servers.length})</h2>
        {servers.length === 0 ? (
          <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 text-sm text-slate-500">
            MCP-серверов пока нет. Добавьте хотя бы один и привяжите его к проекту во вкладке «Проекты», чтобы ИИ в
            разделе «Расследование» мог ходить за данными в продукт.
          </div>
        ) : (
          servers.map((srv) => {
            const counts = countAllowedForServer(srv);
            const linkedProjects = projects.filter((p) => (p.mcp_server_ids || []).includes(srv.id));
            return (
              <div key={srv.id} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-2.5">
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium text-slate-100">{srv.name}</span>
                      <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-slate-800 text-slate-300 border border-slate-700 uppercase">
                        {srv.transport}
                      </span>
                      {!srv.enabled && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] bg-slate-800 text-slate-500">
                          выключен
                        </span>
                      )}
                      {counts && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                          tools: {counts.allowed}/{counts.total}
                        </span>
                      )}
                    </div>
                    {srv.description && <div className="text-xs text-slate-400 mt-1">{srv.description}</div>}
                    <div className="text-[11px] font-mono text-slate-500 mt-1 break-all">
                      {srv.transport === 'stdio'
                        ? [srv.command, ...(srv.args || [])].join(' ')
                        : srv.url}
                    </div>
                    {linkedProjects.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5 mt-2">
                        <span className="text-[11px] text-slate-500">Проекты:</span>
                        {linkedProjects.map((p) => (
                          <span
                            key={p.id}
                            className="px-1.5 py-0.5 rounded text-[10px] bg-indigo-500/15 text-indigo-300 border border-indigo-500/30"
                          >
                            {p.name}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>

                  <div className="flex items-center gap-1.5 shrink-0">
                    <button
                      onClick={() => startEdit(srv)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                    >
                      <Pencil className="w-3.5 h-3.5" /> Изменить
                    </button>
                    <button
                      disabled={testingId === srv.id}
                      onClick={async () => {
                        setTestingId(srv.id);
                        try {
                          const res = await api.testMCPServerSaved(srv.id);
                          setSavedTestMsg((prev) => ({
                            ...prev,
                            [srv.id]: {
                              ok: res.ok,
                              msg: res.ok
                                ? `OK: инструментов ${res.total_count ?? 0}, разрешено ${res.allowed_count ?? 0}`
                                : res.error || 'Ошибка',
                            },
                          }));
                          if (res.ok) await load();
                        } finally {
                          setTestingId(null);
                        }
                      }}
                      className="px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50"
                    >
                      {testingId === srv.id ? '…' : 'Тест'}
                    </button>
                    <button
                      onClick={async () => {
                        if (!confirm(`Удалить MCP-сервер "${srv.name}"?`)) return;
                        await api.deleteMCPServer(srv.id);
                        if (editing?.id === srv.id) resetForm();
                        await load();
                      }}
                      className="p-1.5 rounded text-rose-400 hover:bg-rose-500/10"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                </div>

                {savedTestMsg[srv.id] && (
                  <div
                    className={`p-2 rounded-lg text-xs flex items-start gap-2 border ${
                      savedTestMsg[srv.id].ok
                        ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
                        : 'bg-rose-500/10 border-rose-500/30 text-rose-300'
                    }`}
                  >
                    {savedTestMsg[srv.id].ok ? (
                      <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" />
                    ) : (
                      <XCircle className="w-4 h-4 shrink-0 mt-0.5" />
                    )}
                    <span className="break-all">{savedTestMsg[srv.id].msg}</span>
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>
    </section>
  );
}

function KVEditor({
  title,
  keyPlaceholder,
  valuePlaceholder,
  rows,
  onChange,
}: {
  title: string;
  keyPlaceholder: string;
  valuePlaceholder: string;
  rows: KVRow[];
  onChange: (rows: KVRow[]) => void;
}) {
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <span className="text-xs text-slate-400">{title}</span>
        <button
          type="button"
          onClick={() => onChange([...rows, { key: '', value: '' }])}
          className="inline-flex items-center gap-1 text-xs text-emerald-400 hover:text-emerald-300"
        >
          <Plus className="w-3.5 h-3.5" /> Добавить
        </button>
      </div>
      {rows.length === 0 ? (
        <p className="text-[11px] text-slate-500">Не заданы</p>
      ) : (
        <div className="space-y-1.5">
          {rows.map((row, idx) => (
            <div key={idx} className="flex items-center gap-1.5">
              <input
                value={row.key}
                onChange={(e) => {
                  const next = [...rows];
                  next[idx] = { ...row, key: e.target.value };
                  onChange(next);
                }}
                placeholder={keyPlaceholder}
                className="w-2/5 px-2.5 py-1.5 rounded bg-slate-950 border border-slate-800 text-xs font-mono text-slate-200 focus:outline-none focus:border-emerald-500"
              />
              <input
                type="password"
                value={row.value}
                onChange={(e) => {
                  const next = [...rows];
                  next[idx] = { ...row, value: e.target.value };
                  onChange(next);
                }}
                placeholder={row.saved ? '•••••• (сохранён, пусто = оставить)' : valuePlaceholder}
                className="flex-1 px-2.5 py-1.5 rounded bg-slate-950 border border-slate-800 text-xs font-mono text-slate-200 focus:outline-none focus:border-emerald-500"
              />
              <button
                type="button"
                onClick={() => onChange(rows.filter((_, i) => i !== idx))}
                className="p-1.5 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-500/10"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
