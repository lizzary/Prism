package indexing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"prism/internal/events"
	"prism/internal/library"
	"prism/internal/settings"
	"prism/internal/tasks"
)

func stateTime(ctx context.Context, s *library.Session, key string) (*time.Time, error) {
	var value string
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT value FROM library_state WHERE key=?", key).Scan(&value)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", key, err)
	}
	at = at.Local()
	return &at, nil
}

func saveStateTime(ctx context.Context, s *library.Session, key string, at time.Time) error {
	return s.Store.Write(ctx, func(tx *sql.Tx) error {
		const upsert = "INSERT INTO library_state(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value"
		_, err := tx.ExecContext(ctx, upsert, key, at.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func LastIndexedAt(ctx context.Context, s *library.Session) (*time.Time, error) {
	return stateTime(ctx, s, "index.lastAt")
}

func RecordIndexedAt(ctx context.Context, s *library.Session, at time.Time) error {
	return saveStateTime(ctx, s, "index.lastAt", at)
}

type Reminder struct {
	ID      string    `json:"id"`
	Rule    string    `json:"rule"`
	Waiting int       `json:"waiting"`
	Hours   *int      `json:"hours"`
	Started int       `json:"started"`
	At      time.Time `json:"at"`
}

type ReminderOptions struct {
	Backlog bool `json:"backlog"`
	Age     bool `json:"age"`
}

type Reminders struct {
	session            *library.Session
	bus                *events.Bus
	scheduler          *tasks.Scheduler
	waiting, startAuto func(context.Context) (int, error)
	log                *slog.Logger
	changed            chan struct{}

	mu      sync.Mutex
	current *Reminder
	auto    settings.Automatic
	level   int
	lastAge *time.Time
	// Only the rule loop uses this value. A task ending with unreadable files
	// must not keep submitting itself in response to its own commit events.
	submitted int
}

func NewReminders(ctx context.Context, s *library.Session, bus *events.Bus, scheduler *tasks.Scheduler, waiting, startAuto func(context.Context) (int, error), logger *slog.Logger) (*Reminders, error) {
	cfg, err := settings.Get(ctx, s)
	if err != nil {
		return nil, err
	}
	lastAge, err := stateTime(ctx, s, "index.ageRemindedAt")
	if err != nil {
		return nil, err
	}
	n, err := waiting(ctx)
	if err != nil {
		return nil, err
	}
	r := &Reminders{session: s, bus: bus, scheduler: scheduler, waiting: waiting, startAuto: startAuto,
		log: logger, changed: make(chan struct{}, 1), auto: cfg.Indexing.Auto, level: backlogLevel(n, cfg.Indexing.Auto.Backlog.Count), lastAge: lastAge}
	bus.Publish("reminder", nil)
	return r, nil
}

func (r *Reminders) Current() *Reminder {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current // Immutable once published.
}

func (r *Reminders) Changed() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

func (r *Reminders) Run(ctx context.Context) {
	sub := r.bus.SubscribeDomain()
	defer sub.Close()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	delay := time.NewTimer(350 * time.Millisecond)
	defer delay.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.Ready():
			dirty := false
			for _, e := range sub.Drain() {
				switch e.Kind {
				case "fileViewed":
					continue
				case "filesAdded", "filesRestored", "ingestFinished", "modelChanged":
					r.submitted = 0
				}
				dirty = true
			}
			if dirty {
				delay.Reset(350 * time.Millisecond)
			}
			continue
		case <-r.changed:
			r.submitted = 0
			delay.Reset(350 * time.Millisecond)
			continue
		case <-delay.C:
		case <-tick.C:
			r.submitted = 0
		}
		if err := r.evaluate(ctx, time.Now()); err != nil && ctx.Err() == nil {
			r.log.Warn("Evaluate automatic indexing rules", "error", err)
		}
	}
}

func (r *Reminders) activeWork() (ingest, index bool) {
	for _, t := range r.scheduler.Snapshot() {
		switch t.Type {
		case "upload", "import":
			ingest = ingest || t.State == "running"
		case "index", "reindex":
			index = index || t.State == "running" || t.State == "queued"
		}
	}
	return
}

func (r *Reminders) evaluate(ctx context.Context, now time.Time) error {
	if ingest, _ := r.activeWork(); ingest {
		return nil
	}
	unlock, err := r.session.Shared(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := settings.Get(ctx, r.session)
	if err != nil {
		return err
	}
	last, err := LastIndexedAt(ctx, r.session)
	if err != nil {
		return err
	}
	n, err := r.waiting(ctx)
	if err != nil {
		return err
	}
	// Recheck the task lanes after reading the count. A batch that started
	// during the read may already have contributed some of those files.
	ingest, busy := r.activeWork()
	if ingest {
		return nil
	}
	auto := cfg.Indexing.Auto
	d := decideRules(auto, n, r.level, auto != r.auto, busy, now, last, r.lastAge)
	started := 0
	if d.background && (n > r.submitted || auto != r.auto) {
		started, err = r.startAuto(ctx)
		if err != nil {
			// A concurrent manual submission can claim the work after the
			// snapshot. The reminder itself is still due.
			var failure interface{ Code() string }
			if !errors.As(err, &failure) || (failure.Code() != "nothing" && failure.Code() != "busy") {
				return err
			}
		} else {
			r.submitted = n
		}
	}
	if d.ageDue {
		if err := saveStateTime(ctx, r.session, "index.ageRemindedAt", now); err != nil {
			return err
		}
		r.lastAge = &now
	}
	r.auto, r.level = auto, d.level
	if d.rule != "" {
		r.current = &Reminder{ID: "r_" + strings.ToLower(ulid.Make().String()), Rule: d.rule, Waiting: n, Hours: elapsedHours(now, last), Started: started, At: now.Local()}
		r.bus.Publish("reminder", r.current)
	}
	return nil
}

// Dismiss is called under the same application settings lock as PATCH settings.
// A stale browser tab cannot dismiss or mute a newer reminder.
func (r *Reminders) Dismiss(ctx context.Context, id string, mute bool) (ReminderOptions, error) {
	unlock, err := r.session.Shared(ctx)
	if err != nil {
		return ReminderOptions{}, err
	}
	defer unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == nil || r.current.ID != id {
		return ReminderOptions{}, sql.ErrNoRows
	}
	cfg, err := settings.Get(ctx, r.session)
	if err != nil {
		return ReminderOptions{}, err
	}
	was := ReminderOptions{Backlog: cfg.Indexing.Auto.Backlog.Remind, Age: cfg.Indexing.Auto.Age.Remind}
	if mute {
		if _, err := settings.Patch(ctx, r.session, []byte(`{"indexing":{"auto":{"backlog":{"remind":false},"age":{"remind":false}}}}`)); err != nil {
			return ReminderOptions{}, err
		}
	}
	r.current = nil
	r.bus.Publish("reminder", nil)
	return was, nil
}
