package httpapi

import "net/http"

func (s *server) modelRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		s.result(w, r, s.app.ModelList(), nil)
	})
	for _, action := range []string{"download", "redownload"} {
		mux.HandleFunc("POST /api/models/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			id, err := s.app.DownloadModel(r.Context(), r.PathValue("id"), action == "redownload")
			s.result(w, r, map[string]string{"taskId": id}, err)
		})
	}
	mux.HandleFunc("PUT /api/models/{id}/use", func(w http.ResponseWriter, r *http.Request) {
		prev, err := s.app.UseModel(r.Context(), r.PathValue("id"))
		s.result(w, r, map[string]*string{"previous": prev}, err)
	})
}
