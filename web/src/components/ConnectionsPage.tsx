import { useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  Cpu,
  Database,
  ListPlus,
  Pencil,
  Plus,
  Server,
  Trash2,
  XCircle,
} from 'lucide-react';
import { api } from '../api';
import { MCPSection } from './MCPSection';
import { formatContextWindow } from './badges';
import type {
  GrafanaAuthType,
  GrafanaConnection,
  CodexLoginStatus,
  LLMProfile,
  LLMProviderType,
  LokiDatasource,
  Project,
  TrackerConnection,
  TrackerOrgKind,
  TrackerQueue,
} from '../types';

export function ConnectionsPage({
  startFixModel = false,
  onStartFixModelHandled,
}: {
  startFixModel?: boolean;
  onStartFixModelHandled?: () => void;
}) {
  const [grafanas, setGrafanas] = useState<GrafanaConnection[]>([]);
  const [llms, setLlms] = useState<LLMProfile[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectsReady, setProjectsReady] = useState(false);
  const [trackers, setTrackers] = useState<TrackerConnection[]>([]);

  // Grafana form
  const [gName, setGName] = useState('');
  const [gUrl, setGUrl] = useState('');
  const [gAuthType, setGAuthType] = useState<GrafanaAuthType>('basic');
  const [gUsername, setGUsername] = useState('');
  const [gPassword, setGPassword] = useState('');
  const [gToken, setGToken] = useState('');
  const [gTest, setGTest] = useState<{ ok: boolean; msg: string; ds?: LokiDatasource[] } | null>(null);
  const [gBusy, setGBusy] = useState(false);

  // LLM form
  const [lName, setLName] = useState('');
  const [lProvider, setLProvider] = useState<LLMProviderType>('openai_compat');
  const [lLocal, setLLocal] = useState(true);
  const [lBaseUrl, setLBaseUrl] = useState('http://localhost:11434/v1');
  const [lModel, setLModel] = useState('qwen2.5-coder:14b');
  const [lApiKey, setLApiKey] = useState('');
  const [lUseTools, setLUseTools] = useState(true);
  const [lScrubPii, setLScrubPii] = useState(false);
  const [lContextWindow, setLContextWindow] = useState(0);
  const [lMaxTokens, setLMaxTokens] = useState(2048);
  const [lTimeoutSec, setLTimeoutSec] = useState(300);
  const [lTest, setLTest] = useState<{ ok: boolean; msg: string } | null>(null);
  const [lBusy, setLBusy] = useState(false);
  const [editingLLM, setEditingLLM] = useState<LLMProfile | null>(null);
  const [fixDraft, setFixDraft] = useState(false);
  const [fixAssign, setFixAssign] = useState('');
  const llmFormRef = useRef<HTMLFormElement>(null);
  const openedFixForm = useRef(false);
  const cursorReq = useRef(0);

  const [savedTestMsg, setSavedTestMsg] = useState<Record<string, { ok: boolean; msg: string }>>({});

  const [tName, setTName] = useState('');
  const [tToken, setTToken] = useState('');
  const [tOrgID, setTOrgID] = useState('');
  const [tOrgKind, setTOrgKind] = useState<TrackerOrgKind>('360');
  const [tQueue, setTQueue] = useState('');
  const [tIssueType, setTIssueType] = useState('task');
  const [tQueues, setTQueues] = useState<TrackerQueue[]>([]);
  const [tTest, setTTest] = useState<{ ok: boolean; msg: string } | null>(null);
  const [tBusy, setTBusy] = useState(false);
  const [editingTracker, setEditingTracker] = useState<TrackerConnection | null>(null);
  const [codex, setCodex] = useState<CodexLoginStatus | null>(null);
  const [codexBusy, setCodexBusy] = useState(false);
  const [codexWatch, setCodexWatch] = useState(0);
  const [cursor, setCursor] = useState<CodexLoginStatus | null>(null);
  const [cursorBusy, setCursorBusy] = useState(false);
  const [cursorWatch, setCursorWatch] = useState(0);
  const cliProvider = lProvider === 'codex_cli' || lProvider === 'cursor_cli';

  const load = async () => {
    const [g, l, t, p] = await Promise.all([
      api.listGrafana(),
      api.listLLMProfiles(),
      api.listTracker(),
      api.listProjects(),
    ]);
    setGrafanas(g);
    setLlms(l);
    setTrackers(t);
    setProjects(p);
    setProjectsReady(true);
  };

  const llmLabel = (id?: string) => {
    const profile = llms.find((item) => item.id === id);
    if (!profile) return 'не задана';
    if (profile.provider_type === 'codex_cli') return `${profile.name} (Codex CLI)`;
    if (profile.provider_type === 'cursor_cli') return `${profile.name} (Cursor)`;
    return `${profile.name} (${profile.model})`;
  };

  const startFixModelForm = () => {
    setEditingLLM(null);
    setLName('Исправление');
    setLUseTools(true);
    setLTest(null);
    setFixDraft(true);
    setFixAssign(projects.length === 1 ? projects[0].id : projects.length > 1 ? 'all' : '');
    llmFormRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  const assignFixProfile = async (profileID: string, target: string) => {
    const selected = target === 'all' ? projects : projects.filter((project) => project.id === target);
    for (const project of selected) {
      await api.updateProject(project.id, { ...project, fix_llm_profile_id: profileID });
    }
  };

  const setProjectFixLLM = async (project: Project, profileID: string) => {
    try {
      await api.updateProject(project.id, { ...project, fix_llm_profile_id: profileID });
      await load();
    } catch (err) {
      alert((err as Error).message);
    }
  };

  useEffect(() => {
    load();
  }, []);

  useEffect(() => {
    if (lProvider !== 'codex_cli') return;
    let cancel = false;
    let timer = 0;
    const tick = async () => {
      try {
        const status = await api.codexStatus();
        if (cancel) return;
        setCodex(status);
        timer = window.setTimeout(tick, status.pending ? 2000 : 15000);
      } catch (err) {
        if (!cancel) {
          setCodex({ logged_in: false, pending: false, error: (err as Error).message });
        }
      }
    };
    void tick();
    return () => {
      cancel = true;
      window.clearTimeout(timer);
    };
  }, [lProvider, codexWatch]);

  useEffect(() => {
    if (lProvider !== 'cursor_cli') return;
    let cancel = false;
    let timer = 0;
    const tick = async () => {
      try {
        const status = await api.cursorStatus();
        if (cancel) return;
        setCursor(status);
        timer = window.setTimeout(tick, status.pending ? 2000 : 15000);
      } catch (err) {
        if (!cancel) {
          setCursor({ logged_in: false, pending: false, error: (err as Error).message });
        }
      }
    };
    void tick();
    return () => {
      cancel = true;
      window.clearTimeout(timer);
    };
  }, [lProvider, cursorWatch]);

  useEffect(() => {
    if (!startFixModel || !projectsReady || openedFixForm.current) return;
    openedFixForm.current = true;
    startFixModelForm();
    onStartFixModelHandled?.();
  }, [startFixModel, projectsReady]);

  const applyPreset = (preset: 'ollama' | 'vllm' | 'openai' | 'codex' | 'codex-cli' | 'cursor' | 'gemini' | 'deepseek' | 'grok' | 'openrouter' | 'anthropic') => {
    setLTest(null);
    setLContextWindow(0);
    setLMaxTokens(2048);
    setLTimeoutSec(120);
    if (preset === 'ollama') {
      setLName('Local Ollama');
      setLProvider('openai_compat');
      setLLocal(true);
      setLBaseUrl('http://localhost:11434/v1');
      setLModel('qwen2.5-coder:14b');
      setLApiKey('');
      setLUseTools(true);
      setLScrubPii(false);
      setLContextWindow(16384);
      setLTimeoutSec(300);
    } else if (preset === 'vllm') {
      setLName('Local vLLM / LM Studio');
      setLProvider('openai_compat');
      setLLocal(true);
      setLBaseUrl('http://localhost:1234/v1');
      setLModel('local-model');
      setLApiKey('');
      setLUseTools(false);
      setLScrubPii(false);
      setLContextWindow(16384);
      setLTimeoutSec(300);
    } else if (preset === 'openai') {
      setLName('OpenAI GPT-4o');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://api.openai.com/v1');
      setLModel('gpt-4o-mini');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    } else if (preset === 'codex') {
      setLName('OpenAI Codex');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://api.openai.com/v1');
      setLModel('gpt-5.3-codex');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(8192);
    } else if (preset === 'codex-cli') {
      setLName('Codex');
      setLProvider('codex_cli');
      setLLocal(false);
      setLBaseUrl('');
      setLModel('');
      setLApiKey('');
      setLUseTools(false);
      setLScrubPii(true);
    } else if (preset === 'cursor') {
      setLName('Cursor');
      setLProvider('cursor_cli');
      setLLocal(false);
      setLBaseUrl('');
      setLModel('');
      setLApiKey('');
      setLUseTools(false);
      setLScrubPii(true);
    } else if (preset === 'gemini') {
      setLName('Google Gemini');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://generativelanguage.googleapis.com/v1beta/openai');
      setLModel('gemini-2.5-flash');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    } else if (preset === 'deepseek') {
      setLName('DeepSeek');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://api.deepseek.com/v1');
      setLModel('deepseek-chat');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    } else if (preset === 'grok') {
      setLName('xAI Grok');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://api.x.ai/v1');
      setLModel('grok-3');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    } else if (preset === 'openrouter') {
      setLName('OpenRouter');
      setLProvider('openai_compat');
      setLLocal(false);
      setLBaseUrl('https://openrouter.ai/api/v1');
      setLModel('anthropic/claude-3.5-sonnet');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    } else if (preset === 'anthropic') {
      setLName('Anthropic Claude');
      setLProvider('anthropic');
      setLLocal(false);
      setLBaseUrl('https://api.anthropic.com');
      setLModel('claude-3-5-sonnet-latest');
      setLUseTools(true);
      setLScrubPii(true);
      setLMaxTokens(4096);
    }
  };

  const testGrafanaForm = async () => {
    setGBusy(true);
    setGTest(null);
    try {
      const res = await api.testGrafanaDirect({
        base_url: gUrl,
        auth_type: gAuthType,
        api_token: gAuthType === 'token' ? gToken : '',
        username: gAuthType === 'basic' ? gUsername : '',
        password: gAuthType === 'basic' ? gPassword : '',
      });
      if (res.ok) {
        const names = (res.loki_datasources || []).map((d) => `${d.name} (${d.uid})`).join(', ');
        setGTest({
          ok: true,
          msg: names ? `Успешно! Найдены Loki datasources: ${names}` : 'Подключение есть, но Loki datasources не найдены',
          ds: res.loki_datasources,
        });
      } else {
        setGTest({ ok: false, msg: res.error || 'Ошибка подключения' });
      }
    } catch (e) {
      setGTest({ ok: false, msg: (e as Error).message });
    } finally {
      setGBusy(false);
    }
  };

  const createGrafana = async (e: React.FormEvent) => {
    e.preventDefault();
    setGBusy(true);
    try {
      await api.createGrafana({
        name: gName,
        base_url: gUrl,
        auth_type: gAuthType,
        api_token: gAuthType === 'token' ? gToken : '',
        username: gAuthType === 'basic' ? gUsername : '',
        password: gAuthType === 'basic' ? gPassword : '',
      });
      setGName('');
      setGUrl('');
      setGUsername('');
      setGPassword('');
      setGToken('');
      setGTest(null);
      await load();
    } catch (err) {
      setGTest({ ok: false, msg: (err as Error).message });
    } finally {
      setGBusy(false);
    }
  };

  const resetLLMForm = () => {
    setEditingLLM(null);
    setLName('');
    setLProvider('openai_compat');
    setLLocal(true);
    setLBaseUrl('http://localhost:11434/v1');
    setLModel('qwen2.5-coder:14b');
    setLApiKey('');
    setLUseTools(true);
    setLScrubPii(false);
    setLContextWindow(0);
    setLMaxTokens(2048);
    setLTimeoutSec(300);
    setLTest(null);
    setFixDraft(false);
    setFixAssign('');
  };

  const startEditLLM = (profile: LLMProfile) => {
    setEditingLLM(profile);
    setLName(profile.name);
    setLProvider(profile.provider_type);
    setLLocal(profile.is_local);
    setLBaseUrl(profile.base_url);
    setLModel(profile.model);
    setLApiKey('');
    setLUseTools(profile.use_tools);
    setLScrubPii(profile.scrub_pii);
    setLContextWindow(profile.context_window || 0);
    setLMaxTokens(profile.max_tokens || 2048);
    setLTimeoutSec(profile.timeout_sec || (profile.is_local ? 300 : 120));
    setLTest(null);
    llmFormRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  const testLLMForm = async () => {
    setLBusy(true);
    setLTest(null);
    try {
      const res =
        editingLLM && !lApiKey.trim()
          ? await api.testLLMSaved(editingLLM.id)
          : await api.testLLMDirect({
              provider_type: lProvider,
              is_local: lLocal,
              base_url: lBaseUrl,
              model: lModel,
              api_key: lApiKey,
            });
      if (res.ok) {
        setLTest({ ok: true, msg: `Успешно! Ответ модели: "${res.reply}"` });
      } else {
        setLTest({ ok: false, msg: res.error || 'Ошибка подключения' });
      }
    } catch (e) {
      setLTest({ ok: false, msg: (e as Error).message });
    } finally {
      setLBusy(false);
    }
  };

  const startCodexLogin = async () => {
    setCodexBusy(true);
    try {
      setCodex(await api.codexLogin());
      setCodexWatch((value) => value + 1);
    } catch (err) {
      setCodex({ logged_in: false, pending: false, error: (err as Error).message });
    } finally {
      setCodexBusy(false);
    }
  };

  const logoutCodex = async () => {
    setCodexBusy(true);
    try {
      setCodex(await api.codexLogout());
      setCodexWatch((value) => value + 1);
    } catch (err) {
      setCodex({ logged_in: false, pending: false, error: (err as Error).message });
    } finally {
      setCodexBusy(false);
    }
  };

  const startCursorLogin = async () => {
    const req = ++cursorReq.current;
    setCursorBusy(true);
    setCursor({ logged_in: false, pending: true });
    try {
      const status = await api.cursorLogin();
      if (cursorReq.current === req) setCursor(status);
      setCursorWatch((value) => value + 1);
    } catch (err) {
      if (cursorReq.current === req) {
        setCursor({ logged_in: false, pending: false, error: (err as Error).message });
      }
    } finally {
      if (cursorReq.current === req) setCursorBusy(false);
    }
  };

  const logoutCursor = async () => {
    const req = ++cursorReq.current;
    setCursorBusy(true);
    try {
      const status = await api.cursorLogout();
      if (cursorReq.current === req) setCursor(status);
      setCursorWatch((value) => value + 1);
    } catch (err) {
      if (cursorReq.current === req) {
        setCursor({ logged_in: false, pending: false, error: (err as Error).message });
      }
    } finally {
      if (cursorReq.current === req) setCursorBusy(false);
    }
  };

  const saveLLM = async (e: React.FormEvent) => {
    e.preventDefault();
    setLBusy(true);
    try {
      const body = {
        name: lName,
        provider_type: lProvider,
        is_local: cliProvider ? false : lLocal,
        base_url: cliProvider ? '' : lBaseUrl,
        model: lModel,
        api_key: cliProvider ? '' : lApiKey,
        use_tools: lUseTools,
        scrub_pii: lScrubPii,
        temperature: editingLLM?.temperature ?? 0.1,
        max_tokens: cliProvider ? 2048 : Math.max(256, lMaxTokens || 2048),
        context_window: cliProvider ? 0 : Math.max(0, lContextWindow || 0),
        timeout_sec: cliProvider ? 120 : Math.min(1800, Math.max(10, lTimeoutSec || (lLocal ? 300 : 120))),
      };
      if (editingLLM) {
        await api.updateLLMProfile(editingLLM.id, body);
        if (fixAssign) await assignFixProfile(editingLLM.id, fixAssign);
        resetLLMForm();
      } else {
        const created = await api.createLLMProfile(body);
        if (fixAssign) await assignFixProfile(created.id, fixAssign);
        setLName('');
        setLApiKey('');
        setLTest(null);
        setFixDraft(false);
        setFixAssign('');
      }
      await load();
    } catch (err) {
      setLTest({ ok: false, msg: (err as Error).message });
    } finally {
      setLBusy(false);
    }
  };

  return (
    <div className="space-y-8">
      <div>
        <h1 className="text-2xl font-bold text-slate-100">Подключения (Grafana, LLM и Трекер)</h1>
        <p className="text-sm text-slate-400 mt-0.5">
          Токены и API-ключи шифруются локально (AES-256-GCM). Модель для исправления бага в ветке задаётся в блоке LLM.
        </p>
      </div>

      {/* Grafana Section */}
      <section className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <form onSubmit={createGrafana} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
          <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
            <Database className="w-5 h-5 text-orange-400" /> Новое подключение к Grafana
          </div>
          <div className="space-y-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Название</label>
              <input
                required
                value={gName}
                onChange={(e) => setGName(e.target.value)}
                placeholder="Prod Grafana"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Grafana URL</label>
              <input
                required
                value={gUrl}
                onChange={(e) => setGUrl(e.target.value)}
                placeholder="https://grafana.company.local"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1.5">Способ авторизации</label>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => {
                    setGAuthType('basic');
                    setGTest(null);
                  }}
                  className={`px-3 py-2 rounded-lg text-xs font-medium border transition ${
                    gAuthType === 'basic'
                      ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-200'
                      : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                >
                  Логин и пароль (Viewer OK)
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setGAuthType('token');
                    setGTest(null);
                  }}
                  className={`px-3 py-2 rounded-lg text-xs font-medium border transition ${
                    gAuthType === 'token'
                      ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-200'
                      : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                >
                  Service Account Token
                </button>
              </div>
            </div>

            {gAuthType === 'basic' ? (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Логин / Email</label>
                  <input
                    required
                    value={gUsername}
                    onChange={(e) => setGUsername(e.target.value)}
                    placeholder="user@company.com"
                    className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Пароль</label>
                  <input
                    required
                    type="password"
                    value={gPassword}
                    onChange={(e) => setGPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
                  />
                </div>
              </div>
            ) : (
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  Service Account Token (read-only для Loki)
                </label>
                <input
                  type="password"
                  value={gToken}
                  onChange={(e) => setGToken(e.target.value)}
                  placeholder="glsa_..."
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
            )}
          </div>

          {gTest && <TestResultBanner ok={gTest.ok} msg={gTest.msg} />}

          <div className="flex items-center gap-2 pt-1">
            <button
              type="button"
              disabled={gBusy || !gUrl}
              onClick={testGrafanaForm}
              className="px-3.5 py-2 rounded-lg text-sm bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50"
            >
              Проверить
            </button>
            <button
              type="submit"
              disabled={gBusy}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
            >
              <Plus className="w-4 h-4" /> Сохранить Grafana
            </button>
          </div>
        </form>

        <div className="space-y-3">
          <h2 className="text-sm font-semibold text-slate-300">Сохранённые Grafana ({grafanas.length})</h2>
          {grafanas.length === 0 ? (
            <div className="p-6 rounded-xl bg-slate-900/50 border border-slate-800 text-xs text-slate-500">
              Пока нет подключений к Grafana.
            </div>
          ) : (
            grafanas.map((g) => (
              <div key={g.id} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="font-semibold text-sm text-slate-100">{g.name}</span>
                      <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-slate-800 text-slate-300 border border-slate-700">
                        {g.auth_type === 'basic' ? `LOGIN (${g.username})` : 'TOKEN'}
                      </span>
                    </div>
                    <div className="text-xs font-mono text-slate-400 mt-0.5">{g.base_url}</div>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      onClick={async () => {
                        const r = await api.testGrafanaSaved(g.id);
                        setSavedTestMsg((prev) => ({
                          ...prev,
                          [g.id]: {
                            ok: r.ok,
                            msg: r.ok
                              ? `OK • Loki datasources: ${(r.loki_datasources || []).length}`
                              : r.error || 'Ошибка',
                          },
                        }));
                      }}
                      className="px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                    >
                      Тест
                    </button>
                    <button
                      onClick={async () => {
                        if (!confirm('Удалить подключение к Grafana?')) return;
                        try {
                          await api.deleteGrafana(g.id);
                          await load();
                        } catch (e) {
                          alert((e as Error).message);
                        }
                      }}
                      className="p-1.5 rounded text-rose-400 hover:bg-rose-500/10"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                </div>
                {savedTestMsg[g.id] && (
                  <TestResultBanner ok={savedTestMsg[g.id].ok} msg={savedTestMsg[g.id].msg} />
                )}
              </div>
            ))
          )}
        </div>
      </section>

      {/* LLM Section */}
      <section className="grid grid-cols-1 lg:grid-cols-2 gap-6 pt-4 border-t border-slate-800">
        <div className="lg:col-span-2 p-5 rounded-xl bg-slate-900 border border-indigo-500/30 space-y-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-base font-semibold text-slate-100">Модель для исправления в ветке</h2>
              <p className="text-xs text-slate-400 mt-1 max-w-2xl">
                Кнопка «Исправить в ветке» может вызывать другую, более сильную модель. Добавьте её здесь и назначьте проекту. Разбор логов останется на своей модели.
              </p>
            </div>
            <button
              type="button"
              onClick={startFixModelForm}
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
            >
              <Plus className="w-4 h-4" /> Добавить модель для исправления
            </button>
          </div>
          {projects.length === 0 ? (
            <p className="text-xs text-slate-500">Проектов пока нет. Модель можно сохранить сейчас и выбрать её при создании проекта.</p>
          ) : (
            <div className="space-y-2">
              {projects.map((project) => (
                <div
                  key={project.id}
                  className="flex flex-wrap items-center gap-3 p-3 rounded-lg bg-slate-950 border border-slate-800"
                >
                  <div className="min-w-40">
                    <div className="text-sm font-medium text-slate-100">{project.name}</div>
                    <div className="text-[11px] text-slate-500">Разбор: {llmLabel(project.llm_profile_id)}</div>
                  </div>
                  <label className="flex flex-wrap items-center gap-2 text-xs text-slate-400">
                    Исправление
                    <select
                      value={project.fix_llm_profile_id || ''}
                      onChange={(e) => void setProjectFixLLM(project, e.target.value)}
                      className="px-2 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-sm text-slate-200"
                    >
                      <option value="">Та же, что для разбора</option>
                      {llms.map((profile) => (
                        <option key={profile.id} value={profile.id}>
                          {profile.name} ({profile.model})
                        </option>
                      ))}
                    </select>
                  </label>
                </div>
              ))}
            </div>
          )}
        </div>

        <form ref={llmFormRef} onSubmit={saveLLM} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
          <div className="flex items-center justify-between flex-wrap gap-2">
            <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
              <Cpu className="w-5 h-5 text-indigo-400" /> {editingLLM ? `Изменение: ${editingLLM.name}` : 'Новый профиль LLM'}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {(
                [
                  ['ollama', 'Ollama'],
                  ['vllm', 'vLLM / LM Studio'],
                  ['openai', 'OpenAI'],
                  ['codex', 'Codex'],
                  ['codex-cli', 'Codex CLI'],
                  ['cursor', 'Cursor'],
                  ['gemini', 'Gemini'],
                  ['deepseek', 'DeepSeek'],
                  ['grok', 'Grok'],
                  ['openrouter', 'OpenRouter'],
                  ['anthropic', 'Claude'],
                ] as const
              ).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  onClick={() => applyPreset(id)}
                  className="px-2 py-1 rounded text-[11px] bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700"
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          <p className="text-[11px] text-slate-500">
            Пресет только заполняет поля. «Codex CLI» и «Cursor» входят по ссылке без API-ключа. Ключ для gpt-5.3-codex по-прежнему задаётся пресетом «Codex».
          </p>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Название профиля</label>
              <input
                required
                value={lName}
                onChange={(e) => setLName(e.target.value)}
                placeholder="Local Qwen / OpenAI"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Формат API</label>
              <select
                value={lProvider}
                onChange={(e) => setLProvider(e.target.value as LLMProviderType)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              >
                <option value="openai_compat">OpenAI-compatible (Ollama, vLLM, OpenAI, OpenRouter)</option>
                <option value="anthropic">Anthropic (Claude native API)</option>
                <option value="codex_cli">Codex CLI (вход по ссылке)</option>
                <option value="cursor_cli">Cursor (вход через аккаунт)</option>
              </select>
            </div>
          </div>

          {lProvider === 'codex_cli' ? (
            <div className="space-y-3 rounded-lg border border-emerald-500/30 bg-emerald-950/20 p-3">
              <div>
                <label className="block text-xs text-slate-400 mb-1">Модель Codex</label>
                <input
                  value={lModel}
                  onChange={(e) => setLModel(e.target.value)}
                  placeholder="Пусто — модель по умолчанию в Codex"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
              <p className="text-xs text-slate-300">
                Вход один на этот сервер: сессия хранится в каталоге данных и обновляется самим Codex CLI. Ключ API не нужен.
                Для разбора логов оставьте обычный профиль, а этот назначьте на исправление в ветке.
              </p>
              {codex?.logged_in && (
                <p className="text-sm text-emerald-300">{codex.detail || 'Вход выполнен'}</p>
              )}
              {codex?.pending && codex.verification_url && (
                <div className="space-y-1 text-sm">
                  <a href={codex.verification_url} target="_blank" rel="noreferrer" className="text-emerald-300 underline break-all">
                    {codex.verification_url}
                  </a>
                  {codex.user_code && (
                    <div className="font-mono text-lg tracking-widest text-white">{codex.user_code}</div>
                  )}
                  <p className="text-[11px] text-slate-400">Открывайте ссылку только если вход запустили вы. Код действует около 15 минут.</p>
                </div>
              )}
              {codex?.error && <p className="text-xs text-rose-300 whitespace-pre-wrap">{codex.error}</p>}
              <div className="flex gap-2">
                <button
                  type="button"
                  disabled={codexBusy || codex?.logged_in}
                  onClick={() => void startCodexLogin()}
                  className="px-3 py-1.5 rounded-lg text-xs font-medium bg-emerald-700 hover:bg-emerald-600 text-white disabled:opacity-50"
                >
                  {codex?.pending ? 'Ждём вход…' : 'Войти по ссылке'}
                </button>
                <button
                  type="button"
                  disabled={codexBusy || (!codex?.logged_in && !codex?.pending)}
                  onClick={() => void logoutCodex()}
                  className="px-3 py-1.5 rounded-lg text-xs text-slate-300 bg-slate-800 border border-slate-700 disabled:opacity-50"
                >
                  Выйти
                </button>
              </div>
            </div>
          ) : lProvider === 'cursor_cli' ? (
            <div className="space-y-3 rounded-lg border border-sky-500/30 bg-sky-950/20 p-3">
              <div>
                <label className="block text-xs text-slate-400 mb-1">Модель Cursor</label>
                <input
                  value={lModel}
                  onChange={(e) => setLModel(e.target.value)}
                  placeholder="Пусто — модель аккаунта. Например composer-2.5"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
              </div>
              <p className="text-xs text-slate-300">
                Вход один на эту машину и общий с командой <span className="font-mono">agent login</span>. На macOS сессия хранится в связке ключей, кнопка «Выйти» завершает и её.
                Ключ API не нужен. Для разбора логов оставьте обычный профиль, а этот назначьте на исправление в ветке.
              </p>
              {cursor?.logged_in && (
                <p className="text-sm text-sky-300">{cursor.detail || 'Вход выполнен'}</p>
              )}
              {cursor?.pending && cursor.verification_url && (
                <div className="space-y-1 text-sm">
                  <a href={cursor.verification_url} target="_blank" rel="noreferrer" className="text-sky-300 underline break-all">
                    {cursor.verification_url}
                  </a>
                  <p className="text-[11px] text-slate-400">Открывайте ссылку только если вход запустили вы. Ссылка действует, пока идёт ожидание.</p>
                </div>
              )}
              {cursor?.pending && !cursor.verification_url && (
                <p className="text-xs text-slate-400">Ждём ссылку для входа…</p>
              )}
              {cursor?.error && <p className="text-xs text-rose-300 whitespace-pre-wrap">{cursor.error}</p>}
              <div className="flex gap-2">
                <button
                  type="button"
                  disabled={cursorBusy || cursor?.logged_in}
                  onClick={() => void startCursorLogin()}
                  className="px-3 py-1.5 rounded-lg text-xs font-medium bg-sky-700 hover:bg-sky-600 text-white disabled:opacity-50"
                >
                  {cursor?.pending ? 'Ждём вход…' : 'Войти через Cursor'}
                </button>
                <button
                  type="button"
                  disabled={!cursor?.logged_in && !cursor?.pending}
                  onClick={() => void logoutCursor()}
                  className="px-3 py-1.5 rounded-lg text-xs text-slate-300 bg-slate-800 border border-slate-700 disabled:opacity-50"
                >
                  Выйти
                </button>
              </div>
            </div>
          ) : (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Base URL</label>
              <input
                required
                value={lBaseUrl}
                onChange={(e) => setLBaseUrl(e.target.value)}
                placeholder="http://localhost:11434/v1"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Модель</label>
              <input
                required
                value={lModel}
                onChange={(e) => setLModel(e.target.value)}
                placeholder="qwen2.5-coder:14b / gpt-4o-mini"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
          </div>
          )}

          {!cliProvider && (
          <div className="space-y-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">
                API Key {lLocal && '(необязательно для локальных серверов)'}
              </label>
              <input
                type="password"
                value={lApiKey}
                onChange={(e) => setLApiKey(e.target.value)}
                placeholder={
                  editingLLM?.has_api_key
                    ? 'Оставьте пустым, чтобы не менять ключ'
                    : lLocal
                      ? 'Оставьте пустым для Ollama'
                      : 'sk-...'
                }
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
              {editingLLM?.has_api_key && !lApiKey && (
                <p className="text-[11px] text-slate-500 mt-1">
                  Пустое поле не меняет сохранённый ключ. Проверка без нового ключа идёт по уже сохранённому профилю.
                </p>
              )}
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  Контекстное окно (токены, 0 = авто)
                </label>
                <input
                  type="number"
                  min={0}
                  step={1024}
                  value={lContextWindow}
                  onChange={(e) => setLContextWindow(Math.max(0, Number(e.target.value) || 0))}
                  placeholder="0 (авто по модели)"
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
                <div className="flex flex-wrap gap-1 mt-1.5">
                  {(
                    [
                      [0, 'Авто'],
                      [8192, '8K'],
                      [16384, '16K'],
                      [32768, '32K'],
                      [65536, '64K'],
                      [131072, '128K'],
                      [200000, '200K'],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      onClick={() => setLContextWindow(val)}
                      className={`px-1.5 py-0.5 rounded text-[10px] border transition ${
                        lContextWindow === val
                          ? 'bg-indigo-600/25 border-indigo-500/50 text-indigo-200'
                          : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                <p className="text-[11px] text-slate-500 mt-1">
                  При приближении к лимиту старые выводы сжимаются до ~70% окна с сохранением KV-кеша.
                </p>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  Макс. токенов ответа (max_tokens)
                </label>
                <input
                  type="number"
                  min={256}
                  step={256}
                  value={lMaxTokens}
                  onChange={(e) => setLMaxTokens(Math.max(256, Number(e.target.value) || 2048))}
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
                <p className="text-[11px] text-slate-500 mt-1">
                  Для разбора обычно 2048–4096; для reasoning-моделей при правке лучше 8192+.
                </p>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  Таймаут запроса (сек.)
                </label>
                <input
                  type="number"
                  min={10}
                  max={1800}
                  step={30}
                  value={lTimeoutSec}
                  onChange={(e) => setLTimeoutSec(Math.min(1800, Math.max(10, Number(e.target.value) || 120)))}
                  className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
                />
                <div className="flex flex-wrap gap-1 mt-1.5">
                  {(
                    [
                      [120, '120с'],
                      [300, '5м'],
                      [600, '10м'],
                      [900, '15м'],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      onClick={() => setLTimeoutSec(val)}
                      className={`px-1.5 py-0.5 rounded text-[10px] border transition ${
                        lTimeoutSec === val
                          ? 'bg-indigo-600/25 border-indigo-500/50 text-indigo-200'
                          : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                <p className="text-[11px] text-slate-500 mt-1">
                  Для локальных 30B+ моделей и большого контекста ставьте 300–600с.
                </p>
              </div>
            </div>
          </div>
          )}

          <div>
            <label className="block text-xs text-slate-400 mb-1">Назначить на исправление в ветке</label>
            <select
              value={fixAssign}
              onChange={(e) => {
                setFixAssign(e.target.value);
                setFixDraft(e.target.value !== '');
              }}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            >
              <option value="">Не назначать, только сохранить профиль</option>
              {projects.length > 1 && <option value="all">Все проекты</option>}
              {projects.map((project) => (
                <option key={project.id} value={project.id}>
                  {project.name}
                </option>
              ))}
            </select>
            {fixDraft && (
              <p className="mt-1 text-[11px] text-indigo-300">
                После сохранения эта модель будет вызываться кнопкой «Исправить в ветке». Модель разбора логов не изменится.
              </p>
            )}
          </div>

          {!cliProvider && (
          <div className="flex flex-wrap gap-4 text-xs text-slate-300">
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={lLocal}
                onChange={(e) => setLLocal(e.target.checked)}
                className="rounded accent-indigo-500"
              />
              Локальная LLM
            </label>
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={lUseTools}
                onChange={(e) => setLUseTools(e.target.checked)}
                className="rounded accent-indigo-500"
              />
              Agentic Tool Calling (поиск/чтение кода моделью)
            </label>
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={lScrubPii}
                onChange={(e) => setLScrubPii(e.target.checked)}
                className="rounded accent-indigo-500"
              />
              Маскировать секреты/PII в логах
            </label>
          </div>
          )}

          {lTest && <TestResultBanner ok={lTest.ok} msg={lTest.msg} />}

          <div className="flex items-center gap-2 pt-1">
            <button
              type="button"
              disabled={lBusy || (!cliProvider && !lModel)}
              onClick={testLLMForm}
              className="px-3.5 py-2 rounded-lg text-sm bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50"
            >
              Проверить LLM
            </button>
            <button
              type="submit"
              disabled={lBusy}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
            >
              {editingLLM ? <Pencil className="w-4 h-4" /> : <Plus className="w-4 h-4" />}
              {editingLLM ? 'Сохранить изменения' : 'Сохранить профиль'}
            </button>
            {editingLLM && (
              <button
                type="button"
                onClick={resetLLMForm}
                className="px-3 py-2 rounded-lg text-sm text-slate-300 hover:text-white"
              >
                Отмена
              </button>
            )}
          </div>
        </form>

        <div className="space-y-3">
          <h2 className="text-sm font-semibold text-slate-300">Сохранённые LLM-профили ({llms.length})</h2>
          {llms.length === 0 ? (
            <div className="p-6 rounded-xl bg-slate-900/50 border border-slate-800 text-xs text-slate-500">
              Пока нет LLM-профилей. Выберите пресет слева (например, Ollama или OpenAI) и сохраните.
            </div>
          ) : (
            llms.map((p) => (
              <div
                key={p.id}
                className={`p-4 rounded-xl bg-slate-900 border space-y-2 ${
                  editingLLM?.id === p.id ? 'border-indigo-500/60' : 'border-slate-800'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-semibold text-sm text-slate-100">{p.name}</span>
                      <span
                        className={`px-1.5 py-0.5 rounded text-[10px] font-medium border ${
                          p.is_local
                            ? 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30'
                            : 'bg-sky-500/15 text-sky-300 border-sky-500/30'
                        }`}
                      >
                        {p.is_local ? 'LOCAL' : 'CLOUD'}
                      </span>
                      {p.use_tools && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] bg-indigo-500/15 text-indigo-300 border border-indigo-500/30">
                          TOOLS
                        </span>
                      )}
                      {p.scrub_pii && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] bg-amber-500/15 text-amber-300 border border-amber-500/30">
                          PII SCRUB
                        </span>
                      )}
                      {p.provider_type !== 'codex_cli' && p.provider_type !== 'cursor_cli' && (
                        <span
                          title={
                            p.context_window > 0
                              ? `Задано вручную: ${p.context_window.toLocaleString('ru-RU')} токенов`
                              : `Автоопределение: ${(p.effective_context_window || 0).toLocaleString('ru-RU')} токенов`
                          }
                          className="px-1.5 py-0.5 rounded text-[10px] font-mono bg-cyan-500/15 text-cyan-300 border border-cyan-500/30"
                        >
                          CTX {formatContextWindow(p.context_window > 0 ? p.context_window : p.effective_context_window)}
                          {p.context_window === 0 ? ' авто' : ''}
                        </span>
                      )}
                      {p.provider_type !== 'codex_cli' && p.provider_type !== 'cursor_cli' && p.max_tokens > 0 && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] font-mono bg-slate-800 text-slate-300 border border-slate-700">
                          OUT {formatContextWindow(p.max_tokens)}
                        </span>
                      )}
                      {p.provider_type !== 'codex_cli' && p.provider_type !== 'cursor_cli' && p.timeout_sec > 0 && (
                        <span className="px-1.5 py-0.5 rounded text-[10px] font-mono bg-slate-800 text-slate-400 border border-slate-700">
                          {p.timeout_sec}s
                        </span>
                      )}
                    </div>
                    <div className="text-xs font-mono text-slate-400 mt-1 flex items-center gap-1.5">
                      <Server className="w-3.5 h-3.5" />{' '}
                      {p.provider_type === 'codex_cli'
                        ? `Codex CLI${p.model ? ` · ${p.model}` : ''}`
                        : p.provider_type === 'cursor_cli'
                          ? `Cursor${p.model ? ` · ${p.model}` : ''}`
                          : `${p.model} @ ${p.base_url}`}
                    </div>
                    {projects.some((project) => project.fix_llm_profile_id === p.id) && (
                      <div className="text-[11px] text-indigo-300 mt-1">
                        Исправление:{' '}
                        {projects
                          .filter((project) => project.fix_llm_profile_id === p.id)
                          .map((project) => project.name)
                          .join(', ')}
                      </div>
                    )}
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      onClick={() => startEditLLM(p)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                    >
                      <Pencil className="w-3.5 h-3.5" /> Изменить
                    </button>
                    <button
                      onClick={async () => {
                        const r = await api.testLLMSaved(p.id);
                        setSavedTestMsg((prev) => ({
                          ...prev,
                          [p.id]: { ok: r.ok, msg: r.ok ? `OK (${r.reply})` : r.error || 'Ошибка' },
                        }));
                      }}
                      className="px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                    >
                      Тест
                    </button>
                    <button
                      onClick={async () => {
                        if (!confirm('Удалить профиль LLM?')) return;
                        try {
                          await api.deleteLLMProfile(p.id);
                          await load();
                        } catch (e) {
                          alert((e as Error).message);
                        }
                      }}
                      className="p-1.5 rounded text-rose-400 hover:bg-rose-500/10"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                </div>
                {savedTestMsg[p.id] && (
                  <TestResultBanner ok={savedTestMsg[p.id].ok} msg={savedTestMsg[p.id].msg} />
                )}
              </div>
            ))
          )}
        </div>
      </section>

      <TrackerSection
        connections={trackers}
        name={tName}
        token={tToken}
        orgID={tOrgID}
        orgKind={tOrgKind}
        queue={tQueue}
        issueType={tIssueType}
        queues={tQueues}
        test={tTest}
        busy={tBusy}
        editing={editingTracker}
        savedTestMsg={savedTestMsg}
        onName={setTName}
        onToken={setTToken}
        onOrgID={setTOrgID}
        onOrgKind={setTOrgKind}
        onQueue={setTQueue}
        onIssueType={setTIssueType}
        onTest={async () => {
          setTBusy(true);
          setTTest(null);
          try {
            const result =
              editingTracker && !tToken.trim()
                ? await api.testTrackerSaved(editingTracker.id)
                : await api.testTrackerDirect({
                    oauth_token: tToken,
                    org_id: tOrgID,
                    org_kind: tOrgKind,
                    base_url: editingTracker?.base_url,
                  });
            setTQueues(result.queues || []);
            if (result.ok && !tQueue && result.queues?.[0]) {
              setTQueue(result.queues[0].key);
            }
            setTTest({
              ok: result.ok,
              msg: result.ok
                ? `Доступ есть${result.display ? `: ${result.display}` : ''}${
                    result.queues?.length ? `. Очередей: ${result.queues.length}` : ''
                  }`
                : result.error || 'Ошибка',
            });
          } catch (err) {
            setTTest({ ok: false, msg: (err as Error).message });
          } finally {
            setTBusy(false);
          }
        }}
        onSubmit={async (e) => {
          e.preventDefault();
          setTBusy(true);
          setTTest(null);
          const body = {
            name: tName,
            oauth_token: tToken,
            org_id: tOrgID,
            org_kind: tOrgKind,
            queue: tQueue,
            issue_type: tIssueType || 'task',
          };
          try {
            if (editingTracker) {
              await api.updateTracker(editingTracker.id, body);
            } else {
              await api.createTracker(body);
            }
            setEditingTracker(null);
            setTName('');
            setTToken('');
            setTOrgID('');
            setTOrgKind('360');
            setTQueue('');
            setTIssueType('task');
            setTQueues([]);
            setTTest(null);
            await load();
          } catch (err) {
            setTTest({ ok: false, msg: (err as Error).message });
          } finally {
            setTBusy(false);
          }
        }}
        onEdit={(conn) => {
          setEditingTracker(conn);
          setTName(conn.name);
          setTToken('');
          setTOrgID(conn.org_id);
          setTOrgKind(conn.org_kind || '360');
          setTQueue(conn.queue);
          setTIssueType(conn.issue_type || 'task');
          setTQueues([]);
          setTTest(null);
        }}
        onCancelEdit={() => {
          setEditingTracker(null);
          setTName('');
          setTToken('');
          setTOrgID('');
          setTOrgKind('360');
          setTQueue('');
          setTIssueType('task');
          setTQueues([]);
          setTTest(null);
        }}
        onDelete={async (id) => {
          if (!confirm('Удалить подключение Яндекс Трекера?')) return;
          try {
            await api.deleteTracker(id);
            if (editingTracker?.id === id) {
              setEditingTracker(null);
            }
            await load();
          } catch (err) {
            alert((err as Error).message);
          }
        }}
        onSavedTest={async (id) => {
          const result = await api.testTrackerSaved(id);
          setSavedTestMsg((prev) => ({
            ...prev,
            [id]: {
              ok: result.ok,
              msg: result.ok
                ? `OK${result.display ? ` (${result.display})` : ''}`
                : result.error || 'Ошибка',
            },
          }));
        }}
      />

      <MCPSection projects={projects} />
    </div>
  );
}

function TrackerSection(props: {
  connections: TrackerConnection[];
  name: string;
  token: string;
  orgID: string;
  orgKind: TrackerOrgKind;
  queue: string;
  issueType: string;
  queues: TrackerQueue[];
  test: { ok: boolean; msg: string } | null;
  busy: boolean;
  editing: TrackerConnection | null;
  savedTestMsg: Record<string, { ok: boolean; msg: string }>;
  onName: (value: string) => void;
  onToken: (value: string) => void;
  onOrgID: (value: string) => void;
  onOrgKind: (value: TrackerOrgKind) => void;
  onQueue: (value: string) => void;
  onIssueType: (value: string) => void;
  onTest: () => void;
  onSubmit: (e: React.FormEvent) => void;
  onEdit: (conn: TrackerConnection) => void;
  onCancelEdit: () => void;
  onDelete: (id: string) => void;
  onSavedTest: (id: string) => void;
}) {
  return (
    <section className="grid grid-cols-1 lg:grid-cols-2 gap-6 pt-4 border-t border-slate-800">
      <form onSubmit={props.onSubmit} className="p-5 rounded-xl bg-slate-900 border border-slate-800 space-y-4">
        <div className="flex items-center gap-2 text-base font-semibold text-slate-100">
          <ListPlus className="w-5 h-5 text-amber-400" />
          {props.editing ? `Изменение: ${props.editing.name}` : 'Яндекс Трекер'}
        </div>
        <p className="text-xs text-slate-500">
          OAuth-токен с правом tracker:write. ID организации берётся в настройках Трекера. Для Yandex Cloud
          выберите Cloud — иначе запрос уйдёт с заголовком X-Org-ID.
        </p>
        <div className="space-y-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Название</label>
            <input
              required
              value={props.name}
              onChange={(e) => props.onName(e.target.value)}
              placeholder="Трекер команды"
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">OAuth-токен</label>
            <input
              type="password"
              required={!props.editing?.has_token}
              value={props.token}
              onChange={(e) => props.onToken(e.target.value)}
              placeholder={props.editing?.has_token ? 'Пусто — оставить сохранённый токен' : 'y0_...'}
              className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">ID организации</label>
              <input
                required
                value={props.orgID}
                onChange={(e) => props.onOrgID(e.target.value)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Тип организации</label>
              <select
                value={props.orgKind}
                onChange={(e) => props.onOrgKind(e.target.value as TrackerOrgKind)}
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm"
              >
                <option value="360">Яндекс 360</option>
                <option value="cloud">Yandex Cloud</option>
              </select>
            </div>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Очередь</label>
              <input
                required
                value={props.queue}
                onChange={(e) => props.onQueue(e.target.value)}
                placeholder="TREK"
                list="tracker-queues"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono uppercase"
              />
              <datalist id="tracker-queues">
                {props.queues.map((q) => (
                  <option key={q.key} value={q.key}>
                    {q.name}
                  </option>
                ))}
              </datalist>
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Тип задачи</label>
              <input
                value={props.issueType}
                onChange={(e) => props.onIssueType(e.target.value)}
                placeholder="task"
                className="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono"
              />
            </div>
          </div>
        </div>
        {props.test && <TestResultBanner ok={props.test.ok} msg={props.test.msg} />}
        <div className="flex items-center gap-2">
          <button
            type="submit"
            disabled={props.busy}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg text-sm font-medium bg-indigo-600 hover:bg-indigo-500 text-white disabled:opacity-50"
          >
            <Plus className="w-4 h-4" /> {props.editing ? 'Сохранить' : 'Добавить'}
          </button>
          <button
            type="button"
            disabled={props.busy}
            onClick={props.onTest}
            className="px-3 py-2 rounded-lg text-sm bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50"
          >
            Проверить
          </button>
          {props.editing && (
            <button type="button" onClick={props.onCancelEdit} className="px-3 py-2 text-sm text-slate-400">
              Отмена
            </button>
          )}
        </div>
      </form>

      <div className="space-y-3">
        <h2 className="text-sm font-semibold text-slate-300">Сохранённые Трекеры ({props.connections.length})</h2>
        {props.connections.length === 0 ? (
          <p className="text-sm text-slate-500">Подключений пока нет. Без них задачу из инцидента создать нельзя.</p>
        ) : (
          props.connections.map((conn) => (
            <div key={conn.id} className="p-4 rounded-xl bg-slate-900 border border-slate-800 space-y-2">
              <div className="flex items-start justify-between gap-3">
                <div>
                  <div className="font-medium text-slate-100">{conn.name}</div>
                  <div className="text-xs text-slate-400 mt-1">
                    Очередь {conn.queue} · тип {conn.issue_type} ·{' '}
                    {conn.org_kind === 'cloud' ? 'Cloud' : 'Яндекс 360'} · org {conn.org_id}
                  </div>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => props.onEdit(conn)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                  >
                    <Pencil className="w-3.5 h-3.5" /> Изменить
                  </button>
                  <button
                    onClick={() => props.onSavedTest(conn.id)}
                    className="px-2.5 py-1 rounded text-xs bg-slate-800 hover:bg-slate-700 border border-slate-700"
                  >
                    Тест
                  </button>
                  <button
                    onClick={() => props.onDelete(conn.id)}
                    className="p-1.5 rounded text-rose-400 hover:bg-rose-500/10"
                  >
                    <Trash2 className="w-4 h-4" />
                  </button>
                </div>
              </div>
              {props.savedTestMsg[conn.id] && (
                <TestResultBanner ok={props.savedTestMsg[conn.id].ok} msg={props.savedTestMsg[conn.id].msg} />
              )}
            </div>
          ))
        )}
      </div>
    </section>
  );
}

function TestResultBanner({ ok, msg }: { ok: boolean; msg: string }) {
  return (
    <div
      className={`p-2.5 rounded-lg text-xs flex items-start gap-2 border ${
        ok
          ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
          : 'bg-rose-500/10 border-rose-500/30 text-rose-300'
      }`}
    >
      {ok ? <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" /> : <XCircle className="w-4 h-4 shrink-0 mt-0.5" />}
      <span className="break-all">{msg}</span>
    </div>
  );
}
