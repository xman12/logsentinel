package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"logsentinel/internal/model"
	"logsentinel/internal/storage"
	"logsentinel/internal/worker"
)

func newSession() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func privateHandler(next http.Handler, host, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("ls_session")
		origin := r.Header.Get("Origin")
		if err != nil || r.Host != host || (origin != "" && origin != "http://"+host) || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
			http.Error(w, "Forbidden", 403)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// The parent owns stdin. Losing the parent must also stop the scanner.
func desktopSession(ctx context.Context, stop context.CancelFunc, in io.Reader, out io.Writer, host, token string, db *storage.Store, s *worker.Scheduler, events desktopEvents) {
	defer stop()
	enc := json.NewEncoder(out)
	if enc.Encode(map[string]string{"host": host, "token": token}) != nil {
		return
	}
	commands := make(chan string)
	go func() {
		defer close(commands)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			select {
			case commands <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		state, err := db.DesktopStatus(ctx)
		if err == nil && enc.Encode(state) != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case event := <-events:
			if enc.Encode(event) != nil {
				return
			}
		case cmd, ok := <-commands:
			if !ok {
				return
			}
			s.Command(ctx, cmd)
		}
	}
}

type desktopEvents chan storage.DesktopIncident

func (events desktopEvents) NotifyIncident(ctx context.Context, p model.Project, i model.Incident) error {
	if i.NeedsAction && (i.Severity == "critical" || i.Severity == "high") {
		select {
		case events <- storage.DesktopIncident{ID: i.ID, Project: p.Name, Severity: string(i.Severity)}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
