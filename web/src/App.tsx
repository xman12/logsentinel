import { useEffect, useState } from 'react';
import {
  Activity,
  BarChart3,
  Coins,
  FlaskConical,
  FolderGit2,
  MessagesSquare,
  Plug,
  Search,
  ShieldAlert,
  Volume2,
  VolumeX,
  Waypoints,
} from 'lucide-react';
import { IncidentsPage } from './components/IncidentsPage';
import { ChatPage } from './components/ChatPage';
import { MetricsPage } from './components/MetricsPage';
import { ProjectsPage } from './components/ProjectsPage';
import { ConnectionsPage } from './components/ConnectionsPage';
import { PlaygroundPage } from './components/PlaygroundPage';
import { UsagePage } from './components/UsagePage';
import { LogSearchPage } from './components/LogSearchPage';
import { TracesPage } from './components/TracesPage';
import { useIncidentAlerts } from './incidentAlerts';
import { isIncidentsPath, parseIncidentId, setIncidentRoute, setListRoute } from './incidentRoute';

type Tab = 'incidents' | 'chat' | 'search' | 'traces' | 'metrics' | 'projects' | 'connections' | 'playground' | 'usage';

export function App() {
  const [tab, setTab] = useState<Tab>('incidents');
  const [openFixModel, setOpenFixModel] = useState(false);
  const [incidentId, setIncidentId] = useState<string | undefined>(() => parseIncidentId() || undefined);

  const openIncident = (id: string, replace = false) => {
    setIncidentId(id);
    setTab('incidents');
    setIncidentRoute(id, replace);
  };

  const closeIncident = (replace = false) => {
    setIncidentId(undefined);
    if (tab === 'incidents' || isIncidentsPath()) {
      setListRoute(replace);
    }
  };

  useEffect(() => {
    const open = (event: Event) => {
      const id = (event as CustomEvent<string>).detail;
      if (id) openIncident(id);
    };
    window.addEventListener('desktopIncident', open);
    return () => window.removeEventListener('desktopIncident', open);
  }, []);

  useEffect(() => {
    const sync = () => {
      const id = parseIncidentId();
      if (id) {
        setIncidentId(id);
        setTab('incidents');
        return;
      }
      setIncidentId(undefined);
      if (isIncidentsPath()) setTab('incidents');
    };
    window.addEventListener('popstate', sync);
    return () => window.removeEventListener('popstate', sync);
  }, []);

  const alerts = useIncidentAlerts();

  useEffect(() => {
    if (tab === 'incidents') alerts.acknowledge();
  }, [tab, alerts.unseen, alerts.acknowledge]);

  const navItems: { id: Tab; label: string; icon: React.ReactNode }[] = [
    { id: 'incidents', label: 'Инциденты', icon: <ShieldAlert className="w-4 h-4" /> },
    { id: 'chat', label: 'Расследование', icon: <MessagesSquare className="w-4 h-4" /> },
    { id: 'search', label: 'Поиск логов', icon: <Search className="w-4 h-4" /> },
    { id: 'traces', label: 'Трейсы', icon: <Waypoints className="w-4 h-4" /> },
    { id: 'metrics', label: 'Графики', icon: <BarChart3 className="w-4 h-4" /> },
    { id: 'projects', label: 'Проекты', icon: <FolderGit2 className="w-4 h-4" /> },
    { id: 'connections', label: 'Подключения', icon: <Plug className="w-4 h-4" /> },
    { id: 'playground', label: 'Тест анализа', icon: <FlaskConical className="w-4 h-4" /> },
    { id: 'usage', label: 'Расход', icon: <Coins className="w-4 h-4" /> },
  ];

  return (
    <div className="min-h-screen bg-slate-950 text-slate-100 flex flex-col md:flex-row">
      {/* Sidebar */}
      <aside className="w-full md:w-60 bg-slate-900/90 border-b md:border-b-0 md:border-r border-slate-800 p-4 flex flex-col gap-6 shrink-0">
        <div className="flex items-center gap-2.5 px-2">
          <div className="w-8 h-8 rounded-lg bg-indigo-600 flex items-center justify-center shadow-lg shadow-indigo-600/30">
            <Activity className="w-5 h-5 text-white" />
          </div>
          <div>
            <div className="font-bold text-sm tracking-tight text-slate-100">LogSentinel</div>
            <div className="text-[11px] text-slate-400">Loki • Jaeger • AI</div>
          </div>
        </div>

        <nav className="flex md:flex-col gap-1 overflow-x-auto">
          {navItems.map((item) => {
            const active = tab === item.id;
            const alerting = item.id === 'incidents' && alerts.unseen > 0 && !active;
            return (
              <button
                key={item.id}
                onClick={() => {
                  if (item.id === 'incidents') {
                    setIncidentId(undefined);
                    setListRoute();
                  } else if (incidentId || isIncidentsPath()) {
                    setIncidentId(undefined);
                    window.history.replaceState({}, '', '/');
                  }
                  setTab(item.id);
                }}
                className={`flex items-center gap-2.5 px-3 py-2 rounded-lg text-sm font-medium transition whitespace-nowrap border ${
                  alerting
                    ? 'incident-nav-alert text-red-100'
                    : active
                      ? 'bg-indigo-600/20 text-indigo-300 border-indigo-500/30'
                      : 'text-slate-400 hover:text-slate-200 hover:bg-slate-800/70 border-transparent'
                }`}
                style={
                  alerting
                    ? ({
                        '--alert-bg': alerts.hasCritical ? 'rgba(239, 68, 68, 0.28)' : 'rgba(249, 115, 22, 0.28)',
                        '--alert-ring': alerts.hasCritical ? 'rgba(239, 68, 68, 0.9)' : 'rgba(249, 115, 22, 0.9)',
                      } as React.CSSProperties)
                    : undefined
                }
              >
                {item.icon}
                {item.label}
                {alerting && (
                  <span className="ml-auto min-w-5 h-5 px-1 rounded-full bg-red-500 text-[10px] font-bold text-white inline-flex items-center justify-center">
                    {alerts.unseen > 9 ? '9+' : alerts.unseen}
                  </span>
                )}
              </button>
            );
          })}
        </nav>

        <div className="mt-auto px-2 flex flex-col gap-3">
          <button
            type="button"
            onClick={alerts.toggleSound}
            className={`flex items-center gap-2 px-2.5 py-2 rounded-lg text-left border transition ${
              alerts.soundOn
                ? 'border-slate-700 text-slate-200 hover:bg-slate-800/70'
                : 'border-slate-800 text-slate-500 hover:text-slate-300'
            }`}
            title="Звук для новых инцидентов critical и high. Вкладка браузера мигает, пока она не активна."
          >
            {alerts.soundOn ? <Volume2 className="w-4 h-4 shrink-0" /> : <VolumeX className="w-4 h-4 shrink-0" />}
            <span>
              <span className="block text-xs font-medium">{alerts.soundOn ? 'Звук включён' : 'Звук выключен'}</span>
              <span className="block text-[10px] text-slate-500">critical и high</span>
            </span>
          </button>
          <div className="hidden md:block text-[11px] text-slate-500 leading-relaxed">
            Go + SQLite • Поддержка локальных (Ollama/vLLM) и внешних LLM
          </div>
        </div>
      </aside>

      {/* Main content */}
      <main className="flex-1 p-5 md:p-8 max-w-6xl w-full mx-auto">
        {tab === 'incidents' && (
          <IncidentsPage
            incidentId={incidentId}
            onOpenIncident={openIncident}
            onCloseIncident={closeIncident}
          />
        )}
        {tab === 'chat' && <ChatPage onOpenConnections={() => setTab('connections')} />}
        {tab === 'search' && <LogSearchPage />}
        {tab === 'traces' && <TracesPage />}
        {tab === 'metrics' && <MetricsPage />}
        {tab === 'projects' && (
          <ProjectsPage
            onManageModels={() => {
              setOpenFixModel(true);
              setTab('connections');
            }}
          />
        )}
        {tab === 'connections' && (
          <ConnectionsPage
            startFixModel={openFixModel}
            onStartFixModelHandled={() => setOpenFixModel(false)}
          />
        )}
        {tab === 'playground' && <PlaygroundPage />}
        {tab === 'usage' && <UsagePage />}
      </main>
    </div>
  );
}

export default App;
