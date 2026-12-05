package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/semaphore"

	"prism/internal/config"
	"prism/internal/events"
	"prism/internal/exporting"
	"prism/internal/gallery"
	"prism/internal/httpapi"
	"prism/internal/indexing"
	"prism/internal/ingest"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/models"
	"prism/internal/platform"
	"prism/internal/search"
	"prism/internal/settings"
	"prism/internal/snapshots"
	"prism/internal/stats"
	"prism/internal/store"
	"prism/internal/tasks"
	"prism/internal/tui"
)

type application struct {
	home   string
	logger *slog.Logger
	ctx    context.Context
	// op serializes all configuration/session mutations, including shutdown.
	op              *semaphore.Weighted
	cfg             config.Config
	session         *library.Session
	resources       *httpapi.Resources
	endResources    context.CancelFunc
	maintenanceDone <-chan struct{}
	indexWorkers    sync.WaitGroup
	gpu             atomic.Bool
	requests        sync.WaitGroup
	stopCount       context.CancelFunc
	countDone       chan struct{}
	values          settings.Values
	switching       atomic.Bool
	bus             *events.Bus
	scheduler       *tasks.Scheduler
	models          *models.Service

	mu       sync.RWMutex
	state    tui.Snapshot
	frontend *httpapi.Frontend
	changed  chan struct{}
	quit     chan struct{}
	force    context.CancelFunc
	stopping atomic.Bool
}

func newApp(ctx context.Context, home, version string, force context.CancelFunc) *application {
	return &application{home: home, ctx: ctx, op: semaphore.NewWeighted(1), changed: make(chan struct{}, 1), quit: make(chan struct{}), force: force, bus: events.New(), state: tui.Snapshot{Version: version, Phase: tui.Starting}}
}
func (a *application) notify() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}
func (a *application) update(f func(*tui.Snapshot)) {
	a.mu.Lock()
	f(&a.state)
	a.mu.Unlock()
	a.notify()
}
func (a *application) Changed() <-chan struct{} { return a.changed }
func (a *application) Snapshot() tui.Snapshot {
	a.mu.RLock()
	s, scheduler, frontend, modelService := a.state, a.scheduler, a.frontend, a.models
	a.mu.RUnlock()
	if modelService != nil {
		for _, m := range modelService.Loaded() {
			kind := tui.Tagging
			if m.Kind == "embedding" {
				kind = tui.Embedding
			}
			s.Models = append(s.Models, tui.Model{Name: m.Name, Kind: kind, Device: m.Device, LastUsed: m.LastUsed})
			if m.Device != "CPU" {
				s.GPU.Provider = m.Device
			}
		}
	}
	if frontend != nil {
		s.Web = frontendStatus(frontend)
	}
	if scheduler != nil {
		for _, t := range scheduler.Snapshot() {
			item := tui.Task{ID: t.ID, Type: t.Type, State: t.State, Stage: t.Stage, Done: t.Processed, Total: t.Total, Bytes: t.Unit == "bytes"}
			if t.Label != nil {
				item.Label = *t.Label
			}
			if t.Queue != nil {
				item.Queue = *t.Queue
			}
			if t.Group != nil {
				item.Groups = append(item.Groups, t.Group.Name)
			}
			for _, g := range t.Groups {
				item.Groups = append(item.Groups, g.Name)
			}
			if t.StartedAt != nil {
				item.Started = *t.StartedAt
			}
			if t.FinishedAt != nil {
				item.Finished = *t.FinishedAt
			}
			if t.Error != nil {
				item.Error = t.Error.Code
			}
			s.Tasks = append(s.Tasks, item)
		}
	}
	return s
}
func (a *application) step(phase tui.Phase, step int) {
	a.update(func(s *tui.Snapshot) { s.Phase, s.Step = phase, step })
}
func (a *application) Switching() bool { return a.switching.Load() }
func (a *application) PasswordEnabled() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state.Access.Password
}
func (a *application) OpenBrowser() error {
	a.mu.RLock()
	url := a.state.Access.URL
	a.mu.RUnlock()
	return platform.OpenBrowser(a.ctx, url)
}
func (a *application) Quit() {
	if a.stopping.CompareAndSwap(false, true) {
		close(a.quit)
	} else {
		a.force()
	}
}
func (a *application) SetLAN(on bool) error {
	return a.changeMachine(func(c *config.Config) { c.Server.LAN = on })
}
func (a *application) SetMCP(on bool) error {
	if on {
		return errors.New("MCP service is scheduled for backend stage 7")
	}
	return a.changeMachine(func(c *config.Config) { c.MCP.Enabled = false })
}
func (a *application) ResetPassword() error {
	return a.changeMachine(func(c *config.Config) { c.Security.Password = ""; c.Security.PasswordChangedAt = "" })
}
func (a *application) changeMachine(edit func(*config.Config)) error {
	if !a.op.TryAcquire(1) {
		return errors.New("server is busy")
	}
	defer a.op.Release(1)
	if a.cfg.Library.Path == "" || a.stopping.Load() {
		return errors.New("server is not ready")
	}
	c := a.cfg
	edit(&c)
	if err := config.Save(a.home, c); err != nil {
		return err
	}
	a.cfg = c
	a.update(func(s *tui.Snapshot) { s.Access.LANSaved = c.Server.LAN; s.Access.Password = c.Security.Password != "" })
	return nil
}

type dependencyInfo struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Version   string `json:"version"`
	Detail    string `json:"detail"`
}

func (a *application) Info() any {
	a.mu.RLock()
	s, frontend := a.state, a.frontend
	a.mu.RUnlock()
	if frontend != nil {
		s.Web = frontendStatus(frontend)
	}
	var reason *string
	if s.Library.Problem != nil {
		reason = &s.Library.Problem.Detail
	}
	deps := make([]dependencyInfo, 0, len(s.Deps))
	for _, d := range s.Deps {
		deps = append(deps, dependencyInfo{d.Name, d.State == tui.DepOK, d.Version, d.Detail})
	}
	return map[string]any{"version": s.Version, "library": map[string]any{"path": s.Library.Path, "available": reason == nil, "reason": reason}, "dependencies": deps, "frontend": s.Web.Served}
}
func (a *application) problem(path string, err error) {
	kind := tui.ProblemOther
	switch {
	case errors.Is(err, library.ErrLocked):
		kind = tui.ProblemLocked
	case errors.Is(err, store.ErrIncompatible):
		kind = tui.ProblemIncompatible
	case errors.Is(err, os.ErrPermission):
		kind = tui.ProblemAccess
	}
	a.update(func(s *tui.Snapshot) {
		s.Library = tui.Library{Path: path, Problem: &tui.Problem{Kind: kind, Detail: err.Error()}, Size: -1}
		s.Language = ""
	})
	a.logger.Warn("Gallery unavailable", "module", "library", "path", path, "error", err)
	a.bus.Publish("settings", nil)
	a.bus.Publish("index", nil)
	a.bus.Publish("reminder", nil)
}

type mergedSettings struct {
	settings.Values
	DBPath        string `json:"dbPath"`
	DefaultDBPath string `json:"defaultDbPath"`
}

func (a *application) merged() mergedSettings {
	return mergedSettings{a.values, a.session.Path, filepath.Join(a.home, "data")}
}
func (a *application) publish() {
	value := a.merged()
	a.update(func(s *tui.Snapshot) { s.Language = value.Language; s.GPU.Enabled = value.GPU })
	a.bus.Publish("settings", value)
}

type failure struct {
	code, field string
	cause       error
}

func (e *failure) Error() string { return e.cause.Error() }
func (e *failure) Unwrap() error { return e.cause }
func (e *failure) Code() string  { return e.code }
func (e *failure) Field() string {
	var detail interface{ Field() string }
	if e.field == "" && errors.As(e.cause, &detail) {
		return detail.Field()
	}
	return e.field
}
func switchingError() error { return &failure{"switching", "", errors.New("gallery is switching")} }
func (a *application) lock(ctx context.Context) error {
	if a.Switching() {
		return switchingError()
	}
	if err := a.op.Acquire(ctx, 1); err != nil {
		return err
	}
	if a.stopping.Load() {
		a.op.Release(1)
		return errors.New("server is stopping")
	}
	return nil
}
func (a *application) Settings(ctx context.Context) (any, error) {
	if err := a.lock(ctx); err != nil {
		return nil, err
	}
	defer a.op.Release(1)
	if a.session == nil {
		return nil, &failure{"libraryUnavailable", "", errors.New("gallery unavailable")}
	}
	return a.merged(), nil
}

func (a *application) Resources(ctx context.Context) (*httpapi.Resources, func(), error) {
	if err := a.lock(ctx); err != nil {
		return nil, nil, err
	}
	defer a.op.Release(1)
	if a.resources == nil {
		return nil, nil, &failure{"libraryUnavailable", "", errors.New("gallery unavailable")}
	}
	a.requests.Add(1)
	return a.resources, a.requests.Done, nil
}
func (a *application) attach(ctx context.Context, path string, inherit *settings.Values) error {
	session, err := library.OpenWithRecovery(ctx, path, tasks.Parallelism(a.cfg.Performance.Parallelism), snapshots.Recover)
	if err != nil {
		return err
	}
	values, err := settings.Initialize(ctx, session, inherit)
	if err != nil {
		return errors.Join(err, session.Close(context.WithoutCancel(ctx)))
	}
	g := gallery.New(session, a.bus)
	if err := snapshots.Reconcile(ctx, session); err != nil {
		return errors.Join(err, session.Close(context.WithoutCancel(ctx)))
	}
	if err := stats.Backfill(ctx, session); err != nil {
		return errors.Join(err, session.Close(context.WithoutCancel(ctx)))
	}
	if err := media.Recover(ctx, session.Path, session.Store); err != nil {
		return errors.Join(err, session.Close(context.WithoutCancel(ctx)))
	}
	if err := g.RecoverFiles(ctx); err != nil {
		return errors.Join(err, g.CloseFiles(), session.Close(context.WithoutCancel(ctx)))
	}
	lifetime, cancel := context.WithCancel(a.ctx)
	m := media.New(lifetime, session.Path, filepath.Join(a.home, "dependence"))
	if a.models != nil {
		a.models.SetSelection(selectedID(values.Models.Tagging), selectedID(values.Models.Embedding))
	}
	a.gpu.Store(values.GPU)
	idx, err := indexing.New(ctx, session, g, m, a.models, a.scheduler, a.bus, tasks.Parallelism(a.cfg.Performance.Parallelism), a.gpu.Load)
	if err != nil {
		cancel()
		return errors.Join(err, g.CloseFiles(), session.Close(context.WithoutCancel(ctx)))
	}
	reminders, err := indexing.NewReminders(ctx, session, a.bus, a.scheduler, func(ctx context.Context) (int, error) {
		if err := idx.Sync(ctx); err != nil {
			return 0, err
		}
		return idx.WaitingCount(), nil
	}, func(ctx context.Context) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		run, err := idx.Run("", "auto")
		return run.FileCount, err
	}, a.logger)
	if err != nil {
		cancel()
		idx.Close()
		return errors.Join(err, g.CloseFiles(), session.Close(context.WithoutCancel(ctx)))
	}
	history := snapshots.New(session, g)
	a.resources = &httpapi.Resources{
		Snapshots: &httpapi.Backups{Service: history}, Stats: stats.New(session, m, history.HistorySize),
		Session: session, Gallery: g, Media: m, Lifetime: lifetime,
		Index: idx, Reminders: reminders,
		Ingest: ingest.New(session, g, m, idx, a.scheduler, a.bus, a.logger),
		Search: search.New(session, g, a.models, a.scheduler), Jobs: exporting.NewJobs(session, a.scheduler, g),
	}
	a.endResources = cancel
	a.maintenanceDone = startMediaMaintenance(a.resources, a.scheduler, a.logger)
	a.session, a.values = session, values
	a.startIndexWorkers(a.resources)
	a.update(func(s *tui.Snapshot) { s.Library = tui.Library{Path: session.Path, Size: -1} })
	a.logger.Info("Opened gallery", "module", "library", "path", session.Path)
	return nil
}

func (a *application) describe(ctx context.Context) {
	// Snapshot counts once on open. Stage 2 gallery writes will refresh them.
	session := a.session
	var files, groups int
	if err := counts(ctx, session, &files, &groups); err != nil {
		a.logger.Warn("Counting gallery", "module", "library", "error", err)
	}
	a.update(func(s *tui.Snapshot) { s.Library.Files = files; s.Library.Groups = groups })
	ctx, a.stopCount = context.WithCancel(ctx)
	finished := make(chan struct{})
	a.countDone = finished
	go func() {
		defer close(finished)
		size, err := directorySize(ctx, session.Path)
		if err != nil {
			if ctx.Err() == nil {
				a.logger.Warn("Counting gallery bytes", "module", "library", "error", err)
			}
			return
		}
		a.update(func(s *tui.Snapshot) {
			if s.Library.Path == session.Path {
				s.Library.Size = size
			}
		})
	}()
}
