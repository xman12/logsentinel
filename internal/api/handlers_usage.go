package api

import (
	"net/http"
	"strconv"
	"time"

	"logsentinel/internal/model"
)

func (s *Server) handleLLMUsageStats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := model.LLMUsageFilter{
		ProjectID: q.Get("project_id"),
	}
	if v := q.Get("limit"); v != "" {
		filter.Limit, _ = strconv.Atoi(v)
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.From = t.UTC()
		} else if t, err := time.Parse("2006-01-02", v); err == nil {
			filter.From = t.UTC()
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.To = t.UTC()
		} else if t, err := time.Parse("2006-01-02", v); err == nil {
			// Inclusive end-of-day for date-only input.
			filter.To = t.UTC().Add(24*time.Hour - time.Nanosecond)
		}
	}
	if days := q.Get("days"); days != "" && filter.From.IsZero() {
		if n, err := strconv.Atoi(days); err == nil && n > 0 {
			if n > 365 {
				n = 365
			}
			filter.To = time.Now().UTC()
			filter.From = filter.To.Add(-time.Duration(n) * 24 * time.Hour)
		}
	}

	stats, err := s.store.GetLLMUsageStats(r.Context(), filter)
	if err != nil {
		mapStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
