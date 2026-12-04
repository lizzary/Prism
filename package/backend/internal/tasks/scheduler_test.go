package tasks

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"prism/internal/events"
)

func submit(t *testing.T, s *Scheduler, spec Spec, run Runner) string {
	t.Helper()
	id, err := s.Submit(spec, run)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func find(t *testing.T, s *Scheduler, id string) Task {
	t.Helper()
	for _, task := range s.Snapshot() {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("missing task %s", id)
	return Task{}
}

func TestSchedulingAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(1, events.New(), nil)
		entered := make(chan string, 4)
		release := make(chan struct{}, 1)
		worker := func(label string) Runner {
			return func(ctx context.Context, p *Progress) (any, error) {
				err := s.Unit(ctx, func() error {
					entered <- label
					<-release
					p.Report("processing", 1, 2)
					return nil
				})
				return label, err
			}
		}
		first := submit(t, s, Spec{Type: "upload"}, worker("first"))
		if <-entered != "first" {
			t.Fatal("first worker did not start")
		}
		second := submit(t, s, Spec{Type: "import"}, worker("second"))
		third := submit(t, s, Spec{Type: "upload"}, worker("third"))
		parallel := submit(t, s, Spec{Type: "export"}, worker("parallel"))
		synctest.Wait()
		if *find(t, s, second).Queue != 1 || *find(t, s, third).Queue != 2 || find(t, s, parallel).State != "running" || len(entered) != 0 {
			t.Fatalf("bad lanes or concurrency: %+v", s.Snapshot())
		}
		if err := s.Cancel(second); err != nil {
			t.Fatal(err)
		}
		if find(t, s, second).State != "canceled" || *find(t, s, third).Queue != 1 {
			t.Fatal("queued cancellation")
		}
		if err := s.Cancel(first); err != nil {
			t.Fatal(err)
		}
		if find(t, s, first).State != "running" {
			t.Fatal("current unit was not allowed to finish")
		}
		release <- struct{}{}
		if <-entered != "parallel" {
			t.Fatal("FIFO slot waiter lost its place")
		}
		synctest.Wait()
		got := find(t, s, first)
		if got.State != "canceled" || got.Processed != 1 || got.Result != "first" || got.FinishedAt == nil {
			t.Fatalf("partial result %+v", got)
		}
		release <- struct{}{}
		if <-entered != "third" {
			t.Fatal("lane did not advance")
		}
		release <- struct{}{}
		synctest.Wait()
		if got := find(t, s, third); got.State != "done" {
			t.Fatal(got)
		}
		if err := s.Cancel(third); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		s.ClearHistory()
		if err := s.Cancel(third); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	})
}

func TestSessionCancellationAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(2, events.New(), nil)
		block := func(ctx context.Context, _ *Progress) (any, error) { <-ctx.Done(); return nil, ctx.Err() }
		session := submit(t, s, Spec{Type: "index", Session: "A"}, block)
		model := submit(t, s, Spec{Type: "model-download", Session: "A"}, block)
		other := submit(t, s, Spec{Type: "export", Session: "B"}, block)
		if err := s.CancelSession(t.Context(), "A"); err != nil {
			t.Fatal(err)
		}
		if find(t, s, session).State != "canceled" || find(t, s, model).State != "running" || find(t, s, other).State != "running" {
			t.Fatal(s.Snapshot())
		}
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Submit(Spec{Type: "upload"}, block); err == nil {
			t.Fatal("accepted work after shutdown")
		}
		for _, task := range s.Snapshot() {
			if task.State != "canceled" {
				t.Fatal(task)
			}
		}
	})
}

func TestTaskProgressThrottlingAndFinalUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := events.New()
		s := New(2, bus, nil)
		updates := make(chan int64)
		sub := bus.Subscribe()
		defer sub.Close()
		submit(t, s, Spec{Type: "upload", Stage: "uploading"}, func(_ context.Context, p *Progress) (any, error) {
			for n := range updates {
				p.Report("uploading", n, 20)
			}
			return nil, nil
		})
		sub.Drain()
		for i := range 10 {
			updates <- int64(i + 1)
		}
		synctest.Wait()
		if got := sub.Drain(); len(got) != 0 {
			t.Fatal("progress published before throttle interval", got)
		}
		time.Sleep(501 * time.Millisecond)
		ev := sub.Drain()
		if len(ev) != 1 || ev[0].Value.([]Task)[0].Processed != 10 {
			t.Fatal(ev)
		}
		updates <- 20
		close(updates)
		synctest.Wait()
		ev = sub.Drain()
		if len(ev) != 1 || ev[0].Value.([]Task)[0].State != "done" || ev[0].Value.([]Task)[0].Processed != 20 {
			t.Fatalf("final state %+v", ev)
		}
	})
}

func TestPanicRecoveryAndHistoryBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(1, events.New(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		first := submit(t, s, Spec{Type: "download"}, func(context.Context, *Progress) (any, error) { panic("test") })
		synctest.Wait()
		if got := find(t, s, first); got.State != "failed" || got.Error.Code != "internal" {
			t.Fatal(got)
		}
		for i := range 203 {
			submit(t, s, Spec{Type: "download", Label: strconv.Itoa(i)}, func(context.Context, *Progress) (any, error) { return nil, Failure{Code: "network"} })
		}
		synctest.Wait()
		history := s.Snapshot()
		if len(history) != 200 || *history[0].Label != "202" || *history[199].Label != "3" || history[0].Error.Code != "network" || slices.ContainsFunc(history, func(t Task) bool { return t.ID == first }) {
			t.Fatal("unexpected history")
		}
	})
}

func TestParallelLanesShareTwoSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(2, events.New(), nil)
		entered := make(chan struct{}, 3)
		release := make(chan struct{}, 3)
		for _, kind := range []string{"upload", "index", "export"} {
			submit(t, s, Spec{Type: kind}, func(ctx context.Context, _ *Progress) (any, error) {
				return nil, s.Unit(ctx, func() error { entered <- struct{}{}; <-release; return nil })
			})
		}
		synctest.Wait()
		if len(entered) != 2 {
			t.Fatalf("%d simultaneous units, want 2", len(entered))
		}
		release <- struct{}{}
		synctest.Wait()
		if len(entered) != 3 {
			t.Fatal("third unit did not enter")
		}
		close(release)
		synctest.Wait()
	})
}
