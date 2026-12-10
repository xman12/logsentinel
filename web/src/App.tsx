import { useState } from 'react';
import { Activity, BarChart3, Coins, FlaskConical, FolderGit2, Plug, Search, ShieldAlert, Waypoints } from 'lucide-react';
import { IncidentsPage } from './components/IncidentsPage';
import { MetricsPage } from './components/MetricsPage';
import { ProjectsPage } from './components/ProjectsPage';
import { ConnectionsPage } from './components/ConnectionsPage';
import { PlaygroundPage } from './components/PlaygroundPage';
import { UsagePage } from './components/UsagePage';
import { LogSearchPage } from './components/LogSearchPage';
import { TracesPage } from './components/TracesPage';

type Tab = 'incidents' | 'search' | 'traces' | 'metrics' | 'projects' | 'connections' | 'playground' | 'usage';

export function App() {
  const [tab, setTab] = useState<Tab>('incidents');

  const navItems: { id: Tab; label: string; icon: React.ReactNode }[] = [
    { id: 'incidents', label: 'Инциденты', icon: <ShieldAlert className="w-4 h-4" /> },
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
            return (
              <button
                key={item.id}
                onClick={() => setTab(item.id)}
                className={`flex items-center gap-2.5 px-3 py-2 rounded-lg text-sm font-medium transition whitespace-nowrap ${
                  active
                    ? 'bg-indigo-600/20 text-indigo-300 border border-indigo-500/30'
                    : 'text-slate-400 hover:text-slate-200 hover:bg-slate-800/70 border border-transparent'
                }`}
              >
                {item.icon}
                {item.label}
              </button>
            );
          })}
        </nav>

        <div className="mt-auto hidden md:block px-2 text-[11px] text-slate-500 leading-relaxed">
          Go + SQLite • Поддержка локальных (Ollama/vLLM) и внешних LLM
        </div>
      </aside>

      {/* Main content */}
      <main className="flex-1 p-5 md:p-8 max-w-6xl w-full mx-auto">
        {tab === 'incidents' && <IncidentsPage />}
        {tab === 'search' && <LogSearchPage />}
        {tab === 'traces' && <TracesPage />}
        {tab === 'metrics' && <MetricsPage />}
        {tab === 'projects' && <ProjectsPage />}
        {tab === 'connections' && <ConnectionsPage />}
        {tab === 'playground' && <PlaygroundPage />}
        {tab === 'usage' && <UsagePage />}
      </main>
    </div>
  );
}

export default App;
