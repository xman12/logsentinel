package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync"

	"logsentinel/internal/codex"
	"logsentinel/internal/cursorcli"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
	"logsentinel/internal/worker"
)

type Server struct {
	store     *storage.Store
	repos     *repo.Manager
	scheduler *worker.Scheduler
	logger    *slog.Logger
	webFS     fs.FS
	mux       *http.ServeMux
	fixRuns   sync.Map
	chatRuns  sync.Map
	codex     *codex.Client
	cursor    *cursorcli.Client
}

func NewServer(store *storage.Store, repos *repo.Manager, scheduler *worker.Scheduler, logger *slog.Logger, webFS fs.FS) *Server {
	s := &Server{
		store:     store,
		repos:     repos,
		scheduler: scheduler,
		logger:    logger,
		webFS:     webFS,
		mux:       http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

// SetCodex connects the local Codex CLI used by profiles of type codex_cli.
func (s *Server) SetCodex(c *codex.Client) {
	s.codex = c
}

// SetCursor connects the local Cursor CLI used by profiles of type cursor_cli.
func (s *Server) SetCursor(c *cursorcli.Client) {
	s.cursor = c
}

// DesktopHandler is served only behind the desktop session guard, without CORS.
func (s *Server) DesktopHandler() http.Handler { return s.mux }

func (s *Server) Handler() http.Handler {
	return s.corsMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Grafana connections
	s.mux.HandleFunc("GET /api/grafana-connections", s.handleListGrafana)
	s.mux.HandleFunc("POST /api/grafana-connections", s.handleCreateGrafana)
	s.mux.HandleFunc("PUT /api/grafana-connections/{id}", s.handleUpdateGrafana)
	s.mux.HandleFunc("DELETE /api/grafana-connections/{id}", s.handleDeleteGrafana)
	s.mux.HandleFunc("POST /api/grafana-connections/test", s.handleTestGrafanaDirect)
	s.mux.HandleFunc("POST /api/grafana-connections/{id}/test", s.handleTestGrafanaSaved)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/datasources", s.handleListGrafanaDatasources)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/loki/{uid}/labels", s.handleListLokiLabels)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/loki/{uid}/labels/{label}/values", s.handleListLokiLabelValues)
	s.mux.HandleFunc("POST /api/grafana-connections/{id}/loki/{uid}/preview", s.handlePreviewLokiQuery)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/metric-datasources", s.handleListMetricDatasources)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/jaeger-datasources", s.handleListJaegerDatasources)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/jaeger/{uid}/services", s.handleListJaegerServices)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/jaeger/{uid}/operations", s.handleListJaegerOperations)
	s.mux.HandleFunc("POST /api/grafana-connections/{id}/jaeger/{uid}/search", s.handleSearchJaegerTraces)
	s.mux.HandleFunc("GET /api/grafana-connections/{id}/jaeger/{uid}/traces/{traceID}", s.handleGetJaegerTrace)
	s.mux.HandleFunc("POST /api/grafana-connections/{id}/traces/{traceID}/logs", s.handleCorrelateTraceLogs)
	s.mux.HandleFunc("POST /api/grafana-connections/{id}/import-dashboard", s.handleImportGrafanaDashboard)

	// Metric monitors
	s.mux.HandleFunc("GET /api/monitors", s.handleListMonitors)
	s.mux.HandleFunc("GET /api/projects/{id}/monitors", s.handleListMonitors)
	s.mux.HandleFunc("POST /api/projects/{id}/monitors", s.handleCreateMonitor)
	s.mux.HandleFunc("POST /api/projects/{id}/monitors/batch", s.handleBatchCreateMonitors)
	s.mux.HandleFunc("PUT /api/monitors/{id}", s.handleUpdateMonitor)
	s.mux.HandleFunc("DELETE /api/monitors/{id}", s.handleDeleteMonitor)
	s.mux.HandleFunc("POST /api/monitors/{id}/check", s.handleCheckMonitor)

	// LLM profiles
	s.mux.HandleFunc("GET /api/llm-profiles", s.handleListLLMProfiles)
	s.mux.HandleFunc("POST /api/llm-profiles", s.handleCreateLLMProfile)
	s.mux.HandleFunc("PUT /api/llm-profiles/{id}", s.handleUpdateLLMProfile)
	s.mux.HandleFunc("DELETE /api/llm-profiles/{id}", s.handleDeleteLLMProfile)
	s.mux.HandleFunc("POST /api/llm-profiles/test", s.handleTestLLMDirect)
	s.mux.HandleFunc("POST /api/llm-profiles/{id}/test", s.handleTestLLMSaved)
	s.mux.HandleFunc("GET /api/codex/status", s.handleCodexStatus)
	s.mux.HandleFunc("POST /api/codex/login", s.handleCodexLogin)
	s.mux.HandleFunc("POST /api/codex/logout", s.handleCodexLogout)
	s.mux.HandleFunc("GET /api/cursor/status", s.handleCursorStatus)
	s.mux.HandleFunc("POST /api/cursor/login", s.handleCursorLogin)
	s.mux.HandleFunc("POST /api/cursor/logout", s.handleCursorLogout)

	// Projects
	s.mux.HandleFunc("GET /api/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	s.mux.HandleFunc("PUT /api/projects/{id}", s.handleUpdateProject)
	s.mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	s.mux.HandleFunc("POST /api/projects/test-gitlab", s.handleTestGitLab)
	s.mux.HandleFunc("GET /api/local-repos", s.handleListLocalRepos)
	s.mux.HandleFunc("POST /api/projects/{id}/scan", s.handleScanProject)
	s.mux.HandleFunc("POST /api/projects/{id}/analyze-log", s.handleAnalyzeManualLog)
	s.mux.HandleFunc("POST /api/projects/{id}/search-logs", s.handleSearchProjectLogs)
	s.mux.HandleFunc("POST /api/projects/{id}/correlate", s.handleCorrelateProjectLog)
	s.mux.HandleFunc("GET /api/scan-runs", s.handleListScanRuns)

	// Incidents
	s.mux.HandleFunc("GET /api/incidents", s.handleListIncidents)
	s.mux.HandleFunc("GET /api/incidents/stats", s.handleIncidentStats)
	s.mux.HandleFunc("POST /api/incidents/clear", s.handleClearIncidents)
	s.mux.HandleFunc("GET /api/incidents/{id}", s.handleGetIncident)
	s.mux.HandleFunc("PATCH /api/incidents/{id}/status", s.handleUpdateIncidentStatus)
	s.mux.HandleFunc("POST /api/incidents/{id}/reanalyze", s.handleReanalyzeIncident)
	s.mux.HandleFunc("POST /api/incidents/{id}/fix", s.handleStartIncidentFix)
	s.mux.HandleFunc("DELETE /api/incidents/{id}", s.handleDeleteIncident)

	// Yandex Tracker
	s.mux.HandleFunc("GET /api/tracker-connections", s.handleListTracker)
	s.mux.HandleFunc("POST /api/tracker-connections", s.handleCreateTracker)
	s.mux.HandleFunc("PUT /api/tracker-connections/{id}", s.handleUpdateTracker)
	s.mux.HandleFunc("DELETE /api/tracker-connections/{id}", s.handleDeleteTracker)
	s.mux.HandleFunc("POST /api/tracker-connections/test", s.handleTestTrackerDirect)
	s.mux.HandleFunc("POST /api/tracker-connections/{id}/test", s.handleTestTrackerSaved)
	s.mux.HandleFunc("POST /api/incidents/{id}/tracker", s.handleCreateTrackerIssue)

	// MCP servers
	s.mux.HandleFunc("GET /api/mcp-servers", s.handleListMCPServers)
	s.mux.HandleFunc("POST /api/mcp-servers", s.handleCreateMCPServer)
	s.mux.HandleFunc("GET /api/mcp-servers/{id}", s.handleGetMCPServer)
	s.mux.HandleFunc("PUT /api/mcp-servers/{id}", s.handleUpdateMCPServer)
	s.mux.HandleFunc("DELETE /api/mcp-servers/{id}", s.handleDeleteMCPServer)
	s.mux.HandleFunc("POST /api/mcp-servers/test", s.handleTestMCPServerDirect)
	s.mux.HandleFunc("POST /api/mcp-servers/{id}/test", s.handleTestMCPServerSaved)

	// Interactive investigation chat
	s.mux.HandleFunc("GET /api/chat/sessions", s.handleListChatSessions)
	s.mux.HandleFunc("POST /api/chat/sessions", s.handleCreateChatSession)
	s.mux.HandleFunc("GET /api/chat/sessions/{id}", s.handleGetChatSession)
	s.mux.HandleFunc("PATCH /api/chat/sessions/{id}", s.handleUpdateChatSession)
	s.mux.HandleFunc("DELETE /api/chat/sessions/{id}", s.handleDeleteChatSession)
	s.mux.HandleFunc("POST /api/chat/sessions/{id}/messages", s.handleSendChatMessage)
	s.mux.HandleFunc("POST /api/chat/sessions/{id}/cancel", s.handleCancelChatSession)

	// LLM usage / token spend
	s.mux.HandleFunc("GET /api/usage/stats", s.handleLLMUsageStats)

	// Embedded SPA frontend
	if s.webFS != nil {
		s.mux.Handle("/", s.spaHandler())
	}
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if _, err := fs.Stat(s.webFS, clean); err != nil {
			// Fallback to index.html for client-side SPA routes
			data, readErr := fs.ReadFile(s.webFS, "index.html")
			if readErr != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func mapStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		writeError(w, http.StatusConflict, "cannot delete: resource is referenced by an existing project")
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}
