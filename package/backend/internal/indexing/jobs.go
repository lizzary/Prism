package indexing

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"prism/internal/engine"
	"prism/internal/events"
	"prism/internal/models"
	"prism/internal/tasks"
)

type Started struct {
	TaskID    string `json:"taskId"`
	FileCount int    `json:"fileCount"`
}
type plan struct {
	files     [3][]target
	remaining map[string]uint8
	count     int
	force     bool
}
type summary struct {
	Processed int               `json:"processed"`
	Skipped   int               `json:"skipped"`
	Failed    int               `json:"failed"`
	Kinds     []string          `json:"kinds"`
	Errors    map[string]string `json:"errors"`
}

func (s *Service) Run(group, origin string) (Started, error) {
	return s.submit(group, origin, nil, nil, false)
}
func (s *Service) Reindex(ids, requested []string) (Started, error) {
	if len(ids) == 0 {
		return Started{}, problem{"invalid", "ids"}
	}
	if len(requested) == 0 {
		return Started{}, problem{"invalid", "kinds"}
	}
	for _, k := range requested {
		if !slices.Contains(kinds[:], k) {
			return Started{}, problem{"invalid", "kinds"}
		}
	}
	return s.submit("", "", ids, requested, true)
}
func (s *Service) submit(group, origin string, ids, requested []string, force bool) (Started, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Started{}, problem{"switching", ""}
	}
	if group != "" && s.groups[group] == nil {
		return Started{}, problem{"notFound", "group"}
	}
	if origin == "auto" && len(s.jobs) > 0 {
		return Started{}, problem{"busy", ""}
	}
	for _, k := range requested {
		if s.builders[slices.Index(kinds[:], k)].ID == "" {
			code := "modelMissing"
			if k == "embedding" {
				code = "imageModelMissing"
			}
			return Started{}, problem{code, "kinds"}
		}
	}
	p := &plan{remaining: map[string]uint8{}, force: force}
	groups := map[string]bool{}
	add := func(f *file) {
		if f == nil || p.remaining[f.ref.ID] != 0 {
			return
		}
		states := s.states(f)
		var mask uint8
		for i, v := range states {
			if force && slices.Contains(requested, kinds[i]) || !force && v >= missing && v < done {
				p.files[i] = append(p.files[i], target{f.ref.ID, f.records[i].at})
				mask |= 1 << i
			}
		}
		if mask != 0 {
			p.remaining[f.ref.ID] = mask
			p.count++
			groups[f.group] = true
		}
	}
	if force {
		for _, id := range ids {
			add(s.files[id])
		}
	} else {
		for _, id := range s.order {
			if group == "" || group == id {
				for _, f := range s.groups[id].files {
					add(f)
				}
			}
		}
	}
	if p.count == 0 {
		return Started{}, problem{"nothing", ""}
	}
	spec := tasks.Spec{Type: "index", Origin: origin, Session: s.session.Path, Total: int64(p.count)}
	if force {
		spec.Type = "reindex"
	}
	for i, targets := range p.files {
		if len(targets) > 0 {
			spec.Kinds = append(spec.Kinds, kinds[i])
		}
	}
	for _, id := range s.order {
		if groups[id] {
			spec.Groups = append(spec.Groups, s.groups[id].Group)
		}
	}
	if len(spec.Groups) == 1 {
		spec.Group = &spec.Groups[0]
	}
	h, err := s.scheduler.SubmitTracked(spec, func(ctx context.Context, progress *tasks.Progress) (any, error) {
		return s.execute(ctx, progress, p, spec.Kinds)
	})
	if err != nil {
		return Started{}, err
	}
	s.jobs[h.ID] = p
	for id, mask := range p.remaining {
		s.markLocked(id, mask, 1)
	}
	s.publishLocked(true)
	go func() {
		<-h.Done
		s.mu.Lock()
		for id, mask := range p.remaining {
			s.markLocked(id, mask, -1)
		}
		delete(s.jobs, h.ID)
		s.publishLocked(true)
		if !s.closed && s.bus != nil {
			s.bus.Emit(events.DomainEvent{Kind: "indexFinished"})
		}
		s.mu.Unlock()
	}()
	return Started{h.ID, p.count}, nil
}
func (s *Service) markLocked(id string, mask uint8, delta int) {
	f := s.files[id]
	if f != nil {
		s.groups[f.group].count(s.states(f), -1)
	}
	a := s.pending[id]
	for i := range a {
		if mask&(1<<i) != 0 {
			a[i] += delta
		}
	}
	if a == [3]int{} {
		delete(s.pending, id)
	} else {
		s.pending[id] = a
	}
	if f != nil {
		s.groups[f.group].count(s.states(f), 1)
	}
}
func (s *Service) finishLocked(p *plan, id string, i int) {
	mask := uint8(1 << i)
	if p.remaining[id]&mask != 0 {
		s.markLocked(id, mask, -1)
		p.remaining[id] &= ^mask
		if p.remaining[id] == 0 {
			delete(p.remaining, id)
		}
	}
}
func (s *Service) execute(ctx context.Context, progress *tasks.Progress, p *plan, requested []string) (summary, error) {
	stats := summary{Kinds: requested, Errors: map[string]string{}}
	for i, items := range p.files {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		if len(items) == 0 {
			continue
		}
		builder := s.selected()[i].ID
		progress.Report("preparing", 0, int64(len(items)))
		var err error
		gpu := s.gpu != nil && s.gpu()
		switch {
		case builder == "":
			err = models.ErrConflict
		case i < 2:
			// Release the model lease before waiting for global work slots.
			err = s.models.WithModel(ctx, builder, gpu, func(*models.Session) error { return nil })
		}
		if err == nil {
			progress.Report(kinds[i], 0, int64(len(items)))
			s.mu.Lock()
			s.publishLocked(true)
			s.mu.Unlock()
			if err := s.runCategory(ctx, progress, p, i, builder, gpu, &stats); err != nil {
				return stats, err
			}
		} else {
			if ctx.Err() != nil {
				return stats, err
			}
			code := "engineMissing"
			switch {
			case errors.Is(err, engine.ErrGPUUnavailable):
				code = "gpuUnavailable"
			case errors.Is(err, models.ErrConflict):
				code = "modelMissing"
				if i == 1 {
					code = "imageModelMissing"
				}
			}
			stats.Errors[kinds[i]] = code
			stats.Skipped += len(items)
			s.mu.Lock()
			for _, item := range items {
				s.finishLocked(p, item.id, i)
			}
			s.publishLocked(false)
			s.mu.Unlock()
		}
	}
	now := time.Now().UTC()
	release, err := s.session.Shared(ctx)
	if err != nil {
		return stats, err
	}
	err = RecordIndexedAt(ctx, s.session, now)
	release()
	if err != nil {
		return stats, err
	}
	s.mu.Lock()
	s.lastAt = &now
	s.publishLocked(false)
	s.mu.Unlock()
	return stats, nil
}

type workResult struct {
	r   result
	err error
}

func (s *Service) runCategory(parent context.Context, progress *tasks.Progress, p *plan, i int, builder string, gpu bool, stats *summary) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	items := p.files[i]
	inputs := make(chan target)
	out := make(chan workResult, s.parallel)
	var workers sync.WaitGroup
	var switched atomic.Bool
	for range min(len(items), s.parallel) {
		workers.Go(func() {
			for t := range inputs {
				var r result
				err := s.scheduler.Unit(ctx, func() error {
					if i < 2 && (switched.Load() || s.selected()[i].ID != builder) {
						switched.Store(true)
						r = result{id: t.id, skip: true}
						return nil
					}
					build := func(model *models.Session) error {
						var err error
						r, err = s.build(ctx, t, i, builder, model, p.force)
						return err
					}
					if i == 2 {
						return build(nil)
					}
					err := s.models.WithModel(ctx, builder, gpu, build)
					if errors.Is(err, models.ErrConflict) {
						switched.Store(true)
						r = result{id: t.id, skip: true}
						return nil
					}
					return err
				})
				select {
				case out <- workResult{r, err}:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		defer close(inputs)
		for _, t := range items {
			select {
			case inputs <- t:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { workers.Wait(); close(out) }()
	// A canceled task releases its session only after its workers have exited.
	defer func() {
		cancel()
		for range out {
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	batch := make([]result, 0, 64)
	processed := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := s.commitBatch(ctx, p, i, batch, stats); err != nil {
			return err
		}
		processed += len(batch)
		progress.Report(kinds[i], int64(processed), int64(len(items)))
		s.mu.Lock()
		s.publishLocked(false)
		s.mu.Unlock()
		batch = batch[:0]
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case got, ok := <-out:
			if !ok {
				return flush()
			}
			if got.err != nil {
				return got.err
			}
			batch = append(batch, got.r)
			if len(batch) == cap(batch) {
				if err := flush(); err != nil {
					return err
				}
			}
		case <-ticker.C:
			if err := flush(); err != nil {
				return err
			}
		}
	}
}
func (s *Service) commitBatch(ctx context.Context, p *plan, i int, batch []result, stats *summary) error {
	release, err := s.session.Shared(ctx)
	if err != nil {
		return err
	}
	defer release()
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	at := time.Now().UTC().Format(time.RFC3339Nano)
	groups := map[string]bool{}
	err = s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		for j := range batch {
			r := &batch[j]
			group, err := r.commit(ctx, tx, i, at)
			if err != nil {
				return err
			}
			if group != "" {
				groups[group] = groups[group] || r.rowChanged
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	for _, r := range batch {
		f := s.files[r.id]
		if r.skip {
			stats.Skipped++
		} else {
			if r.failed {
				stats.Failed++
			} else {
				stats.Processed++
			}
			if f != nil {
				g := s.groups[f.group]
				g.count(s.states(f), -1)
				f.records[i] = record{r.builder, at, r.failed, true}
				if i == 2 && !r.failed {
					if r.hash != r.meta.Hash {
						for j := 0; j < 2; j++ {
							f.records[j].same = false
						}
					}
					f.ref.Width = r.meta.Width
					f.ref.Height = r.meta.Height
					f.ref.Duration = r.meta.Duration
					if len(r.meta.Hash) >= 12 {
						f.ref.V = r.meta.Hash[:12]
					}
				}
				g.count(s.states(f), 1)
			}
		}
		s.finishLocked(p, r.id, i)
	}
	s.mu.Unlock()
	if len(groups) > 0 {
		var changed, edited []string
		for id, rowChanged := range groups {
			if rowChanged {
				changed = append(changed, id)
			} else {
				edited = append(edited, id)
			}
		}
		if len(changed) > 0 {
			s.gallery.Indexed(changed, false, true)
		}
		if len(edited) > 0 {
			s.gallery.Indexed(edited, i == 0, false)
		}
	}
	return nil
}
