package api

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"logsentinel/internal/model"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListProjects(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProject(r.Context(), r.PathValue("id"), false)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req model.Project
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := validateProject(req); err != "" {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	created, err := s.store.CreateProject(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	created.GitLabToken = ""
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	var req model.Project
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = r.PathValue("id")
	if err := validateProject(req); err != "" {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.store.UpdateProject(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	updated.GitLabToken = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestGitLab(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RepoURL string `json:"gitlab_repo_url"`
		Token   string `json:"gitlab_token"`
		Branch  string `json:"git_branch"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	msg, err := s.repos.TestAccess(r.Context(), req.RepoURL, req.Token, req.Branch)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

type localRepoEntry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	HasGit bool   `json:"has_git"`
}

func (s *Server) handleListLocalRepos(w http.ResponseWriter, r *http.Request) {
	root := os.Getenv("LOGSENTINEL_LOCAL_REPOS_DIR")
	if root == "" {
		root = "/repos"
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"root": root, "available": false, "repos": []localRepoEntry{}})
		return
	}
	out := make([]localRepoEntry, 0)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(root, e.Name())
		_, gitErr := os.Stat(filepath.Join(full, ".git"))
		out = append(out, localRepoEntry{
			Name:   e.Name(),
			Path:   full,
			HasGit: gitErr == nil,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"root": root, "available": true, "repos": out})
}

func (s *Server) handleScanProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.scheduler.ScanProject(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "run": run, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": run})
}

func (s *Server) handleAnalyzeManualLog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		RawLog       string            `json:"raw_log"`
		Labels       map[string]string `json:"labels"`
		SaveIncident bool              `json:"save_incident"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.RawLog) == "" {
		writeError(w, http.StatusBadRequest, "raw_log is required")
		return
	}
	inc, err := s.scheduler.AnalyzeManualLog(r.Context(), id, req.RawLog, req.Labels, req.SaveIncident)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleListScanRuns(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.store.ListScanRuns(r.Context(), projectID, limit)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func validateProject(p model.Project) string {
	if strings.TrimSpace(p.Name) == "" {
		return "name is required"
	}
	if strings.TrimSpace(p.GrafanaConnectionID) == "" {
		return "grafana_connection_id is required"
	}
	if strings.TrimSpace(p.LokiDatasourceUID) == "" {
		return "loki_datasource_uid is required"
	}
	if strings.TrimSpace(p.LogQLQuery) == "" {
		return "logql_query is required"
	}
	if strings.TrimSpace(p.GitLabRepoURL) == "" {
		return "gitlab_repo_url is required"
	}
	if strings.TrimSpace(p.LLMProfileID) == "" {
		return "llm_profile_id is required"
	}
	return ""
}
