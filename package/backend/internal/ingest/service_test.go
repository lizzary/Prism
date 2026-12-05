package ingest

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/settings"
	"prism/internal/tasks"
)

func fixture(t *testing.T) (*Service, string) {
	return fixtureWithSlots(t, 1)
}

func fixtureWithSlots(t *testing.T, slots int) (*Service, string) {
	t.Helper()
	session, err := library.Open(t.Context(), t.TempDir(), slots)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Initialize(t.Context(), session, nil); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sched := tasks.New(slots, bus, log)
	g := gallery.New(session, bus)
	c, err := g.CreateGroup(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	m := media.New(t.Context(), session.Path, "")
	index, err := indexing.New(t.Context(), session, g, m, nil, sched, bus, slots, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	svc := New(session, g, m, index, sched, bus, log)
	t.Cleanup(func() {
		if err := sched.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
		svc.Wait()
		index.Close()
		if err := session.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return svc, c.ID
}

func TestParallelUploadCommitsOverwritesInReceiveOrder(t *testing.T) {
	s, group := fixtureWithSlots(t, 4)
	if _, err := settings.Patch(t.Context(), s.session, []byte(`{"conflict":"overwrite"}`)); err != nil {
		t.Fatal(err)
	}
	var files [][]byte
	var entries []Entry
	for _, width := range []int{1800, 8, 16} {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, width, width))); err != nil {
			t.Fatal(err)
		}
		files = append(files, encoded.Bytes())
		entries = append(entries, Entry{Name: "same.png", Size: int64(encoded.Len())})
	}
	upload, err := s.Upload(t.Context(), group, entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range []int{0, 2, 1} {
		if err := s.Receive(t.Context(), upload.TaskID, slot, bytes.NewReader(files[slot]), nil); err != nil {
			t.Fatal(err)
		}
	}
	job := awaitJob(t, s, upload.TaskID)
	if job.State != "done" || job.Result.(Result).Overwritten != 2 {
		t.Fatalf("job: %+v", job)
	}
	card, err := s.gallery.Card(t.Context(), group)
	if err != nil || card.FileCount != 1 || card.Cover == nil || card.Cover.Width != 8 {
		t.Fatalf("final file: %+v, %v", card, err)
	}
}
func awaitJob(t *testing.T, s *Service, id string) tasks.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, job := range s.scheduler.Snapshot() {
			if job.ID == id && job.FinishedAt != nil {
				return job
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("task did not finish")
	return tasks.Task{}
}
func TestImportCopiesOnlyFirstLevelAndUsesSourceTime(t *testing.T) {
	s, group := fixture(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"top.png", "sub/hidden.png"} {
		path := filepath.Join(dir, name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(png.Encode(f, image.NewRGBA(image.Rect(0, 0, 3, 4))), f.Close()); err != nil {
			t.Fatal(err)
		}
		when := time.Unix(1234567, 0)
		if err = os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.Import(t.Context(), group, dir)
	if err != nil {
		t.Fatal(err)
	}
	job := awaitJob(t, s, id)
	if job.State != "done" || job.Total != 1 || job.Result.(Result).Added != 1 {
		t.Fatalf("%+v", job)
	}
	card, err := s.gallery.Card(t.Context(), group)
	if err != nil || card.FileCount != 1 || card.Cover == nil {
		t.Fatalf("%+v %v", card, err)
	}
	detail, err := s.gallery.File(t.Context(), card.Cover.ID)
	if err != nil {
		t.Fatal(err)
	}
	created, err := time.Parse(time.RFC3339Nano, detail.CreatedAt)
	if err != nil || created.Unix() != 1234567 {
		t.Fatalf("created=%v, %v", created, err)
	}
	if _, err = os.Stat(filepath.Join(dir, "top.png")); err != nil {
		t.Fatal(err)
	}
}
func TestUploadDiskFullAndIdleWhileQueued(t *testing.T) {
	s, group := fixture(t)
	s.available = func(string) (uint64, error) { return 1 << 30, nil }
	entries := []Entry{{Name: "tiny.png", Size: 1}}
	m, err := s.Upload(t.Context(), group, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Receive(t.Context(), m.TaskID, 0, strings.NewReader("x"), nil); err == nil {
		t.Fatal("expected diskFull")
	}
	if job := awaitJob(t, s, m.TaskID); job.State != "failed" || job.Error.Code != "diskFull" {
		t.Fatalf("%+v", job)
	}
	s.Wait()
	s.idle = 40 * time.Millisecond
	// Hold the ingest lane to verify that a queued upload can expire and release temp files.
	wait := make(chan struct{})
	_, err = s.scheduler.Submit(tasks.Spec{Type: "import", Session: s.session.Path}, func(ctx context.Context, _ *tasks.Progress) (any, error) {
		select {
		case <-wait:
		case <-ctx.Done():
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(wait)
	s.available = func(string) (uint64, error) { return 2 << 30, nil }
	m, err = s.Upload(t.Context(), group, append(entries, entries...))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Receive(t.Context(), m.TaskID, 0, strings.NewReader("x"), nil); err != nil {
		t.Fatal(err)
	}
	job := awaitJob(t, s, m.TaskID)
	if job.State != "failed" || job.Error.Code != "interrupted" {
		t.Fatalf("%+v", job)
	}
	s.Wait()
	files, err := os.ReadDir(filepath.Join(s.session.Path, "temp"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temp cleanup %v, %v", files, err)
	}
}
