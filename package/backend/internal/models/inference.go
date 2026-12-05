package models

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"prism/internal/engine"
)

type inferenceDriver interface {
	Prepare(image.Image) ([]float32, error)
	Images(context.Context, [][]float32) ([]Result, error)
	Text(context.Context, string) ([]float32, error)
	BatchSize() int
	Close() error
}

type modelSlot struct {
	sync.Mutex
	view     atomic.Pointer[loadedView]
	loaded   *Session
	users    int
	drained  chan struct{}
	stopping int
}

// Session is borrowed for the duration of a WithModel callback. Prepare runs in
// the caller's work unit. Images and Text share a serialized inference worker.
type Session struct {
	id     string
	gpu    bool
	driver inferenceDriver
	work   chan inferenceInput
	done   chan struct{}
	timer  *time.Timer
}

type LoadedModel struct {
	Name, Kind, Device string
	LastUsed           time.Time
}

type loadedView struct {
	LoadedModel
	active bool
}

// Loaded takes a snapshot without waiting for native loading or inference.
func (s *Service) Loaded() []LoadedModel {
	out := make([]LoadedModel, 0, len(s.slots))
	for _, kind := range []string{"tagging", "embedding"} {
		if slot := s.slots[kind]; slot != nil {
			if view := slot.view.Load(); view != nil {
				m := view.LoadedModel
				if view.active {
					m.LastUsed = time.Now()
				}
				out = append(out, m)
			}
		}
	}
	return out
}

func (slot *modelSlot) markActive(active bool) {
	updated := *slot.view.Load()
	updated.active = active
	updated.LastUsed = time.Now()
	slot.view.Store(&updated)
}

func (s *Service) WithModel(ctx context.Context, id string, gpu bool, work func(*Session) error) error {
	spec, ok := s.byID[id]
	if !ok {
		return ErrUnknown
	}
	slot := s.slots[spec.Kind]
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		slot.Lock()
		if !s.available(id) || slot.stopping > 0 {
			slot.Unlock()
			return ErrConflict
		}
		current := slot.loaded
		if current == nil || current.id != id || current.gpu != gpu {
			if slot.users > 0 {
				drained := slot.drained
				slot.Unlock()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-drained:
					continue
				}
			}
			if err := s.load(slot, spec, gpu); err != nil {
				slot.Unlock()
				return err
			}
			current = slot.loaded
		}
		if slot.users == 0 {
			slot.drained = make(chan struct{})
			current.timer.Stop()
			slot.markActive(true)
		}
		slot.users++
		slot.Unlock()
		defer func() {
			slot.Lock()
			defer slot.Unlock()
			slot.users--
			if slot.users == 0 {
				close(slot.drained)
				slot.markActive(false)
				current.timer.Reset(s.idle)
			}
		}()
		return work(current)
	}
}
func (s *Service) available(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.readyLocked(id)
}
func (s *Service) load(slot *modelSlot, spec Spec, gpu bool) error {
	slot.unload()
	dir := filepath.Join(s.opts.Directory, spec.ID)
	if !checkManifest(dir, spec) {
		s.mu.Lock()
		s.installed[spec.ID] = false
		s.publishLocked()
		s.invalidateSelectedLocked(spec)
		s.mu.Unlock()
		return ErrConflict
	}
	driver, err := s.open(spec, dir, s.opts.Dependence, gpu, s.opts.Parallelism)
	// Device enumeration is only a name lookup. Remember the provider's actual
	// initialization result per model, and publish a recovery on a later GPU load.
	if gpu && (err == nil || errors.Is(err, engine.ErrGPUUnavailable)) {
		s.mu.Lock()
		failed := err != nil
		if s.gpuFailures[spec.ID] != failed {
			s.gpuFailures[spec.ID] = failed
			s.publishLocked()
		}
		s.mu.Unlock()
	}
	if err != nil {
		return err
	}
	provider := "CPU"
	if gpu {
		provider = "CUDA"
	}
	s.opts.Logger.Info("Loaded model", "id", spec.ID, "provider", provider)
	loaded := &Session{id: spec.ID, gpu: gpu, driver: driver, work: make(chan inferenceInput, max(1, driver.BatchSize())), done: make(chan struct{})}
	slot.loaded = loaded
	slot.view.Store(&loadedView{LoadedModel: LoadedModel{Name: spec.Name, Kind: spec.Kind, Device: provider, LastUsed: time.Now()}})
	go loaded.loop()
	loaded.timer = time.AfterFunc(s.idle, func() {
		slot.Lock()
		defer slot.Unlock()
		if slot.loaded != loaded || slot.users > 0 {
			return
		}
		remaining := s.idle - time.Since(slot.view.Load().LastUsed)
		if remaining > 0 {
			loaded.timer.Reset(remaining)
			return
		}
		slot.unload()
	})
	return nil
}
func (slot *modelSlot) unload() {
	slot.stopping++
	defer func() { slot.stopping-- }()
	for slot.users != 0 {
		drained := slot.drained
		slot.Unlock()
		<-drained
		slot.Lock()
	}
	cur := slot.loaded
	if cur == nil {
		return
	}
	cur.timer.Stop()
	close(cur.work)
	<-cur.done
	cur.driver.Close()
	slot.loaded = nil
	slot.view.Store(nil)
}
func (m *Session) Prepare(img image.Image) ([]float32, error) { return m.driver.Prepare(img) }

type inferenceInput struct {
	ctx      context.Context
	pixels   []float32
	text     *string
	position int
	done     chan<- inferenceResult
}
type inferenceResult struct {
	value    Result
	position int
	err      error
}

func (m *Session) Images(ctx context.Context, pixels [][]float32) ([]Result, error) {
	out := make([]Result, len(pixels))
	done := make(chan inferenceResult, len(pixels))
	submitted := 0
enqueue:
	for i, p := range pixels {
		select {
		case <-ctx.Done():
			break enqueue
		case m.work <- inferenceInput{ctx: ctx, pixels: p, position: i, done: done}:
			submitted++
		}
	}
	// Drain accepted inputs even on error so callers may immediately reuse
	// their pixel buffers when this call returns.
	var firstErr error
	for range submitted {
		result := <-done
		if firstErr == nil {
			firstErr = result.err
		}
		out[result.position] = result.value
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func (m *Session) Text(ctx context.Context, text string) ([]float32, error) {
	done := make(chan inferenceResult, 1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case m.work <- inferenceInput{ctx: ctx, text: &text, done: done}:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-done:
		return result.value.Vector, result.err
	}
}

func (m *Session) loop() {
	defer close(m.done)
	maxBatch := max(1, m.driver.BatchSize())
	var pending *inferenceInput
	for {
		var first inferenceInput
		if pending != nil {
			first = *pending
			pending = nil
		} else {
			next, ok := <-m.work
			if !ok {
				return
			}
			first = next
		}
		if err := first.ctx.Err(); err != nil {
			first.done <- inferenceResult{err: err}
			continue
		}
		if first.text != nil {
			vec, err := invoke(func() ([]float32, error) {
				return m.driver.Text(first.ctx, *first.text)
			})
			first.done <- inferenceResult{value: Result{Vector: vec}, err: err}
			continue
		}
		batch := []inferenceInput{first}
		if maxBatch > 1 {
			timer := time.NewTimer(2 * time.Millisecond)
		gather:
			for len(batch) < maxBatch {
				select {
				case <-timer.C:
					break gather
				case next, ok := <-m.work:
					if !ok {
						break gather
					}
					if next.text != nil {
						pending = &next
						break gather
					}
					if err := next.ctx.Err(); err != nil {
						next.done <- inferenceResult{err: err}
						continue
					}
					batch = append(batch, next)
				}
			}
			timer.Stop()
		}
		m.runBatch(batch)
	}
}

func (m *Session) runBatch(batch []inferenceInput) {
	// One canceled search must not cancel an indexing request in the same batch.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var live atomic.Int32
	live.Store(int32(len(batch)))
	pixels := make([][]float32, len(batch))
	for i, in := range batch {
		stop := context.AfterFunc(in.ctx, func() {
			if live.Add(-1) == 0 {
				cancel()
			}
		})
		defer stop()
		pixels[i] = in.pixels
	}
	values, err := invoke(func() ([]Result, error) {
		return m.driver.Images(ctx, pixels)
	})
	if err == nil && len(values) != len(batch) {
		err = errors.New("inference result count differs from batch size")
	}
	for i, in := range batch {
		reply := inferenceResult{err: err, position: in.position}
		if err == nil {
			reply.value = values[i]
		}
		in.done <- reply
	}
}

// The executor runs outside the scheduler goroutine that handles task panics.
func invoke[T any](run func() (T, error)) (value T, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("model inference panicked: %v", v)
		}
	}()
	return run()
}
