import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Blocks,
  Bot,
  ChevronDown,
  ChevronRight,
  FolderGit2,
  Loader2,
  MessageSquarePlus,
  Send,
  Sparkles,
  Square,
  Trash2,
  User,
  Wrench,
} from 'lucide-react';
import { api } from '../api';
import type {
  AgentStep,
  ChatMessage,
  ChatSession,
  ChatSessionDetail,
  LLMProfile,
  MCPServer,
  Project,
} from '../types';
import { formatContextWindow, formatTime } from './badges';

const EXAMPLE_PROMPTS = [
  'Клиент жалуется, что операция не прошла, хотя ошибок в UI не было. Проверь состояние в продукте через MCP, логи и код — в чём причина?',
  'Разбери последние аномалии или странные статусы в сервисе за последние 3 часа: сопоставь данные MCP, логи Loki и бизнес-логику в коде.',
  'Как в нашем сервисе устроен флоу обработки заказа/платежа и где может теряться обновление статуса? Проверь код и свежие логи.',
];

function profileBadge(p: LLMProfile): string {
  const ctx =
    p.provider_type !== 'codex_cli' && p.provider_type !== 'cursor_cli'
      ? ` · CTX ${formatContextWindow(p.context_window > 0 ? p.context_window : p.effective_context_window)}`
      : '';
  switch (p.provider_type) {
    case 'cursor_cli':
      return `${p.name} (Cursor CLI${p.model ? ` · ${p.model}` : ''})`;
    case 'codex_cli':
      return `${p.name} (Codex CLI${p.model ? ` · ${p.model}` : ''})`;
    case 'anthropic':
      return `${p.name} (Claude · ${p.model}${ctx})`;
    default:
      return `${p.name} (${p.model}${ctx})`;
  }
}

function stepSourceBadge(tool: string): { label: string; cls: string } {
  const low = tool.toLowerCase();
  if (low.startsWith('mcp:')) {
    return { label: 'MCP', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' };
  }
  if (low === 'search_logs') {
    return { label: 'Loki', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' };
  }
  if (low === 'search_traces' || low === 'get_trace') {
    return { label: 'Jaeger', cls: 'bg-cyan-500/15 text-cyan-300 border-cyan-500/30' };
  }
  if (low === 'query_metrics') {
    return { label: 'Метрики', cls: 'bg-amber-500/15 text-amber-300 border-amber-500/30' };
  }
  if (['search_code', 'read_file', 'list_files', 'git_log', 'read'].includes(low)) {
    return { label: 'Код', cls: 'bg-indigo-500/15 text-indigo-300 border-indigo-500/30' };
  }
  return { label: 'Агент', cls: 'bg-slate-800 text-slate-300 border-slate-700' };
}

export function ChatPage({ onOpenConnections }: { onOpenConnections?: () => void }) {
  const [projects, setProjects] = useState<Project[]>([]);
  const [llms, setLlms] = useState<LLMProfile[]>([]);
  const [mcpServers, setMcpServers] = useState<MCPServer[]>([]);
  const [sessions, setSessions] = useState<ChatSession[]>([]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const [detail, setDetail] = useState<ChatSessionDetail | null>(null);

  // Draft controls when no session is selected yet
  const [draftProjectId, setDraftProjectId] = useState('');
  const [draftLlmId, setDraftLlmId] = useState('');
  const [draftExtraIds, setDraftExtraIds] = useState<string[]>([]);

  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [showExtras, setShowExtras] = useState(false);

  const bottomRef = useRef<HTMLDivElement>(null);

  const loadMeta = useCallback(async () => {
    const [p, l, m, s] = await Promise.all([
      api.listProjects(),
      api.listLLMProfiles(),
      api.listMCPServers(),
      api.listChatSessions(),
    ]);
    setProjects(p);
    setLlms(l);
    setMcpServers(m);
    setSessions(s);
    if (p.length > 0) {
      setDraftProjectId((cur) => cur || p[0].id);
      setDraftLlmId((cur) => cur || p[0].llm_profile_id || l[0]?.id || '');
    } else if (l.length > 0) {
      setDraftLlmId((cur) => cur || l[0].id);
    }
    if (s.length > 0) {
      setActiveId((cur) => cur ?? s[0].id);
    }
  }, []);

  useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  const loadDetail = useCallback(async (id: string) => {
    try {
      const d = await api.getChatSession(id);
      setDetail(d);
      setSessions((prev) =>
        prev.map((s) => (s.id === d.id ? { ...s, ...d, message_count: d.messages.length } : s))
      );
    } catch {
      setDetail(null);
    }
  }, []);

  useEffect(() => {
    if (!activeId) {
      setDetail(null);
      return;
    }
    void loadDetail(activeId);
  }, [activeId, loadDetail]);

  // Poll active session while investigation is running
  useEffect(() => {
    if (!activeId || detail?.status !== 'running') return;
    const timer = setInterval(() => {
      void loadDetail(activeId);
    }, 1200);
    return () => clearInterval(timer);
  }, [activeId, detail?.status, loadDetail]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, [detail?.messages.length, detail?.live_steps.length, detail?.status]);

  const currentProjectId = detail ? detail.project_id : draftProjectId;
  const currentLlmId = detail ? detail.llm_profile_id : draftLlmId;
  const currentExtraIds = detail ? detail.extra_project_ids || [] : draftExtraIds;

  const currentProject = useMemo(
    () => projects.find((p) => p.id === currentProjectId) || null,
    [projects, currentProjectId]
  );

  const currentLlm = useMemo(
    () => llms.find((l) => l.id === currentLlmId) || null,
    [llms, currentLlmId]
  );

  const contextMeter = useMemo(() => {
    if (!currentLlm || currentLlm.provider_type === 'codex_cli' || currentLlm.provider_type === 'cursor_cli') {
      return null;
    }
    const limit = currentLlm.context_window > 0 ? currentLlm.context_window : currentLlm.effective_context_window || 0;
    if (!limit) return null;
    const historyChars = (detail?.messages || []).reduce((acc, m) => acc + (m.content?.length || 0), 0);
    // Match backend conservative UTF-8 byte-to-token estimate (~3 bytes/token) + baseline system/tools overhead.
    const estimatedTokens = Math.round(historyChars / 2.2) + 800;
    const pct = Math.min(100, Math.round((estimatedTokens / limit) * 100));
    return { limit, estimatedTokens, pct, isAuto: currentLlm.context_window === 0 };
  }, [currentLlm, detail?.messages]);

  // Compute effective scope: primary + related + extra projects & their MCP servers
  const scopeInfo = useMemo(() => {
    if (!currentProject) return { scopeProjects: [] as Project[], mcps: [] as MCPServer[] };
    const seen = new Set<string>([currentProject.id]);
    const list: Project[] = [currentProject];
    for (const id of [...(currentProject.related_project_ids || []), ...currentExtraIds]) {
      if (seen.has(id)) continue;
      const found = projects.find((p) => p.id === id);
      if (found) {
        seen.add(id);
        list.push(found);
      }
    }
    const mcpSet = new Set<string>();
    const mcps: MCPServer[] = [];
    for (const p of list) {
      for (const mid of p.mcp_server_ids || []) {
        if (mcpSet.has(mid)) continue;
        const srv = mcpServers.find((m) => m.id === mid && m.enabled);
        if (srv) {
          mcpSet.add(mid);
          mcps.push(srv);
        }
      }
    }
    return { scopeProjects: list, mcps };
  }, [currentProject, currentExtraIds, projects, mcpServers]);

  const handleNewChat = () => {
    setActiveId(null);
    setDetail(null);
    setErrMsg('');
    if (projects.length > 0 && !draftProjectId) {
      setDraftProjectId(projects[0].id);
      setDraftLlmId(projects[0].llm_profile_id || llms[0]?.id || '');
    }
  };

  const handleProjectChange = async (newProjectId: string) => {
    const proj = projects.find((p) => p.id === newProjectId);
    if (!detail) {
      setDraftProjectId(newProjectId);
      if (proj?.llm_profile_id) setDraftLlmId(proj.llm_profile_id);
      setDraftExtraIds((prev) => prev.filter((id) => id !== newProjectId));
      return;
    }
    const updated = await api.updateChatSession(detail.id, {
      project_id: newProjectId,
      extra_project_ids: (detail.extra_project_ids || []).filter((id) => id !== newProjectId),
    });
    setDetail((prev) => (prev ? { ...prev, ...updated } : null));
    setSessions((prev) => prev.map((s) => (s.id === updated.id ? { ...s, ...updated } : s)));
  };

  const handleLlmChange = async (newLlmId: string) => {
    if (!detail) {
      setDraftLlmId(newLlmId);
      return;
    }
    const updated = await api.updateChatSession(detail.id, { llm_profile_id: newLlmId });
    setDetail((prev) => (prev ? { ...prev, ...updated } : null));
    setSessions((prev) => prev.map((s) => (s.id === updated.id ? { ...s, ...updated } : s)));
  };

  const toggleExtraProject = async (pid: string) => {
    const next = currentExtraIds.includes(pid)
      ? currentExtraIds.filter((id) => id !== pid)
      : [...currentExtraIds, pid];
    if (!detail) {
      setDraftExtraIds(next);
      return;
    }
    const updated = await api.updateChatSession(detail.id, { extra_project_ids: next });
    setDetail((prev) => (prev ? { ...prev, ...updated } : null));
  };

  const handleSend = async (customText?: string) => {
    const text = (customText ?? input).trim();
    if (!text || sending || detail?.status === 'running') return;
    if (!currentProjectId) {
      setErrMsg('Сначала создайте проект во вкладке «Проекты».');
      return;
    }
    setSending(true);
    setErrMsg('');
    try {
      let targetId = activeId;
      if (!targetId) {
        const created = await api.createChatSession({
          project_id: currentProjectId,
          extra_project_ids: draftExtraIds,
          llm_profile_id: currentLlmId,
        });
        targetId = created.id;
        setActiveId(created.id);
        setDetail(created);
        setSessions((prev) => [created, ...prev]);
      }
      setInput('');
      const updated = await api.sendChatMessage(targetId, {
        content: text,
        llm_profile_id: currentLlmId,
      });
      setDetail(updated);
      setSessions((prev) => {
        const rest = prev.filter((s) => s.id !== updated.id);
        return [{ ...updated, message_count: updated.messages.length }, ...rest];
      });
    } catch (err) {
      setErrMsg((err as Error).message);
    } finally {
      setSending(false);
    }
  };

  const handleCancel = async () => {
    if (!detail) return;
    const updated = await api.cancelChatSession(detail.id);
    setDetail(updated);
  };

  const handleDeleteSession = async (id: string) => {
    await api.deleteChatSession(id);
    const next = sessions.filter((s) => s.id !== id);
    setSessions(next);
    if (activeId === id) {
      setActiveId(next[0]?.id ?? null);
      if (next.length === 0) setDetail(null);
    }
  };

  const isRunning = detail?.status === 'running';

  return (
    <div className="flex flex-col h-[calc(100vh-4rem)] min-h-[560px] gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold text-slate-100 flex items-center gap-2">
            <Sparkles className="w-5 h-5 text-indigo-400" />
            Комплексное расследование
          </h1>
          <p className="text-xs text-slate-400 mt-0.5">
            Задайте продуктовый или технический вопрос — ИИ сам сходит в MCP продукта, посмотрит логи Loki, трейсы
            Jaeger и исходный код проектов, чтобы дать цельное заключение.
          </p>
        </div>
        <button
          onClick={handleNewChat}
          className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
        >
          <MessageSquarePlus className="w-4 h-4" />
          Новый чат
        </button>
      </div>

      {projects.length === 0 ? (
        <div className="p-8 rounded-xl bg-slate-900 border border-slate-800 text-center space-y-2">
          <p className="text-sm text-slate-300">Пока нет ни одного проекта.</p>
          <p className="text-xs text-slate-500">
            Создайте проект во вкладке «Проекты» (и при желании привяжите к нему MCP-серверы), чтобы начать
            расследование.
          </p>
        </div>
      ) : (
        <div className="flex-1 min-h-0 grid grid-cols-1 lg:grid-cols-12 gap-4">
          {/* Left sidebar: chat sessions */}
          <aside className="lg:col-span-3 flex flex-col min-h-0 rounded-xl bg-slate-900 border border-slate-800 overflow-hidden">
            <div className="px-3.5 py-2.5 border-b border-slate-800 flex items-center justify-between">
              <span className="text-xs font-semibold text-slate-300">История ({sessions.length})</span>
            </div>
            <div className="flex-1 overflow-y-auto p-2 space-y-1">
              {sessions.length === 0 ? (
                <p className="text-xs text-slate-500 p-3 text-center">
                  История пуста. Задайте первый вопрос справа.
                </p>
              ) : (
                sessions.map((s) => {
                  const selected = s.id === activeId;
                  return (
                    <div
                      key={s.id}
                      onClick={() => setActiveId(s.id)}
                      className={`group flex items-start gap-2 p-2.5 rounded-lg cursor-pointer border transition ${
                        selected
                          ? 'bg-indigo-600/15 border-indigo-500/40 text-slate-100'
                          : 'bg-transparent border-transparent hover:bg-slate-800/70 text-slate-300'
                      }`}
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          {s.status === 'running' && (
                            <Loader2 className="w-3 h-3 text-indigo-400 animate-spin shrink-0" />
                          )}
                          <span className="text-xs font-medium truncate">{s.title || 'Расследование'}</span>
                        </div>
                        <div className="flex items-center gap-2 mt-1 text-[10px] text-slate-500">
                          <span className="truncate">{s.project_name || 'проект'}</span>
                          <span>·</span>
                          <span>{s.message_count} сообщ.</span>
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleDeleteSession(s.id);
                        }}
                        className="opacity-0 group-hover:opacity-100 p-1 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-500/10 transition"
                        title="Удалить чат"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  );
                })
              )}
            </div>
          </aside>

          {/* Right: active conversation */}
          <section className="lg:col-span-9 flex flex-col min-h-0 rounded-xl bg-slate-900 border border-slate-800 overflow-hidden">
            {/* Context & Controls Header */}
            <div className="px-4 py-3 border-b border-slate-800 bg-slate-900/95 space-y-2.5">
              <div className="flex flex-wrap items-center gap-2.5">
                <label className="flex items-center gap-1.5 text-xs text-slate-400">
                  <FolderGit2 className="w-3.5 h-3.5 text-indigo-400" />
                  <span>Проект:</span>
                  <select
                    disabled={isRunning}
                    value={currentProjectId}
                    onChange={(e) => void handleProjectChange(e.target.value)}
                    className="px-2.5 py-1 rounded-lg bg-slate-950 border border-slate-700 text-xs text-slate-100"
                  >
                    {projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </label>

                <label className="flex items-center gap-1.5 text-xs text-slate-400">
                  <Bot className="w-3.5 h-3.5 text-emerald-400" />
                  <span>Модель:</span>
                  <select
                    disabled={isRunning}
                    value={currentLlmId}
                    onChange={(e) => void handleLlmChange(e.target.value)}
                    className="px-2.5 py-1 rounded-lg bg-slate-950 border border-slate-700 text-xs text-slate-100 max-w-[280px]"
                  >
                    {llms.map((l) => (
                      <option key={l.id} value={l.id}>
                        {profileBadge(l)}
                      </option>
                    ))}
                  </select>
                </label>

                {contextMeter && (
                  <span
                    title={`Окно модели: ${contextMeter.limit.toLocaleString('ru-RU')} токенов${contextMeter.isAuto ? ' (автоопределение)' : ''}. История и выводы инструментов автоматически сжимаются, чтобы не превысить лимит.`}
                    className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-lg text-[11px] font-mono border ${
                      contextMeter.pct >= 75
                        ? 'bg-amber-500/15 border-amber-500/40 text-amber-200'
                        : 'bg-slate-950 border-slate-800 text-cyan-300'
                    }`}
                  >
                    CTX {formatContextWindow(contextMeter.limit)}
                    {detail && detail.messages.length > 0 && (
                      <span className="text-slate-400">· ~{contextMeter.pct}%</span>
                    )}
                  </span>
                )}

                {projects.length > 1 && (
                  <button
                    type="button"
                    onClick={() => setShowExtras((v) => !v)}
                    className="ml-auto px-2.5 py-1 rounded-lg text-[11px] bg-slate-950 border border-slate-800 text-slate-300 hover:border-slate-700"
                  >
                    Доп. проекты ({currentExtraIds.length})
                  </button>
                )}
              </div>

              {showExtras && projects.length > 1 && (
                <div className="flex flex-wrap items-center gap-1.5 pt-1">
                  <span className="text-[11px] text-slate-500">Включить в контекст чата:</span>
                  {projects
                    .filter((p) => p.id !== currentProjectId)
                    .map((p) => {
                      const isRelated = (currentProject?.related_project_ids || []).includes(p.id);
                      const checked = isRelated || currentExtraIds.includes(p.id);
                      return (
                        <label
                          key={p.id}
                          className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] border ${
                            isRelated
                              ? 'bg-indigo-500/10 border-indigo-500/30 text-indigo-300'
                              : 'bg-slate-950 border-slate-800 text-slate-300 cursor-pointer'
                          }`}
                        >
                          <input
                            type="checkbox"
                            disabled={isRelated || isRunning}
                            checked={checked}
                            onChange={() => void toggleExtraProject(p.id)}
                            className="rounded accent-indigo-500"
                          />
                          {p.name}
                          {isRelated && <span className="text-[9px] opacity-70">(связан)</span>}
                        </label>
                      );
                    })}
                </div>
              )}

              {/* Active sources summary */}
              <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                <span className="text-slate-500">Источники:</span>
                {scopeInfo.scopeProjects.map((p) => (
                  <span
                    key={p.id}
                    className="px-2 py-0.5 rounded-md bg-indigo-500/10 border border-indigo-500/25 text-indigo-300"
                  >
                    Код + Loki: {p.name}
                  </span>
                ))}
                {scopeInfo.mcps.length > 0 ? (
                  scopeInfo.mcps.map((m) => (
                    <span
                      key={m.id}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-emerald-500/10 border border-emerald-500/30 text-emerald-300"
                    >
                      <Blocks className="w-3 h-3" />
                      MCP: {m.name}
                    </span>
                  ))
                ) : (
                  <button
                    type="button"
                    onClick={onOpenConnections}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-slate-800/80 border border-slate-700 text-slate-400 hover:text-slate-200"
                  >
                    <Blocks className="w-3 h-3" />
                    MCP не привязан (можно добавить в Подключениях → Проектах)
                  </button>
                )}
              </div>
            </div>

            {/* Messages area */}
            <div className="flex-1 overflow-y-auto p-4 space-y-4">
              {(!detail || detail.messages.length === 0) && !isRunning ? (
                <div className="h-full flex flex-col items-center justify-center max-w-xl mx-auto text-center space-y-4 py-8">
                  <div className="w-12 h-12 rounded-2xl bg-indigo-600/15 border border-indigo-500/30 flex items-center justify-center">
                    <Sparkles className="w-6 h-6 text-indigo-400" />
                  </div>
                  <div className="space-y-1">
                    <h2 className="text-base font-semibold text-slate-100">
                      Опишите проблему или вопрос от пользователя
                    </h2>
                    <p className="text-xs text-slate-400 leading-relaxed">
                      ИИ самостоятельно проверит данные продукта через привязанные MCP-серверы, поищет события в Loki и
                      Jaeger и сверит логику в исходном коде проекта.
                    </p>
                  </div>
                  <div className="grid grid-cols-1 gap-2 w-full text-left">
                    {EXAMPLE_PROMPTS.map((prompt, i) => (
                      <button
                        key={i}
                        type="button"
                        onClick={() => setInput(prompt)}
                        className="p-3 rounded-xl bg-slate-950/70 hover:bg-slate-800/70 border border-slate-800 text-xs text-slate-300 transition"
                      >
                        {prompt}
                      </button>
                    ))}
                  </div>
                </div>
              ) : (
                <>
                  {(detail?.messages || []).map((msg) => (
                    <MessageBubble key={msg.id} msg={msg} />
                  ))}

                  {isRunning && detail && (
                    <div className="p-4 rounded-xl bg-indigo-950/30 border border-indigo-500/30 space-y-3">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-2 text-xs font-medium text-indigo-200">
                          <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
                          <span>{detail.status_text || 'Идёт комплексное расследование…'}</span>
                        </div>
                        <button
                          type="button"
                          onClick={() => void handleCancel()}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs bg-rose-500/15 hover:bg-rose-500/25 text-rose-300 border border-rose-500/30"
                        >
                          <Square className="w-3 h-3" /> Остановить
                        </button>
                      </div>
                      {detail.live_steps && detail.live_steps.length > 0 && (
                        <StepsList steps={detail.live_steps} defaultOpen />
                      )}
                    </div>
                  )}
                </>
              )}
              <div ref={bottomRef} />
            </div>

            {/* Composer */}
            <div className="p-3 border-t border-slate-800 bg-slate-950/70 space-y-2">
              {errMsg && (
                <div className="px-3 py-2 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-300">
                  {errMsg}
                </div>
              )}
              <div className="flex items-end gap-2">
                <textarea
                  rows={2}
                  disabled={isRunning}
                  value={input}
                  onChange={(e) => setInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey) {
                      e.preventDefault();
                      void handleSend();
                    }
                  }}
                  placeholder="Например: У пользователя user_id=4218 не сработал промокод SPRING сегодня в 14:20 — проверь в продукте, логах и коде…"
                  className="flex-1 px-3.5 py-2.5 rounded-xl bg-slate-900 border border-slate-800 text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500 resize-none disabled:opacity-60"
                />
                <button
                  type="button"
                  disabled={sending || isRunning || !input.trim()}
                  onClick={() => void handleSend()}
                  className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-xl text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-40 shrink-0"
                >
                  {sending ? <Loader2 className="w-4 h-4 animate-spin" /> : <Send className="w-4 h-4" />}
                  Отправить
                </button>
              </div>
              <div className="text-[10px] text-slate-500 px-1">
                Enter — отправить, Shift+Enter — перенос строки
              </div>
            </div>
          </section>
        </div>
      )}
    </div>
  );
}

function MessageBubble({ msg }: { msg: ChatMessage }) {
  const isUser = msg.role === 'user';
  return (
    <div className={`flex gap-3 ${isUser ? 'justify-end' : 'justify-start'}`}>
      {!isUser && (
        <div className="w-7 h-7 rounded-lg bg-indigo-600/20 border border-indigo-500/30 flex items-center justify-center shrink-0 mt-0.5">
          <Bot className="w-4 h-4 text-indigo-300" />
        </div>
      )}
      <div
        className={`max-w-[88%] rounded-xl px-4 py-3 space-y-2.5 ${
          isUser
            ? 'bg-indigo-600/25 border border-indigo-500/40 text-slate-100'
            : msg.error
              ? 'bg-rose-950/30 border border-rose-500/30 text-slate-200'
              : 'bg-slate-950/90 border border-slate-800 text-slate-200'
        }`}
      >
        {!isUser && msg.steps && msg.steps.length > 0 && <StepsList steps={msg.steps} />}

        <div className="text-sm leading-relaxed">
          {isUser ? (
            <div className="whitespace-pre-wrap break-words">{msg.content}</div>
          ) : (
            <MarkdownBlock text={msg.content} />
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2 text-[10px] text-slate-500 pt-1">
          <span>{formatTime(msg.created_at)}</span>
          {!isUser && msg.model_used && <span>· {msg.model_used}</span>}
          {!isUser && (msg.total_tokens || 0) > 0 && (
            <span>
              · {msg.total_tokens?.toLocaleString('ru-RU')} tok
              {msg.calls ? ` (${msg.calls} вызов.)` : ''}
            </span>
          )}
        </div>
      </div>
      {isUser && (
        <div className="w-7 h-7 rounded-lg bg-slate-800 border border-slate-700 flex items-center justify-center shrink-0 mt-0.5">
          <User className="w-4 h-4 text-slate-300" />
        </div>
      )}
    </div>
  );
}

function StepsList({ steps, defaultOpen = false }: { steps: AgentStep[]; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <div className="rounded-lg bg-slate-900/90 border border-slate-800 overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-2 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800/60 transition"
      >
        {open ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
        <Wrench className="w-3.5 h-3.5 text-indigo-400" />
        <span className="font-medium">Ход расследования ({steps.length})</span>
      </button>
      {open && (
        <div className="divide-y divide-slate-800/80 border-t border-slate-800 max-h-72 overflow-y-auto">
          {steps.map((step, i) => {
            const badge = stepSourceBadge(step.tool);
            return (
              <div key={i} className="px-3 py-2 text-xs space-y-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[10px] text-slate-500">#{i + 1}</span>
                  <span className={`px-1.5 py-0.5 rounded text-[10px] border ${badge.cls}`}>{badge.label}</span>
                  <span className="font-mono text-slate-200 break-all">{step.tool}</span>
                </div>
                {step.input && (
                  <div className="font-mono text-[11px] text-slate-400 bg-black/40 rounded px-2 py-1 break-all">
                    {step.input}
                  </div>
                )}
                {step.output_preview && (
                  <div className="font-mono text-[11px] text-slate-400/90 whitespace-pre-wrap break-all line-clamp-4">
                    {step.output_preview}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

// Lightweight safe markdown renderer for assistant investigation conclusions.
function MarkdownBlock({ text }: { text: string }) {
  const parts = text.split(/(```[\s\S]*?```)/g);
  return (
    <div className="space-y-2.5">
      {parts.map((part, idx) => {
        if (part.startsWith('```') && part.endsWith('```')) {
          const inner = part.slice(3, -3);
          const firstNL = inner.indexOf('\n');
          const code = firstNL >= 0 ? inner.slice(firstNL + 1) : inner;
          return (
            <pre
              key={idx}
              className="p-3 rounded-lg bg-black/60 border border-slate-800 text-xs font-mono text-slate-200 overflow-x-auto"
            >
              <code>{code.trimEnd()}</code>
            </pre>
          );
        }
        const lines = part.split('\n');
        return (
          <div key={idx} className="space-y-1.5">
            {lines.map((line, li) => {
              const trimmed = line.trim();
              if (!trimmed) return null;
              if (trimmed.startsWith('### ')) {
                return (
                  <h4 key={li} className="text-sm font-semibold text-indigo-300 pt-1">
                    {renderInline(trimmed.slice(4))}
                  </h4>
                );
              }
              if (trimmed.startsWith('## ')) {
                return (
                  <h3 key={li} className="text-sm font-bold text-slate-100 pt-1.5">
                    {renderInline(trimmed.slice(3))}
                  </h3>
                );
              }
              if (trimmed.startsWith('# ')) {
                return (
                  <h2 key={li} className="text-base font-bold text-slate-100 pt-1.5">
                    {renderInline(trimmed.slice(2))}
                  </h2>
                );
              }
              if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
                return (
                  <div key={li} className="flex items-start gap-2 pl-1">
                    <span className="text-indigo-400 mt-1 text-[10px]">•</span>
                    <span className="break-words">{renderInline(trimmed.slice(2))}</span>
                  </div>
                );
              }
              return (
                <p key={li} className="break-words">
                  {renderInline(line)}
                </p>
              );
            })}
          </div>
        );
      })}
    </div>
  );
}

function renderInline(text: string): React.ReactNode {
  const tokens = text.split(/(`[^`]+`|\*\*[^*]+\*\*)/g);
  return tokens.map((tok, i) => {
    if (tok.startsWith('`') && tok.endsWith('`') && tok.length > 2) {
      return (
        <code
          key={i}
          className="px-1.5 py-0.5 rounded bg-slate-800/90 text-indigo-200 font-mono text-[12px]"
        >
          {tok.slice(1, -1)}
        </code>
      );
    }
    if (tok.startsWith('**') && tok.endsWith('**') && tok.length > 4) {
      return (
        <strong key={i} className="font-semibold text-slate-100">
          {tok.slice(2, -2)}
        </strong>
      );
    }
    return tok;
  });
}
