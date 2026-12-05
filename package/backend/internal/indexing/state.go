// Package indexing maintains a gallery's build records and schedules index work.
package indexing

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/indexing/vector"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/models"
	"prism/internal/tasks"
)

var kinds = [...]string{"tagging", "embedding", "metadata"}

const metadataBuilder = "meta-1"

type state uint8

const (
	off state = iota
	queued
	missing
	failed
	stale
	done
)

var labels = [...]string{"off", "queued", "missing", "failed", "stale", "done"}

type problem struct{ code, field string }

func (p problem) Error() string { return fmt.Sprintf("%s %s", p.code, p.field) }
func (p problem) Code() string  { return p.code }
func (p problem) Field() string { return p.field }

type record struct {
	builder, at  string
	failed, same bool
}

func (r record) status(builder string, pending int) state {
	switch {
	case builder == "":
		return off
	case pending > 0:
		return queued
	case r.builder == "":
		return missing
	case r.failed:
		return failed
	case r.builder != builder || !r.same:
		return stale
	default:
		return done
	}
}

type file struct {
	ref     gallery.FileRef
	group   string
	records [3]record
}
type Counts struct {
	Done    int `json:"done"`
	Stale   int `json:"stale"`
	Missing int `json:"missing"`
	Failed  int `json:"failed"`
	Queued  int `json:"queued"`
}
type totals struct {
	Total   int `json:"total"`
	Waiting int `json:"waiting"`
	Needed  int `json:"needed"`
}
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Category struct {
	Counts
	Available bool   `json:"available"`
	Model     *Model `json:"model"`
}
type Group struct {
	totals
	tasks.Group
	Cover *gallery.FileRef  `json:"cover"`
	Kinds map[string]Counts `json:"kinds"`
}
type Overview struct {
	totals
	LastAt  *time.Time          `json:"lastAt"`
	Kinds   map[string]Category `json:"kinds"`
	Groups  []Group             `json:"groups"`
	Running *IndexTask          `json:"running"`
	Queued  int                 `json:"queued"`
}
type IndexTask struct {
	tasks.Task
	FileCount int `json:"fileCount"`
}
type bucket struct {
	tasks.Group
	cover   *gallery.FileRef
	version int64
	files   []*file
	totals
	counts [3][6]int
}
type Service struct {
	session   *library.Session
	gallery   *gallery.Service
	media     *media.Service
	models    *models.Service
	scheduler *tasks.Scheduler
	bus       *events.Bus
	parallel  int
	gpu       func() bool
	mu        sync.Mutex
	refreshMu sync.Mutex
	version   int64
	order     []string
	groups    map[string]*bucket
	files     map[string]*file
	pending   map[string][3]int
	jobs      map[string]*plan
	builders  [3]Model
	lastAt    *time.Time
	timer     *time.Timer
	lastPush  time.Time
	closed    bool
}

func New(ctx context.Context, session *library.Session, g *gallery.Service, m *media.Service, models *models.Service, scheduler *tasks.Scheduler, bus *events.Bus, parallel int, gpu func() bool) (*Service, error) {
	s := &Service{
		session: session, gallery: g, media: m, models: models, scheduler: scheduler, bus: bus,
		parallel: max(1, parallel), gpu: gpu,
		groups: make(map[string]*bucket), files: make(map[string]*file),
		pending: make(map[string][3]int), jobs: make(map[string]*plan),
	}
	var err error
	if err = session.Store.Write(ctx, func(tx *sql.Tx) error {
		return vector.MigrateSigLIP224(ctx, tx)
	}); err != nil {
		return nil, fmt.Errorf("migrate SigLIP 224 embeddings: %w", err)
	}
	if s.lastAt, err = LastIndexedAt(ctx, session); err != nil {
		return nil, err
	}
	if err = s.Sync(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
}
func (s *Service) selected() (out [3]Model) {
	out[2] = Model{metadataBuilder, "Metadata"}
	if s.models != nil {
		for _, m := range s.models.List().List {
			if i := slices.Index(kinds[:], m.Kind); i >= 0 && m.InUse {
				out[i] = Model{m.ID, m.Name}
			}
		}
	}
	return
}
func (s *Service) states(f *file) (a [3]state) {
	p := s.pending[f.ref.ID]
	for i, r := range f.records {
		a[i] = r.status(s.builders[i].ID, p[i])
	}
	return
}
func (g *bucket) count(a [3]state, delta int) {
	var wait, need bool
	for i, v := range a {
		g.counts[i][v] += delta
		wait = wait || (v >= missing && v < done)
		need = need || (v != off && v != done)
	}
	g.Total += delta
	if wait {
		g.Waiting += delta
	}
	if need {
		g.Needed += delta
	}
}
func (s *Service) Sync(ctx context.Context) error { return s.Refresh(ctx) }

// Only changed groups need a new file list. Always read group order and names
// together in the same snapshot, including after group-wide rearrangement.
func (s *Service) Refresh(ctx context.Context, groupIDs ...string) error {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	ver := s.session.Version()
	builders := s.selected()
	s.mu.Lock()
	same := s.version == ver
	if same && len(groupIDs) == 0 && builders == s.builders {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	var order []string
	next := map[string]*bucket{}
	if !same || len(groupIDs) > 0 {
		err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, "SELECT id,name FROM groups ORDER BY position,id")
			if err != nil {
				return err
			}
			for rows.Next() {
				var g bucket
				if err = rows.Scan(&g.ID, &g.Name); err != nil {
					rows.Close()
					return err
				}
				order = append(order, g.ID)
				next[g.ID] = &g
			}
			if err = rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err = rows.Close(); err != nil {
				return err
			}
			for _, id := range order {
				g := next[id]
				// A writer may commit after this read snapshot began.
				g.version = min(ver, s.session.GroupVersion(id))
				s.mu.Lock()
				prev := s.groups[id]
				s.mu.Unlock()
				if prev != nil && prev.version == g.version && !slices.Contains(groupIDs, id) {
					next[id] = prev
					continue
				}
				if g.cover, err = gallery.FirstCover(ctx, tx, id); err != nil {
					return err
				}
				if err = readGroup(ctx, tx, g); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changedBuilders := s.builders != builders
	s.builders = builders
	if !same || len(groupIDs) > 0 {
		// Remove old memberships first so a cross-group move cannot erase the new row.
		for id, old := range s.groups {
			if next[id] != old {
				for _, f := range old.files {
					delete(s.files, f.ref.ID)
				}
			}
		}
		for id, g := range next {
			if s.groups[id] != g {
				for _, f := range g.files {
					s.files[f.ref.ID] = f
					g.count(s.states(f), 1)
				}
			}
		}
		s.groups, s.order, s.version = next, order, ver
	}
	if changedBuilders {
		for _, g := range s.groups {
			g.totals = totals{}
			g.counts = [3][6]int{}
			for _, f := range g.files {
				g.count(s.states(f), 1)
			}
		}
	}
	s.publishLocked(false)
	return nil
}

// Each payload table has the corresponding model's fixed vector dimension.
// Build one query from the trusted catalog and use rowid lookups for a group.
var readFilesSQL = func() string {
	var payload strings.Builder
	payload.WriteString("CASE e.model_id ")
	for _, model := range models.Catalog() {
		if spec, ok := model.Embedding(); ok {
			fmt.Fprintf(&payload, "WHEN '%s' THEN EXISTS(SELECT 1 FROM %s v WHERE v.rowid=e.rowid) ", model.ID, spec.Table)
		}
	}
	payload.WriteString("ELSE 0 END")
	return "SELECT " + gallery.FileRefColumns + `,r.kind,r.built_by,r.built_at,r.failed,r.content_hash=f.content_hash,
		CASE WHEN r.kind='embedding' AND r.failed=0 THEN ` + payload.String() + ` ELSE 1 END
		FROM files f LEFT JOIN index_records r ON r.file_seq=f.seq
		LEFT JOIN embeddings e ON r.kind='embedding' AND e.model_id=r.built_by AND e.content_hash=r.content_hash
		WHERE f.group_id=? ORDER BY rtrim(f.imported_at,'Z') DESC,f.id DESC`
}()

func readGroup(ctx context.Context, tx *sql.Tx, g *bucket) error {
	rows, err := tx.QueryContext(ctx, readFilesSQL, g.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var last *file
	for rows.Next() {
		var ref gallery.FileRef
		var kind, builder, at sql.NullString
		var bad, same sql.NullBool
		var present bool
		if err := rows.Scan(append(ref.ScanArgs(), &kind, &builder, &at, &bad, &same, &present)...); err != nil {
			return err
		}
		if last == nil || last.ref.ID != ref.ID {
			last = &file{ref: ref, group: g.ID}
			g.files = append(g.files, last)
		}
		if kind.Valid && present {
			i := slices.Index(kinds[:], kind.String)
			if i < 0 {
				return fmt.Errorf("unknown index kind %s", kind.String)
			}
			last.records[i] = record{builder.String, at.String, bad.Bool, same.Bool}
		}
	}
	return rows.Err()
}
func counts(a [6]int) Counts { return Counts{a[done], a[stale], a[missing], a[failed], a[queued]} }
func (s *Service) overviewLocked() Overview {
	o := Overview{Kinds: map[string]Category{}, Groups: []Group{}, LastAt: s.lastAt}
	var sums [3][6]int
	for _, id := range s.order {
		b := s.groups[id]
		g := Group{b.totals, b.Group, b.cover, map[string]Counts{}}
		o.Total += b.Total
		o.Waiting += b.Waiting
		o.Needed += b.Needed
		for i, k := range kinds {
			g.Kinds[k] = counts(b.counts[i])
			for j, n := range b.counts[i] {
				sums[i][j] += n
			}
		}
		o.Groups = append(o.Groups, g)
	}
	for i, k := range kinds {
		m := s.builders[i]
		cat := Category{Counts: counts(sums[i]), Available: m.ID != ""}
		if i < 2 && m.ID != "" {
			cat.Model = &m
		}
		o.Kinds[k] = cat
	}
	for _, t := range s.scheduler.Snapshot() {
		if p := s.jobs[t.ID]; p != nil {
			switch t.State {
			case "running":
				o.Running = &IndexTask{t, p.count}
			case "queued":
				o.Queued++
			}
		}
	}
	return o
}
func (s *Service) Overview() Overview {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overviewLocked()
}
func (s *Service) publishLocked(immediate bool) {
	if s.closed || s.bus == nil {
		return
	}
	if s.timer != nil {
		if !immediate {
			return
		}
		s.timer.Stop()
		s.timer = nil
	}
	if d := 500*time.Millisecond - time.Since(s.lastPush); !immediate && d > 0 {
		var timer *time.Timer
		timer = time.AfterFunc(d, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.timer != timer {
				return
			}
			s.timer = nil
			if !s.closed {
				s.lastPush = time.Now()
				s.bus.Publish("index", s.overviewLocked())
			}
		})
		s.timer = timer
		return
	}
	s.lastPush = time.Now()
	s.bus.Publish("index", s.overviewLocked())
}
func (s *Service) WaitingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, g := range s.groups {
		n += g.Waiting
	}
	return n
}
func (s *Service) Waiting(group string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[group]
	if g == nil {
		return nil, problem{"notFound", "group"}
	}
	ids := []string{}
	for _, f := range g.files {
		for _, v := range s.states(f) {
			if v >= missing && v < done {
				ids = append(ids, f.ref.ID)
				break
			}
		}
	}
	return ids, nil
}
func (s *Service) Needs(ids []string) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	n := map[string]int{"tagging": 0, "embedding": 0, "metadata": 0}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if f := s.files[id]; f != nil {
			for i, v := range s.states(f) {
				if v != off && v != done {
					n[kinds[i]]++
				}
			}
		}
	}
	return n, nil
}
func (s *Service) Files(group, show, kind, status, q string) (gallery.Table, error) {
	out := gallery.Table{Columns: []string{"id", "kind", "name", "ext", "width", "height", "duration", "v", "groupId", "groupName", "tagging", "embedding", "metadata", "needed", "lastAt"}, Rows: [][]any{}}
	idx := slices.Index(kinds[:], kind)
	if kind != "" && idx < 0 {
		return out, problem{"invalid", "kind"}
	}
	if status != "" && (idx < 0 || (status != "needed" && !slices.Contains(labels[:], status))) {
		return out, problem{"invalid", "state"}
	}
	if show != "" && show != "all" && show != "needed" {
		return out, problem{"invalid", "show"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if group != "" && s.groups[group] == nil {
		return out, problem{"notFound", "group"}
	}
	words := strings.Fields(gallery.Normalize(q))
	for _, id := range s.order {
		if group != "" && group != id {
			continue
		}
		g := s.groups[id]
		for _, f := range g.files {
			ref := f.ref
			if len(words) > 0 {
				name := gallery.Normalize(ref.Name + "." + ref.Ext)
				if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
					continue
				}
			}
			a := s.states(f)
			needs := []string{}
			var last string
			for i, v := range a {
				if v != off && v != done {
					needs = append(needs, kinds[i])
				}
				at := f.records[i].at
				if strings.TrimSuffix(at, "Z") > strings.TrimSuffix(last, "Z") {
					last = at
				}
			}
			if show == "needed" && len(needs) == 0 {
				continue
			}
			if idx >= 0 && status != "" && status != labels[a[idx]] && !(status == "needed" && slices.Contains(needs, kind)) {
				continue
			}
			var built *string
			if last != "" {
				built = &last
			}
			out.Rows = append(out.Rows, []any{ref.ID, ref.Kind, ref.Name, ref.Ext, ref.Width, ref.Height, ref.Duration, ref.V, id, g.Name, labels[a[0]], labels[a[1]], labels[a[2]], needs, built})
		}
	}
	return out, nil
}

func (s *Service) FileStates(id string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[id]
	if f == nil {
		return nil
	}
	states := s.states(f)
	result := map[string]string{}
	for i, k := range kinds {
		result[k] = labels[states[i]]
	}
	return result
}
