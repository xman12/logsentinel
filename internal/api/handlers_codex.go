package api

import "net/http"

func (s *Server) handleCodexStatus(w http.ResponseWriter, r *http.Request) {
	if s.codex == nil {
		writeError(w, http.StatusServiceUnavailable, "Codex CLI не настроен")
		return
	}
	writeJSON(w, http.StatusOK, s.codex.Status(r.Context()))
}

func (s *Server) handleCodexLogin(w http.ResponseWriter, r *http.Request) {
	if s.codex == nil {
		writeError(w, http.StatusServiceUnavailable, "Codex CLI не настроен")
		return
	}
	st, err := s.codex.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCodexLogout(w http.ResponseWriter, r *http.Request) {
	if s.codex == nil {
		writeError(w, http.StatusServiceUnavailable, "Codex CLI не настроен")
		return
	}
	writeJSON(w, http.StatusOK, s.codex.Logout(r.Context()))
}

func (s *Server) writeCodexTest(w http.ResponseWriter, r *http.Request) {
	if s.codex == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Codex CLI не настроен"})
		return
	}
	st := s.codex.Status(r.Context())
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
		msg = "Сначала войдите по ссылке"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
}
