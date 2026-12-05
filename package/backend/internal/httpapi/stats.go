package httpapi

import (
	"net/http"
	"prism/internal/stats"
	"strconv"
	"time"
)

func scopeQuery(r *http.Request) stats.ScopeQuery {
	q := r.URL.Query()
	return stats.ScopeQuery{Group: q.Get("group"), Config: q.Get("config"), Color: q.Get("color")}
}
func (s *server) statsRoutes(mux *http.ServeMux) {
	s.withSession(mux, "GET /api/stats/storage", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		value, err := res.Stats.Storage(r.Context())
		s.result(w, r, value, err)
	})
	s.withSession(mux, "GET /api/stats/scope", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		value, err := res.Stats.Scope(r.Context(), scopeQuery(r))
		s.result(w, r, value, err)
	})
	s.withSession(mux, "GET /api/stats/files", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		q := r.URL.Query()
		limit := 400
		if raw := q.Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				writeError(w, 400, "invalid", "Expected a nonnegative limit.", "limit")
				return
			}
			limit = n
		}
		bucket := q.Get("bucket")
		if bucket != "" && (len(bucket) != 2 || bucket[0] != 'b' || bucket[1] < '0' || bucket[1] > '5') {
			writeError(w, 400, "invalid", "Unknown file size bucket.", "bucket")
			return
		}
		typ := q.Get("type")
		switch typ {
		case "", "png", "jpg", "webp", "gif", "mp4", "webm", "other":
		default:
			writeError(w, 400, "invalid", "Unknown file type.", "type")
			return
		}
		value, err := res.Stats.Files(r.Context(), stats.FileQuery{ScopeQuery: scopeQuery(r), Bucket: bucket, Type: typ, Text: q.Get("q"), Limit: limit})
		s.result(w, r, value, err)
	})
	s.withSession(mux, "GET /api/stats/activity", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		value, err := res.Stats.Activity(r.Context())
		s.result(w, r, value, err)
	})
	s.withSession(mux, "GET /api/stats/days/{day}", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		day := r.PathValue("day")
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			writeError(w, 400, "invalid", "Expected YYYY-MM-DD.", "day")
			return
		}
		value, err := res.Stats.Day(r.Context(), day)
		s.result(w, r, value, err)
	})
	s.withSession(mux, "POST /api/stats/presence", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		var body struct {
			Seconds *float64 `json:"seconds"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Seconds == nil {
			writeError(w, 400, "invalid", "Missing seconds.", "seconds")
			return
		}
		err := res.Stats.Present(r.Context(), *body.Seconds)
		if err == nil && *body.Seconds >= 0.5 {
			s.bus.Publish("activity", nil)
		}
		s.result(w, r, map[string]bool{"ok": true}, err)
	})
}
