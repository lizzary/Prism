package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"prism/internal/platform"
	"prism/internal/tasks"
)

type slot struct {
	entry          Entry
	busy, received bool
	path           string
}
type upload struct {
	mu       sync.Mutex
	slots    []slot
	ready    chan int
	gate     chan struct{}
	handle   tasks.Handle
	last     time.Time
	received int
}

func (s *Service) Upload(ctx context.Context, groupID string, entries []Entry) (Manifest, error) {
	m := Manifest{Accepted: []Accepted{}, Skipped: []Rejected{}}
	if len(entries) == 0 {
		return m, inputError{"invalid", "files", "Expected a nonempty file manifest."}
	}
	g, policy, err := s.options(ctx, groupID)
	if err != nil {
		return m, err
	}
	u := &upload{last: time.Now(), gate: make(chan struct{}, 2)}
	for i, e := range entries {
		if strings.TrimSpace(e.Name) == "" || e.Size < 0 || e.Size == math.MaxInt64 {
			return m, inputError{"invalid", fmt.Sprintf("files[%d]", i), "Expected a name and valid file size."}
		}
		if !candidate(e.Name, strings.ToLower(e.Type)) {
			m.Skipped = append(m.Skipped, Rejected{e.Name, "unsupported"})
			continue
		}
		m.Accepted = append(m.Accepted, Accepted{i, e.Name, len(u.slots)})
		u.slots = append(u.slots, slot{entry: e})
	}
	u.ready = make(chan int, len(u.slots))
	total := int64(len(u.slots))
	skipped := m.Skipped
	handle, err := s.scheduler.SubmitTracked(tasks.Spec{Type: "upload", Group: g, Session: s.session.Path, Total: total}, func(ctx context.Context, p *tasks.Progress) (any, error) {
		result := Result{Skipped: len(skipped), SkippedFiles: skipped, Failed: []Rejected{}}
		defer s.batchEnded(groupID, &result)
		err := s.processUpload(ctx, groupID, policy, u, p, &result)
		return result, err
	})
	if err != nil {
		return m, err
	}
	m.TaskID = handle.ID
	u.handle = handle
	s.mu.Lock()
	s.uploads[handle.ID] = u
	s.monitors.Add(1)
	s.mu.Unlock()
	go s.monitor(u)
	return m, nil
}

// Prepare previews concurrently under the scheduler's shared slot limit. The
// consumer commits in receive order, preserving numbering, overwrite and skip.
func (s *Service) processUpload(ctx context.Context, group, policy string, u *upload, p *tasks.Progress, result *Result) error {
	ctx, cancel := context.WithCancel(ctx)
	total := len(u.slots)
	ordered := make(chan chan preparedFile, s.scheduler.Parallelism()-1)
	var workers sync.WaitGroup
	workers.Go(func() {
		defer close(ordered)
		for range total {
			var n int
			select {
			case <-ctx.Done():
				return
			case n = <-u.ready:
			}
			ready := make(chan preparedFile, 1)
			select {
			case ordered <- ready:
			case <-ctx.Done():
				return
			}
			u.mu.Lock()
			item := u.slots[n]
			u.mu.Unlock()
			workers.Go(func() { ready <- s.prepare(ctx, item.path, item.entry) })
		}
	})
	defer func() {
		cancel()
		workers.Wait() // the monitor can now reclaim outstanding slot files
	}()
	var done int64
	for ready := range ordered {
		file := <-ready
		err := s.commit(ctx, group, policy, file, result)
		_ = os.Remove(file.path)
		if err != nil {
			return err
		}
		done++
		p.Report("uploading", done, int64(total))
	}
	return ctx.Err()
}

func (s *Service) monitor(u *upload) {
	defer s.monitors.Done()
	timer := time.NewTimer(s.idle)
	defer timer.Stop()
	for {
		select {
		case <-u.handle.Done:
			s.mu.Lock()
			delete(s.uploads, u.handle.ID)
			s.mu.Unlock()
			u.mu.Lock()
			for _, slot := range u.slots {
				if slot.path != "" {
					_ = os.Remove(slot.path)
				}
			}
			u.mu.Unlock()
			return
		case <-timer.C:
			u.mu.Lock()
			missing := u.received < len(u.slots)
			delay := s.idle - time.Since(u.last)
			if missing && delay <= 0 {
				s.scheduler.Fail(u.handle.ID, tasks.Failure{Code: "interrupted"})
			}
			u.mu.Unlock()
			if missing && delay > 0 {
				timer.Reset(delay)
			}
		}
	}
}

type uploadReader struct {
	src io.Reader
	ctx context.Context
	u   *upload
}

func (r uploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if err := r.u.handle.Context.Err(); err != nil {
		return 0, err
	}
	n, err := r.src.Read(p)
	if n > 0 {
		r.u.mu.Lock()
		r.u.last = time.Now()
		r.u.mu.Unlock()
	}
	return n, err
}

// Receive buffers at most two bodies concurrently. A short or interrupted body
// does not consume the slot. Only a complete file becomes visible to the runner.
func (s *Service) Receive(ctx context.Context, id string, n int, body io.Reader, interrupt func()) error {
	s.mu.Lock()
	u := s.uploads[id]
	s.mu.Unlock()
	if u == nil {
		return inputError{"notFound", "taskId", "Upload task is unavailable."}
	}
	if n < 0 || n >= len(u.slots) {
		return inputError{"notFound", "slot", "Unknown upload slot."}
	}
	select {
	case u.gate <- struct{}{}:
		defer func() { <-u.gate }()
	case <-ctx.Done():
		return ctx.Err()
	case <-u.handle.Context.Done():
		return inputError{"conflict", "taskId", "Upload task has ended."}
	}
	u.mu.Lock()
	slot := &u.slots[n]
	if slot.received || slot.busy || u.handle.Context.Err() != nil {
		u.mu.Unlock()
		return inputError{"conflict", "slot", "Slot is receiving, complete, or closed."}
	}
	slot.busy = true
	u.mu.Unlock()
	defer func() { u.mu.Lock(); slot.busy = false; u.mu.Unlock() }()
	release, err := s.reserve(slot.entry.Size)
	if err != nil {
		var e inputError
		if errors.As(err, &e) {
			s.scheduler.Fail(id, tasks.Failure{Code: e.code})
		}
		return err
	}
	defer release()
	// A stalled network read also needs to wake when a task is canceled.
	if interrupt != nil {
		done := make(chan struct{})
		stop := context.AfterFunc(u.handle.Context, func() { defer close(done); interrupt() })
		defer func() {
			if !stop() {
				<-done
			}
		}()
	}
	path, size, err := s.copyTemp(io.LimitReader(uploadReader{body, ctx, u}, slot.entry.Size+1))
	if err != nil {
		if platform.DiskFull(err) {
			s.scheduler.Fail(id, tasks.Failure{Code: "diskFull"})
			return inputError{"diskFull", "", "No space left for the upload."}
		}
		var fsErr *os.PathError
		if errors.As(err, &fsErr) && (fsErr.Op == "write" || fsErr.Op == "open" || fsErr.Op == "sync" || fsErr.Op == "close") {
			return err
		}
		return inputError{"invalid", "body", "Could not receive the complete file."}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.handle.Context.Err() != nil || ctx.Err() != nil {
		_ = os.Remove(path)
		return inputError{"conflict", "taskId", "Upload has ended."}
	}
	if size != slot.entry.Size {
		_ = os.Remove(path)
		return inputError{"invalid", "size", "Body length does not match the manifest."}
	}
	slot.received, slot.path = true, path
	u.received++
	u.last = time.Now()
	u.ready <- n
	return nil
}
