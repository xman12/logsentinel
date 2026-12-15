package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"logsentinel/internal/model"
	"logsentinel/internal/storage"
	"logsentinel/internal/tracker"
)

func (s *Server) handleListTracker(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListTrackerConnections(r.Context())
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateTracker(w http.ResponseWriter, r *http.Request) {
	var req model.TrackerConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := validateTracker(req, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateTrackerConnection(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateTracker(w http.ResponseWriter, r *http.Request) {
	var req model.TrackerConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.ID = r.PathValue("id")
	if err := validateTracker(req, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdateTrackerConnection(r.Context(), req)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteTracker(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTrackerConnection(r.Context(), r.PathValue("id")); err != nil {
		mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestTrackerDirect(w http.ResponseWriter, r *http.Request) {
	var req model.TrackerConnection
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if strings.TrimSpace(req.OAuthToken) == "" || strings.TrimSpace(req.OrgID) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "нужны OAuth-токен и ID организации"})
		return
	}
	s.writeTrackerPing(w, r, req)
}

func (s *Server) handleTestTrackerSaved(w http.ResponseWriter, r *http.Request) {
	conn, err := s.store.GetTrackerConnection(r.Context(), r.PathValue("id"), true)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	s.writeTrackerPing(w, r, conn)
}

func (s *Server) writeTrackerPing(w http.ResponseWriter, r *http.Request, conn model.TrackerConnection) {
	name, queues, err := tracker.NewClient(conn).Ping(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": name, "queues": queues})
}

func (s *Server) handleCreateTrackerIssue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConnectionID string `json:"connection_id"`
		Queue        string `json:"queue"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
	}

	inc, err := s.store.GetIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		mapStoreError(w, err)
		return
	}

	var conn model.TrackerConnection
	if id := strings.TrimSpace(req.ConnectionID); id != "" {
		conn, err = s.store.GetTrackerConnection(r.Context(), id, true)
	} else {
		conn, err = s.store.LatestTrackerConnection(r.Context(), true)
	}
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "Сначала сохраните подключение Яндекс Трекера на вкладке «Подключения»")
		return
	}
	if err != nil {
		mapStoreError(w, err)
		return
	}
	if strings.TrimSpace(conn.OAuthToken) == "" {
		writeError(w, http.StatusBadRequest, "У подключения Трекера нет OAuth-токена")
		return
	}
	queue := strings.TrimSpace(req.Queue)
	if queue == "" {
		queue = conn.Queue
	}
	if queue == "" {
		writeError(w, http.StatusBadRequest, "Укажите ключ очереди Трекера")
		return
	}

	created, err := tracker.NewClient(conn).CreateIssue(
		r.Context(),
		queue,
		tracker.Summary(inc),
		tracker.Description(inc),
		conn.IssueType,
		tracker.PriorityKey(inc.Severity),
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	updated, err := s.store.SetIncidentTrackerLink(r.Context(), inc.ID, created.Key, created.URL)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func validateTracker(c model.TrackerConnection, tokenRequired bool) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(c.OrgID) == "" {
		return errors.New("org_id is required")
	}
	if strings.TrimSpace(c.Queue) == "" {
		return errors.New("queue is required")
	}
	if tokenRequired && strings.TrimSpace(c.OAuthToken) == "" {
		return errors.New("oauth_token is required")
	}
	return nil
}
