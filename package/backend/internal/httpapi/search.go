package httpapi

import (
	"net/http"

	"prism/internal/search"
)

func (s *server) searchRoutes(mux *http.ServeMux) {
	s.withSession(mux, "GET /api/search/capabilities", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		reason := "noModel"
		for _, m := range s.app.ModelList().List {
			if m.Kind == "embedding" && m.InUse {
				reason = "noIndex"
				break
			}
		}
		unavailable := map[string]any{"available": false, "reason": reason}
		s.result(w, r, map[string]any{"semantic": unavailable, "similar": unavailable}, nil)
	})
	s.withSession(mux, "POST /api/search", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		var in search.Input
		if !decode(w, r, &in) {
			return
		}
		out, err := res.Search.Query(r.Context(), in)
		s.result(w, r, out, err)
	})
	s.withSession(mux, "GET /api/groups/{id}/find", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		out, err := res.Search.Find(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"))
		s.result(w, r, out, err)
	})
	s.withSession(mux, "GET /api/tags", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		out, err := res.Search.TagIndex(r.Context())
		s.result(w, r, out, err)
	})
	s.withSession(mux, "GET /api/tags/{key}/samples", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		n, err := integer(r, "n", 6)
		if err != nil {
			s.result(w, r, nil, err)
			return
		}
		out, err := res.Search.Samples(r.Context(), r.PathValue("key"), n)
		s.result(w, r, out, err)
	})
}
