package indexing

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/library"
	"prism/internal/settings"
	"prism/internal/tasks"
)

func TestReminderRules(t *testing.T) {
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	since := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	cfg := settings.Defaults().Indexing.Auto
	cfg.Backlog.Count = 1
	cfg.Backlog.Background = true
	cfg.Age.Background = true
	offset := time.Duration(cfg.Age.Hours) * time.Hour
	for _, row := range []struct {
		name           string
		waiting, level int
		rebase, busy   bool
		last, age      *time.Time
		rule           string
		background     bool
	}{
		{"minimum step", 4, 0, false, false, &now, nil, "", true},
		{"first multiple", 5, 0, false, false, &now, nil, "backlog", true},
		{"same level", 9, 1, false, false, &now, nil, "", true},
		{"batch crosses levels", 21, 1, false, false, &now, nil, "backlog", true},
		{"decrease", 19, 4, false, false, &now, nil, "", true},
		{"changed threshold", 25, 1, true, false, &now, nil, "", true},
		{"busy still reminds", 5, 0, false, true, &now, nil, "backlog", false},
		{"no waiting", 0, 0, false, false, nil, nil, "", false},
		{"never indexed", 1, 0, false, false, nil, nil, "age", true},
		{"exact hour threshold", 1, 0, false, false, since(offset), nil, "", true},
		{"over hour threshold", 1, 0, false, false, since(offset + time.Nanosecond), nil, "age", true},
		{"daily limit", 1, 0, false, false, nil, since(24*time.Hour - time.Nanosecond), "", true},
		{"one day elapsed", 1, 0, false, false, nil, since(24 * time.Hour), "age", true},
		{"both conditions", 10, 1, false, false, nil, nil, "backlog", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := decideRules(cfg, row.waiting, row.level, row.rebase, row.busy, now, row.last, row.age)
			if got.rule != row.rule || got.background != row.background {
				t.Fatalf("got %+v, want rule %q and background %t", got, row.rule, row.background)
			}
		})
	}
	for _, c := range []struct {
		name string
		set  func(*settings.Automatic)
	}{
		{"master disabled", func(a *settings.Automatic) { a.On = false }},
		{"rules disabled", func(a *settings.Automatic) { a.Backlog.On, a.Age.On = false, false }},
		{"no actions", func(a *settings.Automatic) {
			a.Backlog.Remind, a.Age.Remind, a.Backlog.Background, a.Age.Background = false, false, false, false
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := cfg
			c.set(&a)
			got := decideRules(a, 50, 0, false, false, now, nil, nil)
			if got.rule != "" || got.background || got.ageDue {
				t.Fatal(got)
			}
		})
	}
	if backlogLevel(19, 10) != 1 || backlogLevel(20, 10) != 2 {
		t.Fatal("backlog level must follow configured thresholds greater than five")
	}
}

func TestReminderRestartBatchAndMute(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	bus := events.New()
	scheduler := tasks.New(2, bus, slog.Default())
	waiting := 20
	count := func(context.Context) (int, error) { return waiting, nil }
	starts := 0
	start := func(context.Context) (int, error) { starts++; return waiting, nil }
	open := func() (*library.Session, *Reminders) {
		t.Helper()
		s, err := library.Open(ctx, dir, 2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := settings.Initialize(ctx, s, nil); err != nil {
			t.Fatal(err)
		}
		r, err := NewReminders(ctx, s, bus, scheduler, count, start, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		return s, r
	}
	s, r := open()
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	last := now.Add(-167 * time.Hour)
	if err := RecordIndexedAt(ctx, s, last); err != nil {
		t.Fatal(err)
	}
	if err := r.evaluate(ctx, now); err != nil || r.Current() != nil {
		t.Fatalf("initial backlog %+v, %v", r.Current(), err)
	}
	if _, err := settings.Patch(ctx, s, []byte(`{"indexing":{"auto":{"backlog":{"background":true},"age":{"remind":false}}}}`)); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	handle, err := scheduler.SubmitTracked(tasks.Spec{Type: "upload", Session: dir}, func(context.Context, *tasks.Progress) (any, error) { <-stop; return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	waiting = 30
	if err := r.evaluate(ctx, now); err != nil || r.Current() != nil || starts != 0 {
		t.Fatalf("partial batch: %+v, starts %d, %v", r.Current(), starts, err)
	}
	close(stop)
	<-handle.Done
	if err := r.evaluate(ctx, now); err != nil || r.Current() != nil || starts != 1 {
		t.Fatalf("rebase after batch: %+v, starts %d, %v", r.Current(), starts, err)
	}
	waiting = 60
	if err := r.evaluate(ctx, now); err != nil {
		t.Fatal(err)
	}
	rem := r.Current()
	if rem == nil || rem.Rule != "backlog" || rem.Waiting != 60 || rem.Started != 60 || rem.Hours == nil || *rem.Hours != 167 {
		t.Fatalf("batch: %+v", rem)
	}
	if err := r.evaluate(ctx, now); err != nil || starts != 2 {
		t.Fatalf("immediate retry of unchanged backlog: starts %d, %v", starts, err)
	}
	if _, err := r.Dismiss(ctx, "stale", true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	was, err := r.Dismiss(ctx, rem.ID, true)
	if err != nil || !was.Backlog || was.Age || r.Current() != nil {
		t.Fatalf("mute: %+v, %v", was, err)
	}
	v, err := settings.Get(ctx, s)
	if err != nil || v.Indexing.Auto.Backlog.Remind || v.Indexing.Auto.Age.Remind || !v.Indexing.Auto.Backlog.Background {
		t.Fatalf("mute settings: %+v, %v", v.Indexing.Auto, err)
	}
	if _, err := settings.Patch(ctx, s, []byte(`{"indexing":{"auto":{"age":{"remind":true}}}}`)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if err := r.evaluate(ctx, now); err != nil || r.Current() == nil || r.Current().Rule != "age" {
		t.Fatalf("due: %+v, %v", r.Current(), err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	s, r = open()
	defer s.Close(context.Background())
	if at, err := LastIndexedAt(ctx, s); err != nil || at == nil || !at.Equal(last) {
		t.Fatalf("last index %v, %v", at, err)
	}
	if err := r.evaluate(ctx, now.Add(24*time.Hour-time.Second)); err != nil || r.Current() != nil {
		t.Fatalf("restart cooldown: %+v, %v", r.Current(), err)
	}
	if err := r.evaluate(ctx, now.Add(24*time.Hour)); err != nil || r.Current() == nil || r.Current().Rule != "age" {
		t.Fatalf("after cooldown: %+v, %v", r.Current(), err)
	}
}
