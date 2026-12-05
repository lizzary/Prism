package httpapi

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"prism/internal/exporting"
	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/ingest"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/search"
	"prism/internal/stats"
)

// Resources live for one open gallery. Each HTTP request leases the bundle
// until its response completes, independently of the shorter database gate.
type Resources struct {
	Snapshots *Backups
	Stats     *stats.Service
	Session   *library.Session
	Gallery   *gallery.Service
	Media     *media.Service
	Ingest    *ingest.Service
	Index     *indexing.Service
	Reminders *indexing.Reminders
	Search    *search.Service
	Jobs      *exporting.Jobs
	Lifetime  context.Context
}
type resourceKey struct{}
type bodyKey struct{}
type unlockKey struct{}

func (s *server) serveResources(w http.ResponseWriter, r *http.Request, mux *http.ServeMux) {
	res, release, err := s.app.Resources(r.Context())
	if err != nil {
		s.failure(w, err)
		return
	}
	defer release()
	ctx, cancel := context.WithCancel(context.WithValue(r.Context(), resourceKey{}, res))
	defer cancel()
	controller := http.NewResponseController(w)
	done := make(chan struct{})
	stop := context.AfterFunc(res.Lifetime, func() {
		defer close(done)
		cancel()
		_ = controller.SetReadDeadline(time.Now())
		_ = controller.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	mux.ServeHTTP(w, r.WithContext(ctx))
}

// serveResources leases this bundle before dispatching any business route.
func requestResources(r *http.Request) *Resources {
	return r.Context().Value(resourceKey{}).(*Resources)
}
func (s *server) withGallery(mux *http.ServeMux, pattern string, fn func(http.ResponseWriter, *http.Request, *gallery.Service)) {
	s.withSession(mux, pattern, func(w http.ResponseWriter, r *http.Request, res *Resources) {
		fn(w, r, res.Gallery)
	})
}
func (s *server) withSession(mux *http.ServeMux, pattern string, fn func(http.ResponseWriter, *http.Request, *Resources)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
			data, ok := readObject(w, r)
			if !ok {
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, data))
		}
		unlock, err := res.Session.Shared(r.Context())
		if err != nil {
			s.failure(w, err)
			return
		}
		// Release the database gate once the result is built, before a slow
		// client starts reading it. The lease still pins all session resources.
		finish := sync.OnceFunc(unlock)
		defer finish()
		fn(w, r.WithContext(context.WithValue(r.Context(), unlockKey{}, finish)), res)
	})
}
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, ok := readObject(w, r)
	if !ok {
		return false
	}
	if err := json.Unmarshal(data, dst, json.RejectUnknownMembers(true)); err != nil {
		writeError(w, 400, "invalid", err.Error(), "body")
		return false
	}
	return true
}
func (s *server) uploadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/groups/{id}/uploads", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Files []ingest.Entry `json:"files"`
		}
		if !decode(w, r, &body) {
			return
		}
		res := requestResources(r)
		manifest, err := res.Ingest.Upload(r.Context(), r.PathValue("id"), body.Files)
		s.result(w, r, manifest, err)
	})
	mux.HandleFunc("PUT /api/uploads/{taskId}/{slot}", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.PathValue("slot"))
		if err != nil || n < 0 {
			writeError(w, 400, "invalid", "Expected a nonnegative slot number.", "slot")
			return
		}
		res := requestResources(r)
		control := http.NewResponseController(w)
		err = res.Ingest.Receive(r.Context(), r.PathValue("taskId"), n, r.Body, func() { _ = control.SetReadDeadline(time.Now()) })
		s.result(w, r, nil, err)
	})
}
