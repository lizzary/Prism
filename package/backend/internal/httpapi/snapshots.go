package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"prism/internal/library"
	"prism/internal/platform"
	"prism/internal/snapshots"
	"prism/internal/tasks"
)

// Backups binds HTTP task admission to one gallery's snapshot service.
// Synchronous loads and timeline edits share admission with queued jobs.
type Backups struct {
	*snapshots.Service
	mu   sync.Mutex
	id   string
	done <-chan struct{}
}

func (b *Backups) currentLocked() string {
	select {
	case <-b.done:
		b.id = ""
		b.done = nil
	default:
	}
	return b.id
}
func (b *Backups) current() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentLocked()
}
func (b *Backups) claim() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.currentLocked() != "" {
		return library.ErrBusy
	}
	b.id = "busy"
	return nil
}
func (b *Backups) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.id = ""
	b.done = nil
}

func (s *server) backupTask(ctx context.Context, res *Resources, spec tasks.Spec, validate func() error, run tasks.Runner) (any, error) {
	b := res.Snapshots
	if err := b.claim(); err != nil {
		return nil, err
	}
	unlock, err := res.Session.Shared(ctx)
	if err != nil {
		b.release()
		return nil, err
	}
	err = validate()
	unlock()
	if err != nil {
		b.release()
		return nil, err
	}
	spec.Session = res.Session.Path
	h, err := s.tasks.SubmitTracked(spec, func(ctx context.Context, p *tasks.Progress) (any, error) {
		v, err := run(ctx, p)
		var coded interface{ Code() string }
		switch {
		case platform.DiskFull(err):
			return v, tasks.Failure{Code: "diskFull"}
		case errors.As(err, &coded):
			return v, tasks.Failure{Code: coded.Code()}
		default:
			return v, err
		}
	})
	if err != nil {
		b.release()
		return nil, err
	}
	b.mu.Lock()
	b.id = h.ID
	b.done = h.Done
	b.mu.Unlock()
	s.bus.Publish("snapshots", nil)
	go func() { <-h.Done; s.bus.Publish("snapshots", nil) }()
	return map[string]string{"taskId": h.ID}, nil
}

func (s *server) snapshotResult(w http.ResponseWriter, r *http.Request, v any, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, fs.ErrNotExist):
		writeError(w, 404, "notFound", "Snapshot or archive not found.", "")
	case errors.Is(err, snapshots.ErrNothing):
		writeError(w, 409, "nothing", "The selection has no unsaved changes.", "")
	case errors.Is(err, snapshots.ErrGroups):
		writeError(w, 400, "invalid", "Choose at least one group.", "groupIds")
	case errors.Is(err, snapshots.ErrHead):
		writeError(w, 409, "conflict", "The current snapshot is still in use.", "")
	case errors.Is(err, snapshots.ErrLast):
		writeError(w, 409, "confirmLast", "Confirm clearing the snapshot history.", "")
	default:
		s.result(w, r, v, err)
	}
}
func (s *server) snapshotRoutes(mux *http.ServeMux) {
	s.withSession(mux, "GET /api/snapshots", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		v, err := res.Snapshots.Overview(r.Context(), res.Snapshots.current())
		s.snapshotResult(w, r, v, err)
	})
	s.withSession(mux, "GET /api/snapshots/{id}/changes", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		v, err := res.Snapshots.Changes(r.Context(), r.PathValue("id"))
		s.snapshotResult(w, r, v, err)
	})
	mux.HandleFunc("POST /api/snapshots", func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		var in struct {
			Name   string   `json:"name"`
			Groups []string `json:"groupIds"`
		}
		if !decode(w, r, &in) {
			return
		}
		v, err := s.backupTask(r.Context(), res, tasks.Spec{Type: "snapshot", Label: strings.TrimSpace(in.Name)}, func() error { return res.Snapshots.ValidateCreate(r.Context(), in.Groups) }, func(ctx context.Context, p *tasks.Progress) (any, error) {
			return res.Snapshots.Create(ctx, strings.TrimSpace(in.Name), in.Groups, func(i, n int) { p.Report("saving", int64(i), int64(n)) }, p.BeginCommit)
		})
		s.snapshotResult(w, r, v, err)
	})
	mux.HandleFunc("POST /api/snapshots/{id}/load", s.loadSnapshot)
	mux.HandleFunc("DELETE /api/snapshots/{id}", s.editSnapshot)
	mux.HandleFunc("POST /api/snapshots/{id}/restore", s.editSnapshot)
	mux.HandleFunc("POST /api/snapshots/export", func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		var in struct {
			IDs []string `json:"ids"`
			Dir string   `json:"dir"`
		}
		if !decode(w, r, &in) {
			return
		}
		v, err := s.backupTask(r.Context(), res, tasks.Spec{Type: "snapshot-export"}, func() error {
			if len(in.IDs) == 0 || !filepath.IsAbs(in.Dir) {
				return queryInvalid("ids/dir")
			}
			st, err := os.Stat(in.Dir)
			if err != nil {
				return err
			}
			if !st.IsDir() {
				return queryInvalid("dir")
			}
			seen := map[string]bool{}
			return res.Session.Store.Read(r.Context(), func(tx *sql.Tx) error {
				for _, id := range in.IDs {
					if seen[id] {
						return queryInvalid("ids")
					}
					seen[id] = true
					var present int
					if err := tx.QueryRowContext(r.Context(), "SELECT 1 FROM snapshots WHERE id=? AND hidden=0", id).Scan(&present); err != nil {
						return err
					}
				}
				return nil
			})
		}, func(ctx context.Context, p *tasks.Progress) (any, error) {
			return res.Snapshots.Export(ctx, in.IDs, in.Dir, p)
		})
		s.snapshotResult(w, r, v, err)
	})
	s.withSession(mux, "POST /api/snapshots/inspect", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		var in struct {
			Path string `json:"path"`
		}
		if !decode(w, r, &in) {
			return
		}
		v, err := res.Snapshots.Inspect(r.Context(), in.Path)
		s.snapshotResult(w, r, v, err)
	})
	mux.HandleFunc("POST /api/snapshots/import", func(w http.ResponseWriter, r *http.Request) {
		res := requestResources(r)
		var in struct {
			Path string `json:"path"`
		}
		if !decode(w, r, &in) {
			return
		}
		v, err := s.backupTask(r.Context(), res, tasks.Spec{Type: "snapshot-import", Label: filepath.Base(in.Path)}, func() error {
			_, err := res.Snapshots.Inspect(r.Context(), in.Path)
			return err
		}, func(ctx context.Context, p *tasks.Progress) (any, error) {
			return res.Snapshots.Import(ctx, in.Path, p)
		})
		s.snapshotResult(w, r, v, err)
	})
}

func (s *server) editSnapshot(w http.ResponseWriter, r *http.Request) {
	res := requestResources(r)
	if err := res.Snapshots.claim(); err != nil {
		s.failure(w, err)
		return
	}
	defer func() { res.Snapshots.release(); s.bus.Publish("snapshots", nil) }()
	unlock, err := res.Session.Exclusive(r.Context())
	if err != nil {
		s.failure(w, err)
		return
	}
	finish := sync.OnceFunc(unlock)
	defer finish()
	// A failed load may be resumed by the next load or by startup. Its
	// target must stay on the timeline until that marker is cleared.
	var loading bool
	err = res.Session.Store.Read(r.Context(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM library_state WHERE key='snapshot.loading' AND value NOT IN ('','null'))").Scan(&loading)
	})
	if err != nil {
		s.failure(w, err)
		return
	}
	if loading {
		s.failure(w, library.ErrBusy)
		return
	}
	var v any
	if r.Method == http.MethodDelete {
		var cleared bool
		cleared, err = res.Snapshots.Hide(r.Context(), r.PathValue("id"), r.URL.Query().Get("preserveHistory") != "true")
		v = map[string]bool{"cleared": cleared}
	} else {
		err = res.Snapshots.Unhide(r.Context(), r.PathValue("id"))
	}
	finish()
	s.snapshotResult(w, r, v, err)
}
func (s *server) loadSnapshot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SaveFirst bool `json:"saveFirst"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	res := requestResources(r)
	if err := res.Snapshots.claim(); err != nil {
		s.failure(w, err)
		return
	}
	defer func() { res.Snapshots.release(); s.bus.Publish("snapshots", nil) }()
	s.bus.Publish("snapshotLoading", true)
	defer s.bus.Publish("snapshotLoading", false)
	// The resource lease pins the gallery until completion, even on disconnect.
	ctx := context.WithoutCancel(r.Context())
	id := r.PathValue("id")
	err := res.Session.Store.Read(ctx, func(tx *sql.Tx) error {
		var exists int
		return tx.QueryRowContext(ctx, "SELECT 1 FROM snapshots WHERE id=? AND hidden=0", id).Scan(&exists)
	})
	if err == nil && in.SaveFirst {
		_, err = res.Snapshots.Create(ctx, "", nil, nil)
		if errors.Is(err, snapshots.ErrNothing) {
			err = nil
		}
	}
	if err == nil {
		var resume func()
		resume, err = s.tasks.PauseSession(ctx, res.Session.Path)
		if err == nil {
			defer resume()
			err = res.Snapshots.Load(ctx, id, func(ctx context.Context) error {
				e := errors.Join(res.Gallery.ResetAfterSnapshot(), res.Index.Sync(ctx))
				s.bus.Publish("reset", nil)
				s.bus.Publish("activity", nil)
				return e
			})
		}
	}
	s.snapshotResult(w, r, nil, err)
}
