package snapshots

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"prism/internal/library"
	"prism/internal/media"
	"testing"
	"time"
)

// Set PRISM_TEST_100K to time a cold diff on the SQLite schema used in production.
func TestWorkingHundredThousand(t *testing.T) {
	if os.Getenv("PRISM_TEST_100K") != "1" {
		t.Skip("set PRISM_TEST_100K=1 for the working diff performance fixture")
	}
	ctx := t.Context()
	s, err := library.Open(ctx, t.TempDir(), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	mediaBytes := make([]byte, 123456)
	content, err := media.ContentHash(bytes.NewReader(mediaBytes), int64(len(mediaBytes)))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO groups(id,name,created_at,position) VALUES('g','photos','2026-01-01T00:00:00Z',0)"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
 INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
 SELECT printf('f_%06d',i),'g',printf('photo%d.jpg',i),printf('photo%d',i),'jpg','image',800,600,123456,?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',printf('photo%d.jpg',i) FROM n`, content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := New(s)
	start := time.Now()
	w, err := svc.working(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.diff.total != 100001 {
		t.Fatal(w.diff.total)
	}
	t.Logf("cold diff of 100,000 unsaved files: %s", time.Since(start))
	// Build a real commit without opening 100,000 originals. The repeated
	// media blob models a highly deduplicated synthetic gallery.
	repo, err := openRepo(svc.repoDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	put := func(p string, b []byte) {
		t.Helper()
		hash, err := writeBlob(ctx, svc.repoDir(), bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		paths[p] = hash
	}
	blob, err := writeBlob(ctx, svc.repoDir(), bytes.NewReader(mediaBytes), int64(len(mediaBytes)))
	if err != nil {
		t.Fatal(err)
	}
	m := w.current
	var lines bytes.Buffer
	for _, id := range sortedKeys(m.Files) {
		f := m.Files[id]
		raw, e := canonical(f)
		if e != nil {
			t.Fatal(e)
		}
		lines.Write(raw)
		lines.WriteByte('\n')
		paths[mediaPath(f)] = blob
	}
	put("groups/g/files.jsonl", lines.Bytes())
	raw, err := canonical(m.Groups["g"])
	if err != nil {
		t.Fatal(err)
	}
	put("groups/g/group.json", raw)
	raw, err = canonical(m.Gallery)
	if err != nil {
		t.Fatal(err)
	}
	put("gallery.json", raw)
	meta := Metadata{"s_" + uniqueID(), "perf", time.Now().UTC().Format(time.RFC3339Nano), "created"}
	commit, err := commitTree(repo, paths, meta, "")
	if err != nil {
		t.Fatal(err)
	}
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := recordSnapshot(ctx, tx, meta, commit, "", nil, m); err != nil {
			return err
		}
		if err := writeBaseline(ctx, tx, m); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO library_state VALUES('snapshot.head',?)", meta.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = setHead(repo, commit); err != nil {
		t.Fatal(err)
	}
	if err = setRef(repo, meta.ID, commit); err != nil {
		t.Fatal(err)
	}
	svc = New(s)
	start = time.Now()
	w, err = svc.working(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.diff.total != 0 {
		t.Fatal(w.diff.total)
	}
	t.Logf("cold diff of 100,000 unchanged files: %s", time.Since(start))
	start = time.Now()
	for range 1000000 {
		if _, err = svc.working(ctx); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("cached unchanged diff average: %s", time.Since(start)/1000000)
}
