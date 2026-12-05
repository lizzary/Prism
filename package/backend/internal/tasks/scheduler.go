package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
	"golang.org/x/sync/semaphore"

	"prism/internal/events"
)

var (
	ErrNotFound      = errors.New("task not found")
	ErrConflict      = errors.New("task has already ended")
	ErrSessionPaused = errors.New("gallery tasks are paused for snapshot loading")
)

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Failure struct {
	Code   string `json:"code"`
	URL    string `json:"url,omitempty"`
	Status int    `json:"status,omitzero"`
}

func (e Failure) Error() string { return e.Code }

type Task struct {
	session, initiator string
	ID                 string     `json:"id"`
	Type               string     `json:"type"`
	State              string     `json:"state"`
	Stage              string     `json:"stage"`
	Processed          int64      `json:"processed"`
	Total              int64      `json:"total"`
	Unit               string     `json:"unit"`
	Kinds              []string   `json:"kinds"`
	Origin             *string    `json:"origin"`
	Label              *string    `json:"label"`
	Group              *Group     `json:"group"`
	Groups             []Group    `json:"groups"`
	Queue              *int       `json:"queue"`
	Result             any        `json:"result"`
	Error              *Failure   `json:"error"`
	CreatedAt          time.Time  `json:"createdAt"`
	StartedAt          *time.Time `json:"startedAt"`
	FinishedAt         *time.Time `json:"finishedAt"`
}

type Spec struct {
	Type, Stage, Unit, Origin, Label string
	Session, Initiator               string
	Total                            int64
	Kinds                            []string
	Group                            *Group
	Groups                           []Group
}

// Runner joins any workers it starts before returning. Its result summarizes
// completed work even when canceled. A typed Failure supplies a public code.
type Runner func(context.Context, *Progress) (any, error)

var taskTypes = map[string]struct{ lane, stage string }{
	"upload":          {"ingest", "uploading"},
	"import":          {"ingest", "preparing"},
	"index":           {"index", "preparing"},
	"reindex":         {"index", "preparing"},
	"export":          {"transfer", "preparing"},
	"download":        {"transfer", "packing"},
	"model-download":  {"model", "connecting"},
	"gpu-check":       {"gpu", "preparing"},
	"gpu-install":     {"gpu", "preparing"},
	"gpu-redownload":  {"gpu", "preparing"},
	"gpu-remove":      {"gpu", "preparing"},
	"snapshot":        {"backup", "scanning"},
	"snapshot-import": {"backup", "reading"},
	"snapshot-export": {"backup", "packing"},
}

type job struct {
	task       Task
	committing bool
	lane       string
	run        Runner
	ctx        context.Context
	cancel     context.CancelCauseFunc
	done       chan struct{}
}

type Scheduler struct {
	mu            sync.Mutex
	slots         *semaphore.Weighted
	parallelism   int
	bus           *events.Bus
	log           *slog.Logger
	active        []*job // creation order
	history       []Task // newest completion first
	closed        bool
	paused        map[string]bool
	lastPush      time.Time
	progressTimer *time.Timer
	dirty         bool
}

func Parallelism(configured int) int {
	if configured == 0 {
		return max(2, min(8, runtime.NumCPU()/2))
	}
	return max(1, min(32, configured))
}

func New(parallelism int, bus *events.Bus, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.Default()
	}
	parallelism = Parallelism(parallelism)
	s := &Scheduler{slots: semaphore.NewWeighted(int64(parallelism)), parallelism: parallelism, bus: bus, log: log.With("module", "tasks")}
	s.publish()
	return s
}

func (s *Scheduler) Parallelism() int { return s.parallelism }

// Unit acquires one FIFO work slot for the duration of the current unit.
// The callback finishes that unit even when cancellation arrives midway.
func (s *Scheduler) Unit(ctx context.Context, work func() error) error {
	if err := s.slots.Acquire(ctx, 1); err != nil {
		return err
	}
	defer s.slots.Release(1)
	if err := ctx.Err(); err != nil {
		return err
	}
	return work()
}

func (s *Scheduler) Submit(spec Spec, run Runner) (string, error) {
	handle, err := s.SubmitTracked(spec, run)
	return handle.ID, err
}

// Handle follows the job even while it is queued. Upload receivers use the
// context to stop reading request bodies when the task ends.
type Handle struct {
	ID      string
	Context context.Context
	Done    <-chan struct{}
}

func (s *Scheduler) SubmitTracked(spec Spec, run Runner) (Handle, error) {
	kind, ok := taskTypes[spec.Type]
	if !ok || run == nil {
		return Handle{}, fmt.Errorf("invalid task type or runner: %q", spec.Type)
	}
	if spec.Unit == "" {
		spec.Unit = "files"
		if spec.Type == "model-download" {
			spec.Unit = "bytes"
		}
	}
	if (spec.Unit != "files" && spec.Unit != "bytes") || spec.Total < 0 {
		return Handle{}, errors.New("invalid task progress units or total")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Handle{}, errors.New("task scheduler is shutting down")
	}
	if s.paused[spec.Session] && spec.Type != "model-download" {
		return Handle{}, ErrSessionPaused
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	if spec.Stage == "" {
		spec.Stage = kind.stage
	}
	j := &job{
		lane: kind.lane,
		run:  run, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		task: Task{
			session: spec.Session, initiator: spec.Initiator,
			ID: "t_" + strings.ToLower(ulid.Make().String()), Type: spec.Type, State: "queued", Stage: spec.Stage,
			Unit: spec.Unit, Total: spec.Total, Kinds: slices.Clone(spec.Kinds),
			Groups: slices.Clone(spec.Groups), CreatedAt: time.Now(),
		},
	}
	if spec.Origin != "" {
		j.task.Origin = &spec.Origin
	}
	if spec.Label != "" {
		j.task.Label = &spec.Label
	}
	if spec.Group != nil {
		g := *spec.Group
		j.task.Group = &g
	}
	s.active = append(s.active, j)
	s.startNext(kind.lane)
	s.publish()
	return Handle{j.task.ID, ctx, j.done}, nil
}

// startNext is called under mu. A running job is always the first in its lane.
func (s *Scheduler) startNext(lane string) {
	for _, j := range s.active {
		if j.lane != lane {
			continue
		}
		if j.task.State == "queued" {
			now := time.Now()
			j.task.StartedAt = &now
			j.task.State = "running"
			go s.execute(j)
		}
		return
	}
}

func (s *Scheduler) execute(j *job) {
	s.log.Info("Task started", "task", j.task.ID, "type", j.task.Type, "lane", j.lane)
	var result any
	var err error
	defer func() {
		panicked := recover()
		if panicked != nil {
			s.log.Error("task panicked", "task", j.task.ID, "panic", fmt.Sprint(panicked), "stack", string(debug.Stack()))
			err = Failure{Code: "internal"}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		j.task.Result = result
		var external Failure
		switch {
		case errors.As(context.Cause(j.ctx), &external):
			j.task.State, j.task.Error = "failed", &external
		case panicked == nil && j.ctx.Err() != nil:
			j.task.State = "canceled"
		case err != nil:
			j.task.State = "failed"
			code := Failure{Code: "internal"}
			var failure *Failure
			if errors.As(err, &failure) {
				code = *failure
			} else {
				errors.As(err, &code)
			}
			j.task.Error = &code
			if panicked == nil {
				s.log.Error("task failed", "task", j.task.ID, "error", err)
			}
		default:
			j.task.State = "done"
		}
		s.archive(j)
		s.startNext(j.lane)
		s.publish()
	}()
	result, err = j.run(j.ctx, &Progress{s, j})
}

type Progress struct {
	s *Scheduler
	j *job
}

// ID identifies artifacts produced by this task, including downloadable archives.
func (p *Progress) ID() string { return p.j.task.ID }

// BeginCommit marks the point where an atomic installation can no longer be
// canceled. A cancellation that already won the race stops the commit.
func (p *Progress) BeginCommit() error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if err := p.j.ctx.Err(); err != nil {
		return err
	}
	p.j.committing = true
	return nil
}

// SetGroups attaches the affected groups once a background plan is available.
func (p *Progress) SetGroups(groups []Group) {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	t := &p.j.task
	t.Groups = slices.Clone(groups)
	t.Group = nil
	if len(t.Groups) == 1 {
		t.Group = &t.Groups[0]
	}
}

// Report replaces progress counters with an absolute snapshot. Multiple
// workers should aggregate their counters before reporting them.
func (p *Progress) Report(stage string, processed, total int64) {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	t := &p.j.task
	if t.State != "running" {
		return
	}
	changedStage := stage != t.Stage
	t.Stage, t.Processed, t.Total = stage, processed, total
	if changedStage {
		p.s.publish()
		return
	}
	p.s.dirty = true
	p.s.flushProgress()
}

func (s *Scheduler) flushProgress() {
	if !s.dirty {
		return
	}
	delay := 500*time.Millisecond - time.Since(s.lastPush)
	if delay <= 0 {
		s.publish()
		return
	}
	if s.progressTimer == nil {
		s.progressTimer = time.AfterFunc(delay, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.progressTimer = nil
			s.flushProgress()
		})
	}
}

// publish, snapshot, archive and cancelJob are called with mu held.
func (s *Scheduler) publish() {
	s.dirty = false
	s.lastPush = time.Now()
	s.bus.Publish("tasks", s.snapshot())
}
func (s *Scheduler) snapshot() []Task {
	out := make([]Task, 0, len(s.active)+len(s.history))
	for _, j := range s.active {
		if j.task.State == "running" {
			out = append(out, j.task)
		}
	}
	queue := make(map[string]int)
	for _, j := range s.active {
		if j.task.State == "queued" {
			t := j.task
			queue[j.lane]++
			position := queue[j.lane]
			t.Queue = &position
			out = append(out, t)
		}
	}
	return append(out, s.history...)
}

// Snapshot values and their nested metadata are read-only.
func (s *Scheduler) Snapshot() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot()
}

func (s *Scheduler) archive(j *job) {
	now := time.Now()
	j.task.FinishedAt = &now
	s.log.Info("Task finished", "task", j.task.ID, "type", j.task.Type, "state", j.task.State)
	j.cancel(nil)
	close(j.done)
	i := slices.Index(s.active, j)
	s.active = slices.Delete(s.active, i, i+1)
	if len(s.history) == 200 {
		s.history = s.history[:199]
	}
	s.history = slices.Insert(s.history, 0, j.task)
}

func (s *Scheduler) cancelJob(j *job) error {
	if j.committing {
		return ErrConflict
	}
	j.cancel(nil)
	if j.task.State == "queued" {
		j.task.State = "canceled"
		s.archive(j)
	}
	return nil
}

// Fail stops a task whose input has failed, including a queued upload.
func (s *Scheduler) Fail(id string, failure Failure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.active {
		if j.task.ID != id || j.ctx.Err() != nil || j.committing {
			continue
		}
		j.cancel(failure)
		if j.task.State == "queued" {
			j.task.State, j.task.Error = "failed", &failure
			s.archive(j)
		}
		s.publish()
		return
	}
}

func (s *Scheduler) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.active {
		if j.task.ID == id {
			if err := s.cancelJob(j); err != nil {
				return err
			}
			s.publish()
			return nil
		}
	}
	for _, t := range s.history {
		if t.ID == id {
			return ErrConflict
		}
	}
	return ErrNotFound
}

func (s *Scheduler) ClearHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = nil
	s.publish()
}

func (s *Scheduler) CancelSession(ctx context.Context, session string) error {
	return s.stop(ctx, session, false)
}

// PauseSession drains existing work and closes admission until the caller
// releases the gallery. A model download belongs to the installation.
func (s *Scheduler) PauseSession(ctx context.Context, session string) (func(), error) {
	s.mu.Lock()
	if s.paused[session] {
		s.mu.Unlock()
		return nil, ErrSessionPaused
	}
	if s.paused == nil {
		s.paused = map[string]bool{}
	}
	s.paused[session] = true
	s.mu.Unlock()
	resume := func() { s.mu.Lock(); delete(s.paused, session); s.mu.Unlock() }
	if err := s.CancelSession(ctx, session); err != nil {
		resume()
		return nil, err
	}
	return resume, nil
}

func (s *Scheduler) Shutdown(ctx context.Context) error {
	return s.stop(ctx, "", true)
}

func (s *Scheduler) stop(ctx context.Context, session string, all bool) error {
	s.mu.Lock()
	if all {
		s.closed = true
	}
	var wait []<-chan struct{}
	for _, j := range slices.Clone(s.active) {
		if !all && (j.task.session != session || j.task.Type == "model-download") {
			continue
		}
		s.cancelJob(j)
		wait = append(wait, j.done)
	}
	s.publish()
	s.mu.Unlock()
	for _, done := range wait {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Owned returns a retained task only to the gallery and key that submitted it.
func (s *Scheduler) Owned(id, session, initiator string) (Task, bool) {
	if initiator != "" {
		for _, t := range s.Snapshot() {
			if t.ID == id && t.session == session && t.initiator == initiator {
				return t, true
			}
		}
	}
	return Task{}, false
}
