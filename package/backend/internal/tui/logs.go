package tui

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Record is one log line as the terminal shows it.
type Record struct {
	Seq    uint64
	Time   time.Time
	Level  slog.Level
	Module string // the "module" attribute, e.g. library, tasks, http
	Msg    string
	Attrs  []Attr
}

// Attr is a key and its value, already formatted.
type Attr struct{ Key, Value string }

// Logs keeps the most recent log records for the terminal in a fixed ring: when it is full the oldest record goes.
// Writing never blocks on the terminal; readers copy what they need.
type Logs struct {
	mu     sync.Mutex
	ring   []Record
	start  int // index of the oldest record
	n      int
	seq    uint64
	notify chan struct{}
}

// NewLogs makes a ring for size records.
func NewLogs(size int) *Logs {
	return &Logs{ring: make([]Record, size), notify: make(chan struct{}, 1)}
}

// Add appends a record and assigns its sequence number.
func (l *Logs) Add(r Record) {
	l.mu.Lock()
	l.seq++
	r.Seq = l.seq
	i := (l.start + l.n) % len(l.ring)
	if l.n == len(l.ring) {
		l.start = (l.start + 1) % len(l.ring)
	} else {
		l.n++
	}
	l.ring[i] = r
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

// size is how many records the ring holds (fixed when it is made).
func (l *Logs) size() int { return len(l.ring) }

// Updated delivers a value after records were added (one value for any number of records).
func (l *Logs) Updated() <-chan struct{} { return l.notify }

// After returns the records newer than seq, oldest first.
func (l *Logs) After(seq uint64) []Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Record
	for i := 0; i < l.n; i++ {
		r := l.ring[(l.start+i)%len(l.ring)]
		if r.Seq > seq {
			out = append(out, r)
		}
	}
	return out
}

// Handler returns a slog handler that writes into the ring. Records below min are dropped.
func (l *Logs) Handler(min slog.Leveler) slog.Handler {
	return &logHandler{logs: l, min: min}
}

type logHandler struct {
	logs   *Logs
	min    slog.Leveler
	module string
	attrs  []Attr
	group  string
}

func (h *logHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.min.Level()
}

func (h *logHandler) Handle(_ context.Context, r slog.Record) error {
	rec := Record{Time: r.Time, Level: r.Level, Module: h.module, Msg: r.Message}
	rec.Attrs = append(rec.Attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		h.collect(&rec, h.group, a)
		return true
	})
	h.logs.Add(rec)
	return nil
}

func (h *logHandler) collect(rec *Record, group string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		g := a.Key
		if group != "" && g != "" {
			g = group + "." + g
		} else if g == "" {
			g = group
		}
		for _, ga := range a.Value.Group() {
			h.collect(rec, g, ga)
		}
		return
	}
	key := a.Key
	if group != "" {
		key = group + "." + key
	}
	if key == "module" && group == "" {
		rec.Module = a.Value.String()
		return
	}
	rec.Attrs = append(rec.Attrs, Attr{Key: key, Value: formatValue(a.Value)})
}

func (h *logHandler) WithAttrs(as []slog.Attr) slog.Handler {
	n := *h
	n.attrs = append([]Attr(nil), h.attrs...)
	rec := Record{Module: h.module, Attrs: n.attrs}
	for _, a := range as {
		h.collect(&rec, h.group, a)
	}
	n.module, n.attrs = rec.Module, rec.Attrs
	return &n
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := *h
	if n.group != "" {
		n.group += "." + name
	} else {
		n.group = name
	}
	return &n
}

func formatValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindDuration:
		return v.Duration().Round(time.Millisecond).String()
	case slog.KindTime:
		return v.Time().Format("2006-01-02 15:04:05")
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return err.Error()
		}
		return fmt.Sprint(v.Any())
	}
	return v.String()
}

// quoteValue quotes a value that would not read as one word.
func quoteValue(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"=") {
		return fmt.Sprintf("%q", s)
	}
	return s
}
