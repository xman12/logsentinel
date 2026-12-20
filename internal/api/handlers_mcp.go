package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"logsentinel/internal/mcp"
	"logsentinel/internal/model"
)

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListMCPServers(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetMCPServer(w http.ResponseWriter, r *http.Request) {
	srv, err := s.store.GetMCPServer(r.Context(), r.PathValue("id"), false)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, srv)
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	var req model.MCPServer
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if msg := validateMCPServer(req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	created, err := s.store.CreateMCPServer(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	var req model.MCPServer
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = r.PathValue("id")
	if msg := validateMCPServer(req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	updated, err := s.store.UpdateMCPServer(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteMCPServer(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestMCPServerDirect(w http.ResponseWriter, r *http.Request) {
	var req model.MCPServer
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	// If testing while editing an existing server, fill empty secret keys from saved record.
	if strings.TrimSpace(req.ID) != "" {
		if existing, err := s.store.GetMCPServer(r.Context(), req.ID, true); err == nil {
			req.Headers = mergeTestSecrets(existing.Headers, req.Headers)
			req.Env = mergeTestSecrets(existing.Env, req.Env)
		}
	}
	if msg := validateMCPServer(req); msg != "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
		return
	}
	s.runMCPTest(w, r, req, false)
}

func (s *Server) handleTestMCPServerSaved(w http.ResponseWriter, r *http.Request) {
	srv, err := s.store.GetMCPServer(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	s.runMCPTest(w, r, srv, true)
}

func (s *Server) runMCPTest(w http.ResponseWriter, r *http.Request, srv model.MCPServer, persistCache bool) {
	timeoutSec := srv.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	client, err := mcp.Connect(ctx, srv)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer client.Close()

	tools, err := client.ListTools(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	allowed := mcp.FilterTools(srv, tools)

	var updated *model.MCPServer
	if persistCache && srv.ID != "" {
		_ = s.store.UpdateMCPServerCachedTools(r.Context(), srv.ID, tools)
		if u, err := s.store.GetMCPServer(r.Context(), srv.ID, false); err == nil {
			updated = &u
		}
	}

	resp := map[string]any{
		"ok":            true,
		"tools":         tools,
		"total_count":   len(tools),
		"allowed_count": len(allowed),
	}
	if updated != nil {
		resp["server"] = updated
	}
	writeJSON(w, http.StatusOK, resp)
}

func validateMCPServer(srv model.MCPServer) string {
	if strings.TrimSpace(srv.Name) == "" {
		return "Укажите название MCP-сервера"
	}
	switch srv.Transport {
	case "", model.MCPTransportHTTP:
		if strings.TrimSpace(srv.URL) == "" {
			return "Укажите URL MCP-сервера (http:// или https://)"
		}
		low := strings.ToLower(strings.TrimSpace(srv.URL))
		if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
			return "URL должен начинаться с http:// или https://"
		}
	case model.MCPTransportStdio:
		if strings.TrimSpace(srv.Command) == "" {
			return "Укажите команду запуска для stdio MCP (например, npx, python3, uvx)"
		}
	default:
		return "Неподдерживаемый транспорт MCP: " + string(srv.Transport)
	}
	return ""
}

func mergeTestSecrets(existing, incoming map[string]string) map[string]string {
	if incoming == nil {
		return existing
	}
	out := make(map[string]string, len(incoming))
	for k, v := range incoming {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if v == "" {
			if prev, ok := existing[k]; ok && prev != "" {
				out[k] = prev
			}
			continue
		}
		out[k] = v
	}
	return out
}
