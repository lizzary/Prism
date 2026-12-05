// Package models manages installation and shared inference for Prism's model catalog.
package models

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"prism/internal/events"
	"prism/internal/platform"
	"prism/internal/tasks"
)

var (
	ErrUnknown  = errors.New("unknown model")
	ErrConflict = errors.New("model is unavailable for this operation")
)

type Options struct {
	Directory, Dependence string
	Sources               map[string]string
	Parallelism           int
	Scheduler             *tasks.Scheduler
	Bus                   *events.Bus
	Logger                *slog.Logger
	// Downloaded persists auto-selection for the gallery open at completion.
	Downloaded func(id, kind string) error
}

type Progress struct {
	Stage     string `json:"stage"`
	Processed int64  `json:"processed"`
	Total     int64  `json:"total"`
	Queued    bool   `json:"queued"`
}

type Model struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	State    string    `json:"state"`
	InUse    bool      `json:"inUse"`
	Progress *Progress `json:"progress"`
	TaskID   *string   `json:"taskId"`
	Reason   string    `json:"reason,omitempty"`
}

type GPU struct {
	Name string `json:"name"`
}
type List struct {
	List []Model `json:"list"`
	GPU  *GPU    `json:"gpu"`
}

type downloading struct {
	taskID    string
	progress  Progress
	installed bool
}

type Service struct {
	gpuAccess *semaphore.Weighted
	opts      Options
	catalog   []Spec
	byID      map[string]Spec
	slots     map[string]*modelSlot
	client    *http.Client
	idle      time.Duration
	open      func(Spec, string, string, bool, int) (inferenceDriver, error)

	mu           sync.Mutex
	installed    map[string]bool
	deleting     map[string]bool
	jobs         map[string]*downloading
	selection    map[string]string
	gpuFailures  map[string]bool
	gpuName      string
	lastPublish  time.Time
	publishTimer *time.Timer
	closed       bool
}

func New(opts Options) *Service { return newService(opts, Catalog()) }

func newService(opts Options, catalog []Spec) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	opts.Logger = opts.Logger.With("module", "models")
	s := &Service{
		gpuAccess: semaphore.NewWeighted(allGPUAccess),
		opts:      opts, catalog: catalog, byID: map[string]Spec{}, installed: map[string]bool{},
		jobs: map[string]*downloading{}, deleting: map[string]bool{}, selection: map[string]string{}, slots: map[string]*modelSlot{},
		gpuFailures: map[string]bool{}, client: http.DefaultClient, idle: 5 * time.Minute,
		open: func(spec Spec, dir, dep string, gpu bool, p int) (inferenceDriver, error) {
			return OpenDriver(spec, dir, dep, gpu, p)
		},
	}
	for _, spec := range catalog {
		s.byID[spec.ID] = spec
		s.installed[spec.ID] = opts.Sources[spec.ID] != "" && checkManifest(filepath.Join(opts.Directory, spec.ID), spec)
		s.slots[spec.Kind] = &modelSlot{}
	}
	s.publishLocked()
	return s
}

func (s *Service) Kind(id string) (string, bool) {
	spec, ok := s.byID[id]
	return spec.Kind, ok
}

func (s *Service) Ready(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readyLocked(id)
}
func (s *Service) readyLocked(id string) bool {
	job := s.jobs[id]
	return s.installed[id] && !s.deleting[id] && (job == nil || job.installed)
}
func (s *Service) SetSelection(tagging, embedding string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selection["tagging"], s.selection["embedding"] = tagging, embedding
	s.publishLocked()
}
func (s *Service) SetGPUName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gpuName = name
	s.publishLocked()
}

func (s *Service) List() List {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Service) snapshotLocked() List {
	list := List{List: make([]Model, 0, len(s.catalog))}
	if s.gpuName != "" {
		list.GPU = &GPU{Name: s.gpuName}
	}
	for _, spec := range s.catalog {
		m := Model{ID: spec.ID, Kind: spec.Kind, Name: spec.Name, Size: spec.Size(), State: "missing"}
		switch job := s.jobs[spec.ID]; {
		case job != nil && !job.installed:
			prog, taskID := job.progress, job.taskID
			m.Progress, m.TaskID, m.State = &prog, &taskID, "downloading"
		case s.readyLocked(spec.ID):
			m.State, m.InUse = "ready", s.selection[spec.Kind] == spec.ID
			if s.gpuFailures[spec.ID] {
				m.Reason = "gpuUnavailable"
			}
		case s.opts.Sources[spec.ID] == "":
			m.Reason = "noSource"
		}
		list.List = append(list.List, m)
	}
	return list
}

func (s *Service) publishLocked() {
	if s.publishTimer != nil {
		s.publishTimer.Stop()
		s.publishTimer = nil
	}
	if !s.closed {
		s.lastPublish = time.Now()
		s.opts.Bus.Publish("models", s.snapshotLocked())
	}
}

func (s *Service) report(job *downloading, p *tasks.Progress, stage string, processed int64) {
	p.Report(stage, processed, job.progress.Total)
	s.mu.Lock()
	defer s.mu.Unlock()
	immediate := job.progress.Queued || job.progress.Stage != stage
	job.progress.Stage, job.progress.Queued, job.progress.Processed = stage, false, processed
	delay := 500*time.Millisecond - time.Since(s.lastPublish)
	if immediate || delay <= 0 {
		s.publishLocked()
		return
	}
	if s.publishTimer == nil && !s.closed {
		s.publishTimer = time.AfterFunc(delay, func() { s.mu.Lock(); defer s.mu.Unlock(); s.publishLocked() })
	}
}

func (s *Service) Download(id string, redownload bool) (string, error) {
	spec, ok := s.byID[id]
	if !ok {
		return "", ErrUnknown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.deleting[id] || s.jobs[id] != nil || (!redownload && s.installed[id]) {
		return "", ErrConflict
	}
	job := &downloading{progress: Progress{Stage: "connecting", Queued: true, Total: spec.Size()}}
	s.jobs[id] = job
	h, err := s.opts.Scheduler.SubmitTracked(tasks.Spec{Type: "model-download", Label: spec.Name, Total: spec.Size()}, func(ctx context.Context, p *tasks.Progress) (any, error) {
		defer s.finish(id, job)
		s.report(job, p, "connecting", 0)
		source := s.opts.Sources[id]
		if source == "" {
			return nil, tasks.Failure{Code: "noSource"}
		}
		if err := s.install(ctx, spec, source, redownload, job, p); err != nil {
			if platform.DiskFull(err) {
				return nil, tasks.Failure{Code: "diskFull"}
			}
			return nil, err
		}
		s.mu.Lock()
		s.installed[id], job.installed = true, true
		s.publishLocked()
		s.invalidateSelectedLocked(spec)
		s.mu.Unlock()
		if s.opts.Downloaded != nil {
			if err := s.opts.Downloaded(id, spec.Kind); err != nil {
				return nil, err
			}
		}
		return map[string]int64{"bytes": spec.Size()}, nil
	})
	if err != nil {
		delete(s.jobs, id)
		return "", err
	}
	job.taskID = h.ID
	if s.opts.Sources[id] == "" {
		s.opts.Scheduler.Fail(h.ID, tasks.Failure{Code: "noSource"})
	}
	s.publishLocked()
	if s.installed[id] {
		s.invalidateSelectedLocked(spec)
	}
	// The scheduler does not invoke the runner for a canceled queued task.
	go func() { <-h.Done; s.finish(id, job) }()
	return h.ID, nil
}

func (s *Service) finish(id string, job *downloading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs[id] == job {
		delete(s.jobs, id)
		s.publishLocked()
		if s.installed[id] && !job.installed {
			s.invalidateSelectedLocked(s.byID[id])
		}
	}
}

func (s *Service) invalidateSelectedLocked(spec Spec) {
	if s.selection[spec.Kind] == spec.ID {
		s.opts.Bus.Emit(events.DomainEvent{Kind: "modelChanged"})
		s.opts.Bus.InvalidateLibrary()
	}
}

func (s *Service) Unload() {
	for _, slot := range s.slots {
		slot.Lock()
		slot.unload()
		slot.Unlock()
	}
}
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	if s.publishTimer != nil {
		s.publishTimer.Stop()
	}
	s.mu.Unlock()
	s.Unload()
}
