package indexing

import (
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/models"
	"prism/internal/tasks"
)

func fixture(t *testing.T) (*Service, string, string) {
	return fixtureWithParallelism(t, 2)
}
func fixtureWithParallelism(t *testing.T, workers int) (*Service, string, string) {
	t.Helper()
	ctx := t.Context()
	session, err := library.Open(ctx, t.TempDir(), workers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	bus := events.New()
	scheduler := tasks.New(workers, bus, nil)
	g := gallery.New(session, bus)
	m := media.New(ctx, session.Path, t.TempDir())
	c, err := g.CreateGroup(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "art.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 10, 8))); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	meta, err := m.Prepare(ctx, path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := g.CommitFile(ctx, c.ID, "art.png", path, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(ctx, session, g, m, nil, scheduler, bus, workers, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := scheduler.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
		svc.Close()
		if err := g.CloseFiles(); err != nil {
			t.Error(err)
		}
	})
	return svc, id, c.ID
}
func TestRevisionConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, edit string
		skip       bool
	}{
		{"deleted", "DELETE FROM files WHERE id=?", true},
		{"overwritten", "UPDATE files SET content_hash='replacement' WHERE id=?", true},
		{"metadata edited", "UPDATE files SET meta_rev=meta_rev+1,width=999 WHERE id=?", true},
		{"moved", "UPDATE files SET group_id='other' WHERE id=?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := fixture(t)
			ctx := t.Context()
			r, err := s.build(ctx, target{id: id}, 2, metadataBuilder, nil, true)
			if err != nil || r.failed || r.skip {
				t.Fatalf("build: %+v %v", r, err)
			}
			err = s.session.Store.Write(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, "INSERT INTO groups(id,name,position,created_at) VALUES('other','other',2,'today')"); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, tc.edit, id); err != nil {
					return err
				}
				group, err := r.commit(ctx, tx, 2, time.Now().UTC().Format(time.RFC3339Nano))
				if !tc.skip && group != "other" {
					t.Errorf("move committed to %q", group)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if r.skip != tc.skip {
				t.Fatalf("skip=%v", r.skip)
			}
			err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
				var n int
				err := tx.QueryRowContext(ctx, "SELECT count(*) FROM index_records").Scan(&n)
				if (n == 0) != tc.skip {
					t.Errorf("records=%d", n)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestTagReindexPreservesEditsAndOriginalBuilder(t *testing.T) {
	s, id, _ := fixture(t)
	ctx := t.Context()
	r, err := s.build(ctx, target{id: id}, 2, metadataBuilder, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	r.builder = "model-a"
	r.model = models.Result{Tags: []models.Tag{{Name: "hidden", Confidence: 0.9}, {Name: "blue_hair", Confidence: 0.8}}}
	err = s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO file_user_tags VALUES(?,'personal','Personal',0)", r.seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO file_hidden_tags VALUES(?,'hidden')", r.seq); err != nil {
			return err
		}
		_, err := r.commit(ctx, tx, 0, "2026-01-02T03:04:05Z")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.gallery.File(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tags) != 2 || d.Tags[0].Key != "blue hair" || d.Tags[1].Key != "personal" {
		t.Fatal(d.Tags)
	}
	if err := s.Refresh(ctx, d.Group.ID); err != nil {
		t.Fatal(err)
	}
	rec := s.files[id].records[0]
	if rec.status("model-b", 0) != stale || rec.status("model-a", 0) != done || rec.status("", 0) != off {
		t.Fatal(rec)
	}
}

func TestEmbeddingRecordRequiresPayload(t *testing.T) {
	s, id, group := fixture(t)
	ctx := t.Context()
	const model = "siglip2-base"
	err := s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO index_records(file_seq,kind,built_by,built_at,content_hash,failed)
			SELECT seq,'embedding',?,'2026-01-01T00:00:00Z',content_hash,0 FROM files WHERE id=?`, model, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO embeddings(model_id,content_hash,built_at) SELECT ?,content_hash,'today' FROM files WHERE id=?", model, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Refresh(ctx, group); err != nil {
		t.Fatal(err)
	}
	if got := s.files[id].records[1].status(model, 0); got != missing {
		t.Fatalf("absent payload reported %s", labels[got])
	}
}
func waitTask(t *testing.T, s *Service, id string) tasks.Task {
	t.Helper()
	timeout := time.After(10 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, task := range s.scheduler.Snapshot() {
			if task.ID == id && task.FinishedAt != nil {
				return task
			}
		}
		select {
		case <-timeout:
			t.Fatalf("task %s timed out", id)
		case <-ticker.C:
		}
	}
}
func TestOverlappingPlansAndCanceledQueue(t *testing.T) {
	s, id, group := fixture(t)
	ctx := t.Context()
	// Hold the lane while all three plans are registered.
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	h, err := s.scheduler.SubmitTracked(tasks.Spec{Type: "index", Session: s.session.Path}, func(ctx context.Context, _ *tasks.Progress) (any, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Run(group, "waiting")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Reindex([]string{id}, []string{"metadata"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Reindex([]string{id}, []string{"metadata"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.scheduler.Cancel(c.TaskID); err != nil {
		t.Fatal(err)
	}
	o := s.Overview()
	if o.Waiting != 0 || o.Needed != 1 || o.Kinds["metadata"].Queued != 1 {
		t.Fatal(o)
	}
	close(release)
	<-h.Done
	if task := waitTask(t, s, a.TaskID); task.State != "done" || task.Result.(summary).Processed != 1 {
		t.Fatalf("%+v", task)
	}
	if task := waitTask(t, s, b.TaskID); task.State != "done" || task.Result.(summary).Skipped != 1 {
		t.Fatalf("%+v", task)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.Overview().Kinds["metadata"].Done != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if err = s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	o = s.Overview()
	if o.Total != 1 || o.Waiting != 0 || o.Needed != 0 || o.LastAt == nil {
		t.Fatal(o)
	}
	rows, err := s.Files(group, "all", "metadata", "done", "ＡＲＴ")
	if err != nil || len(rows.Rows) != 1 {
		t.Fatal(rows, err)
	}
}

func BenchmarkOverview100K(b *testing.B) {
	s := &Service{groups: map[string]*bucket{}, scheduler: tasks.New(1, events.New(), nil)}
	for i := 0; i < 100; i++ {
		id := fmt.Sprint(i)
		g := &bucket{Group: tasks.Group{ID: id, Name: id}}
		s.order = append(s.order, id)
		s.groups[id] = g
		for j := 0; j < 1000; j++ {
			g.files = append(g.files, &file{group: id})
			g.count([3]state{done, missing, stale}, 1)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if o := s.Overview(); o.Total != 100000 || o.Waiting != 100000 {
			b.Fatalf("unexpected overview: %d", o.Total)
		}
	}
}
