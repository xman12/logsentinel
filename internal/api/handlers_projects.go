package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"logsentinel/internal/grafana"
	"logsentinel/internal/logql"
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
	if !s.fixLLMExists(w, r, req.FixLLMProfileID) {
		return
	}
	if !s.relatedProjectsExist(w, r, req.ID, req.RelatedProjectIDs) {
		return
	}
	if !s.mcpServersExist(w, r, req.MCPServerIDs) {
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
	if !s.fixLLMExists(w, r, req.FixLLMProfileID) {
		return
	}
	if !s.relatedProjectsExist(w, r, req.ID, req.RelatedProjectIDs) {
		return
	}
	if !s.mcpServersExist(w, r, req.MCPServerIDs) {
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

func (s *Server) handleSearchProjectLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Query           string `json:"query"`
		Mode            string `json:"mode"`
		CaseInsensitive bool   `json:"case_insensitive"`
		LookbackMinutes int    `json:"lookback_minutes"`
		Limit           int    `json:"limit"`
		Channel         string `json:"channel"`
		From            string `json:"from"`
		To              string `json:"to"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if req.Mode == "" {
		req.Mode = "contains"
	}
	if req.LookbackMinutes <= 0 {
		req.LookbackMinutes = 60
	}
	if req.LookbackMinutes > 7*24*60 {
		req.LookbackMinutes = 7 * 24 * 60
	}
	if req.Limit <= 0 {
		req.Limit = 100
	}
	if req.Limit > 500 {
		req.Limit = 500
	}
	req.Channel = strings.TrimSpace(req.Channel)
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" && req.Channel == "" && strings.TrimSpace(req.From) == "" && strings.TrimSpace(req.To) == "" {
		writeError(w, http.StatusBadRequest, "укажите текст, channel или даты")
		return
	}

	project, err := s.store.GetProject(r.Context(), id, false)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	var built string
	if req.Query == "" && req.Channel == "" {
		built, err = logql.StreamSelector(project.LogQLQuery)
	} else {
		built, err = logql.BuildSearchFiltered(project.LogQLQuery, req.Query, req.Mode, req.CaseInsensitive, req.Channel)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	conn, err := s.store.GetGrafanaConnection(r.Context(), project.GrafanaConnectionID, true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	client := grafana.NewClientFromConnection(conn)
	start, end, err := searchWindow(req.From, req.To, req.LookbackMinutes, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := client.QueryRange(r.Context(), project.LokiDatasourceUID, built, start, end, req.Limit)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"logql": built,
			"error": err.Error(),
		})
		return
	}

	type hit struct {
		Timestamp time.Time         `json:"timestamp"`
		Line      string            `json:"line"`
		Labels    map[string]string `json:"labels,omitempty"`
		Matches   int               `json:"matches"`
	}
	hits := make([]hit, 0, len(entries))
	totalMatches := 0
	for _, e := range entries {
		n := 0
		if req.Query != "" {
			n = logql.CountMatches(e.Line, req.Query, req.Mode, req.CaseInsensitive)
			if n == 0 {
				n = 1
			}
			totalMatches += n
		}
		hits = append(hits, hit{
			Timestamp: e.Timestamp,
			Line:      e.Line,
			Labels:    e.Labels,
			Matches:   n,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"logql":            built,
		"count":            len(hits),
		"occurrences":      totalMatches,
		"lookback_minutes": req.LookbackMinutes,
		"channel":          req.Channel,
		"from":             start.Format(time.RFC3339),
		"to":               end.Format(time.RFC3339),
		"entries":          hits,
	})
}

func searchWindow(fromRaw, toRaw string, lookbackMin int, now time.Time) (time.Time, time.Time, error) {
	from, err := parseSearchTime(fromRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("некорректная дата «с»")
	}
	to, err := parseSearchTime(toRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("некорректная дата «по»")
	}
	end := now
	if !to.IsZero() {
		end = to
	}
	var start time.Time
	if !from.IsZero() {
		start = from
	} else {
		start = end.Add(-time.Duration(lookbackMin) * time.Minute)
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("дата «с» должна быть раньше «по»")
	}
	if end.Sub(start) > 7*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("интервал больше 7 дней")
	}
	return start, end, nil
}

func parseSearchTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unparsed")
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

func (s *Server) relatedProjectsExist(w http.ResponseWriter, r *http.Request, selfID string, ids []string) bool {
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || id == selfID {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if _, err := s.store.GetProject(r.Context(), id, false); err != nil {
			writeError(w, http.StatusBadRequest, "связанный проект не найден")
			return false
		}
	}
	return true
}

func (s *Server) fixLLMExists(w http.ResponseWriter, r *http.Request, id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return true
	}
	if _, err := s.store.GetLLMProfile(r.Context(), id, false); err != nil {
		writeError(w, http.StatusBadRequest, "профиль LLM для исправления не найден")
		return false
	}
	return true
}

func (s *Server) mcpServersExist(w http.ResponseWriter, r *http.Request, ids []string) bool {
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if _, err := s.store.GetMCPServer(r.Context(), id, false); err != nil {
			writeError(w, http.StatusBadRequest, "MCP-сервер не найден")
			return false
		}
	}
	return true
}
