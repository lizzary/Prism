package snapshots

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prism/internal/events"
	"prism/internal/library"
	"prism/internal/tasks"
)

// An archive can pass inspection and still contain damaged object data.
// Failed imports into a fresh library must leave no timeline or repository.
func TestImportRejectsDamagedObject(t *testing.T) {
	s, err := library.Open(t.Context(), t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	hash := strings.Repeat("a", 40)
	path := filepath.Join(t.TempDir(), "damaged.prsnap")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "snapshots.json", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	index := archiveIndex{Version: 1, Snapshots: []archiveSnapshot{{Metadata: Metadata{ID: "s_" + uniqueID(), CreatedAt: "2026-01-02T03:04:05Z", Source: "created"}, Tree: []archiveEntry{{"gallery.json", hash, "100644"}}}}}
	if err := json.MarshalWrite(w, index); err != nil {
		t.Fatal(err)
	}
	w, err = z.CreateHeader(&zip.FileHeader{Name: "objects/" + hash, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(w, "{}")
	if err = errors.Join(err, z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	svc := New(s)
	if _, err := svc.Inspect(t.Context(), path); err != nil {
		t.Fatalf("inspect: %v", err)
	}
	done := make(chan error, 1)
	jobs := tasks.New(1, events.New(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	h, err := jobs.SubmitTracked(tasks.Spec{Type: "snapshot-import"}, func(ctx context.Context, p *tasks.Progress) (any, error) {
		v, err := svc.Import(ctx, path, p)
		done <- err
		return v, err
	})
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done
	var invalid invalidArchive
	if err := <-done; !errors.As(err, &invalid) {
		t.Fatalf("import returned %v", err)
	}
	var count int
	if err := s.Store.Read(t.Context(), func(tx *sql.Tx) error { return tx.QueryRow("SELECT count(*) FROM snapshots").Scan(&count) }); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := os.Stat(filepath.Join(s.Path, "history")); !os.IsNotExist(err) {
		t.Fatal("invalid archive left history", err)
	}
}
