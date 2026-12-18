package api

import "net/http"

func (s *Server) handleCursorStatus(w http.ResponseWriter, r *http.Request) {
	if s.cursor == nil {
		writeError(w, http.StatusServiceUnavailable, "Cursor CLI не настроен")
		return
	}
	writeJSON(w, http.StatusOK, s.cursor.Status(r.Context()))
}

func (s *Server) handleCursorLogin(w http.ResponseWriter, r *http.Request) {
	if s.cursor == nil {
		writeError(w, http.StatusServiceUnavailable, "Cursor CLI не настроен")
		return
	}
	st, err := s.cursor.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCursorLogout(w http.ResponseWriter, r *http.Request) {
	if s.cursor == nil {
		writeError(w, http.StatusServiceUnavailable, "Cursor CLI не настроен")
		return
	}
	writeJSON(w, http.StatusOK, s.cursor.Logout(r.Context()))
}

func (s *Server) writeCursorTest(w http.ResponseWriter, r *http.Request) {
	if s.cursor == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Cursor CLI не настроен"})
		return
	}
	st := s.cursor.Status(r.Context())
	if st.LoggedIn {
		reply := st.Detail
		if reply == "" {
			reply = "Вход выполнен"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reply": reply})
		return
	}
	msg := st.Error
	if msg == "" {
		msg = "Сначала войдите через Cursor"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
}
