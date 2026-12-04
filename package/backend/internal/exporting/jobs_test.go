package exporting

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/tasks"
)

func transferFixture(t *testing.T) (*Jobs, Entry, string) {
	t.Helper()
	ctx := context.Background()
	session, err := library.Open(ctx, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	jobs := NewJobs(session, tasks.New(2, bus, nil), gallery.New(session, bus))
	t.Cleanup(func() {
		if err := errors.Join(jobs.scheduler.Shutdown(ctx), jobs.Close(), session.Close(ctx)); err != nil {
			t.Error(err)
		}
	})
	dir := filepath.Join(session.Path, "library", "groups", "g", "files")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dir, "source.png")
	if err = os.WriteFile(original, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := Entry{ID: "f", GroupID: "g", GroupName: "分组名", StoredName: "source.png", Hash: "abc", RelPath: "photo.png", Size: 7}
	err = session.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO groups(id,name,created_at,position) VALUES('g','分组名','2024-01-01',0)"); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name) VALUES('f','g','source.png','source','png','image',1,1,7,'abc','2024-01-01','2024-01-01','source')")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return jobs, entry, original
}

func doneTransfer(t *testing.T, j *Jobs, id string) tasks.Task {
	t.Helper()
	limit := time.Now().Add(5 * time.Minute)
	for time.Now().Before(limit) {
		for _, task := range j.scheduler.Snapshot() {
			if task.ID == id && task.FinishedAt != nil {
				return task
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task timed out")
	return tasks.Task{}
}

func TestExportConflictsAndLongPath(t *testing.T) {
	j, entry, original := transferFixture(t)
	stamp := time.Date(2024, 6, 5, 4, 3, 2, 0, time.UTC)
	if err := os.Chtimes(original, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"keep", "skip", "overwrite"} {
		t.Run(policy, func(t *testing.T) {
			out := t.TempDir()
			sub := strings.Repeat("long-directory-0123456789/", 10)
			dir := filepath.Join(out, filepath.FromSlash(sub))
			if len(dir) <= 260 {
				t.Fatal("fixture too short")
			}
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "photo.png"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			a, b, missing := entry, entry, entry
			a.RelPath = sub + "photo.png"
			b.RelPath = sub + "photo(1).png"
			missing.ID = "gone"
			missing.RelPath = sub + "gone.png"
			id, err := j.Export(out, policy, 3, func(context.Context) ([]Entry, error) { return []Entry{a, b, missing}, nil })
			if err != nil {
				t.Fatal(err)
			}
			task := doneTransfer(t, j, id)
			if task.State != "done" {
				t.Fatalf("task: %+v", task)
			}
			result := task.Result.(transferResult)
			if (policy == "skip" && result.Files != 1) || (policy != "skip" && result.Files != 2) || result.Bytes != result.Files*7 || result.Skipped+result.Files != 3 {
				t.Fatal(result)
			}
			for name, body := range map[string]string{"photo.png": "old", "photo(1).png": "content", "photo(2).png": "content"} {
				if policy == "overwrite" && name == "photo.png" {
					body = "content"
				}
				file := filepath.Join(dir, name)
				data, err := os.ReadFile(file)
				if name == "photo(2).png" && policy != "keep" {
					if !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("unexpected %s: %v", file, err)
					}
					continue
				}
				if err != nil || string(data) != body {
					t.Fatalf("%s content=%q err=%v", name, data, err)
				}
				if body == "content" {
					info, err := os.Stat(file)
					if err != nil || !info.ModTime().Equal(stamp) {
						t.Fatalf("mtime=%v err=%v", info, err)
					}
				}
			}
		})
	}
}

func TestPackedDownloadLifecycle(t *testing.T) {
	j, e, _ := transferFixture(t)
	b := e
	b.ID = "removed"
	b.RelPath = "removed.png"
	id, err := j.Pack([]Entry{e, b}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	task := doneTransfer(t, j, id)
	if task.State != "done" {
		t.Fatal(task)
	}
	result := task.Result.(transferResult)
	if result.Files != 1 || result.Skipped != 1 || result.URL != "/api/downloads/"+id || !strings.HasPrefix(result.Name, "Prism-分组名-") {
		t.Fatal(result)
	}
	for range 2 {
		f, _, err := j.OpenDownload(id)
		if err != nil {
			t.Fatal(err)
		}
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(f, info.Size())
		if err != nil || len(r.File) != 1 || r.File[0].Method != zip.Store || r.File[0].Name != e.RelPath {
			t.Fatalf("zip=%v err=%v", r, err)
		}
		rc, err := r.File[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		if err != nil || string(body) != "content" {
			t.Fatalf("body=%q err=%v", body, err)
		}
		rc.Close()
		f.Close()
	}
	j.mu.Lock()
	a := j.archives[id]
	a.expires = time.Now().Add(-time.Second)
	a.timer.Reset(time.Millisecond)
	j.mu.Unlock()
	if _, _, err := j.OpenDownload(id); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	path := filepath.Join(j.session.Path, "temp", id+".zip")
	limit := time.Now().Add(2 * time.Second)
	for time.Now().Before(limit) {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expired archive still on disk")
}

func TestCanceledExportReportsCommittedFiles(t *testing.T) {
	j, e, _ := transferFixture(t)
	out := t.TempDir()
	entries := make([]Entry, 512)
	for i := range entries {
		entries[i] = e
		entries[i].RelPath = strconv.Itoa(i) + ".png"
	}
	id, err := j.Export(out, "keep", len(entries), func(context.Context) ([]Entry, error) { return entries, nil })
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task := j.scheduler.Snapshot()[0]
		if task.Processed > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := j.scheduler.Cancel(id); err != nil {
		t.Fatal(err)
	}
	task := doneTransfer(t, j, id)
	files, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	r := task.Result.(transferResult)
	if task.State != "canceled" || len(files) == 0 || len(files) == len(entries) || r.Files != int64(len(files)) || r.Bytes != 7*r.Files {
		t.Fatalf("%d files left after cancellation: %+v", len(files), task)
	}
}

func TestPackedZIP64SystemExtraction(t *testing.T) {
	if os.Getenv("PRISM_TEST_ZIP64") != "1" {
		t.Skip("set PRISM_TEST_ZIP64=1 for the 5 GiB system extraction check")
	}
	j, e, src := transferFixture(t)
	const size int64 = 5<<30 + 17
	if err := os.Truncate(src, size); err != nil {
		t.Fatal(err)
	}
	// A second, small entry lies beyond the ZIP32 offset boundary.
	second := e
	second.ID = "f2"
	second.RelPath = "tail.png"
	path := filepath.Join(filepath.Dir(src), "tail.png")
	if err := os.WriteFile(path, []byte("tail"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.session.Store.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name) SELECT 'f2',group_id,'tail.png','tail',ext,kind,width,height,4,content_hash,created_at,imported_at,'tail' FROM files WHERE id='f'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	id, err := j.Pack([]Entry{e, second}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	task := doneTransfer(t, j, id)
	if task.State != "done" || task.Result.(transferResult).Bytes != size+4 {
		t.Fatal(task)
	}
	file, _, err := j.OpenDownload(id)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := file.Name()
	file.Close()
	out := t.TempDir()
	cmd := exec.Command("tar", "-xf", zipPath, "-C", out)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("system extraction: %v %s", err, log)
	}
	hash := func(path string) []byte {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if n, err := io.Copy(h, f); err != nil || n != size {
			t.Fatalf("hash: %d %v", n, err)
		}
		return h.Sum(nil)
	}
	if !bytes.Equal(hash(src), hash(filepath.Join(out, e.RelPath))) {
		t.Fatal("large file digest mismatch")
	}
	if tail, err := os.ReadFile(filepath.Join(out, second.RelPath)); err != nil || string(tail) != "tail" {
		t.Fatal("invalid trailing file", err)
	}
}
