package httpapi

import (
	"bytes"
	"net/http"
	"time"

	"prism/internal/search"
)

func (s *server) searchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/search/capabilities", func(w http.ResponseWriter, r *http.Request) {
		out, err := requestResources(r).Search.Capabilities(r.Context())
		s.result(w, r, out, err)
	})
	mux.HandleFunc("POST /api/search", func(w http.ResponseWriter, r *http.Request) {
		var in search.Input
		if !decode(w, r, &in) {
			return
		}
		out, err := requestResources(r).Search.Query(r.Context(), in)
		s.result(w, r, out, err)
	})
	mux.HandleFunc("POST /api/search/images", func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		out, err := res.Search.UploadPicture(r.Context(), res.Lifetime, r.Body, r.URL.Query().Get("name"))
		s.result(w, r, out, err)
	})
	mux.HandleFunc("GET /api/search/images/{token}", func(w http.ResponseWriter, r *http.Request) {
		preview, err := requestResources(r).Search.Preview(r.PathValue("token"))
		if err != nil {
			s.failure(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeContent(w, r, "preview.jpg", time.Time{}, bytes.NewReader(preview))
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
