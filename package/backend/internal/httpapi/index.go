package httpapi

import (
	"net/http"

	"prism/internal/indexing"
)

func (s *server) withIndex(mux *http.ServeMux, pattern string, fn func(http.ResponseWriter, *http.Request, *indexing.Service)) {
	s.withSession(mux, pattern, func(w http.ResponseWriter, r *http.Request, res *Resources) {
		if err := res.Index.Sync(r.Context()); err != nil {
			s.result(w, r, nil, err)
			return
		}
		fn(w, r, res.Index)
	})
}

func (s *server) indexRoutes(mux *http.ServeMux) {
	s.withIndex(mux, "GET /api/index", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		s.result(w, r, idx.Overview(), nil)
	})
	s.withIndex(mux, "GET /api/index/files", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		q := r.URL.Query()
		out, err := idx.Files(q.Get("group"), q.Get("show"), q.Get("kind"), q.Get("state"), q.Get("q"))
		s.result(w, r, out, err)
	})
	s.withIndex(mux, "GET /api/index/waiting", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		out, err := idx.Waiting(r.URL.Query().Get("group"))
		s.result(w, r, out, err)
	})
	s.withIndex(mux, "POST /api/index/needs", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		var in struct {
			IDs []string `json:"ids"`
		}
		if decode(w, r, &in) {
			out, err := idx.Needs(in.IDs)
			s.result(w, r, out, err)
		}
	})
	s.withIndex(mux, "POST /api/index/run", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		var in struct {
			GroupID string `json:"groupId"`
		}
		if decode(w, r, &in) {
			out, err := idx.Run(in.GroupID, "waiting")
			s.result(w, r, out, err)
		}
	})
	s.withIndex(mux, "POST /api/files/reindex", func(w http.ResponseWriter, r *http.Request, idx *indexing.Service) {
		var in struct {
			IDs   []string `json:"ids"`
			Kinds []string `json:"kinds"`
		}
		if decode(w, r, &in) {
			out, err := idx.Reindex(in.IDs, in.Kinds)
			s.result(w, r, out, err)
		}
	})
	s.withSession(mux, "GET /api/index/reminder", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		s.result(w, r, res.Reminders.Current(), nil)
	})
}

func (s *server) dismissReminder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mute bool `json:"mute"`
	}
	if decode(w, r, &in) {
		out, err := s.app.DismissReminder(r.Context(), r.PathValue("id"), in.Mute)
		s.result(w, r, out, err)
	}
}
