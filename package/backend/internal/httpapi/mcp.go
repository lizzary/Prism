package httpapi

import (
	"errors"
	"net/http"
	"prism/internal/access"
	"prism/internal/mcpserver"
	"strings"
)

func (s *server) mcpHandler() http.Handler {
	endpoint := mcpserver.New(s.log)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		unlock, err := res.Session.Shared(r.Context())
		if err != nil {
			s.failure(w, err)
			return
		}

		scheme, secret, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
			secret = ""
		}
		key, err := access.Authenticate(r.Context(), res.Session.Store, secret)
		unlock()
		if err != nil {
			if errors.Is(err, access.ErrUnauthorized) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="Prism"`)
			}
			s.failure(w, err)
			return
		}
		if key.UsageUpdated {
			s.bus.Publish("mcp", nil)
		}
		info, _ := s.app.Info().(map[string]any)
		version, _ := info["version"].(string)
		endpoint.Serve(w, r, mcpserver.Services{Session: res.Session, Gallery: res.Gallery, Media: res.Media, Index: res.Index, Search: res.Search, Tasks: s.tasks, Ingest: res.Ingest}, key, secret, version, s.app.MCPEnabled)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.app.MCPEnabled() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.serveResources(w, r, mux)
	})
}
