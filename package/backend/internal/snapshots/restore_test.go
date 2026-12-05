package snapshots

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prism/internal/library"
	"prism/internal/media"
)

const restoreDate = "2026-10-15T08:00:00Z"

func TestLoadSampleCollisionAndPendingPlacement(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	s, err := library.Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	snapshotSQL(t, s, "INSERT INTO groups(id,name,created_at,position) VALUES('g_first','video',?,0)", restoreDate)
	path := filepath.Join(dir, "library", "groups", "g_first", "files")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	original := bytes.Repeat([]byte{'x'}, 2<<20)
	different := bytes.Clone(original)
	different[64<<10] = 'y' // just beyond sample zero
	hash, err := media.ContentHash(bytes.NewReader(original), int64(len(original)))
	if err != nil {
		t.Fatal(err)
	}
	alias, err := media.ContentHash(bytes.NewReader(different), int64(len(different)))
	if err != nil || alias != hash {
		t.Fatal("expected sample collision")
	}
	p := filepath.Join(path, "video.mp4")
	if err := os.WriteFile(p, original, 0600); err != nil {
		t.Fatal(err)
	}
	snapshotSQL(t, s, `INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
	VALUES('f','g_first','video.mp4','video','mp4','video',2,2,?,?,?,?,'video.mp4')`, len(original), hash, restoreDate, restoreDate)
	svc := New(s)
	snap, err := svc.Create(ctx, "first", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := snap["id"].(string)
	if err := os.WriteFile(p, different, 0600); err != nil {
		t.Fatal(err)
	}
	snapshotSQL(t, s, "UPDATE files SET meta_rev=meta_rev+1")
	if err := svc.Load(ctx, id); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("wrong original after load: %v", err)
		}
	}
	check()

	// Simulate an old placement journal and a missing final name at restart.
	// Its sampled hash matches the target even though the bytes differ.
	if err := os.WriteFile(p+media.PartialSuffix, different, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	snapshotSQL(t, s, "INSERT INTO library_state VALUES('snapshot.loading',?)", id)
	if err = s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	s, err = library.OpenWithRecovery(ctx, dir, 1, Recover)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	if err = media.Recover(ctx, dir, s.Store); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err = os.Stat(p + media.PartialSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale placement survived: %v", err)
	}
}

func TestLoadCaseOnlyRename(t *testing.T) {
	ctx := t.Context()
	s, err := library.Open(ctx, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	_, late := restoreFixture(t, s)
	dir := filepath.Join(s.Path, "library", "groups", "g_first", "files")
	original := filepath.Join(dir, "one.png")
	if err = os.Rename(original, filepath.Join(dir, "tmp")); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(dir, "tmp"), filepath.Join(dir, "ONE.png")); err != nil {
		t.Fatal(err)
	}
	snapshotSQL(t, s, "UPDATE files SET stored_name='ONE.png' WHERE id='f_one'")
	svc := New(s)
	changed, err := svc.Create(ctx, "uppercase", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ id, name string }{{late, "one.png"}, {changed["id"].(string), "ONE.png"}} {
		if err = svc.Load(ctx, step.id); err != nil {
			t.Fatal(err)
		}
		items, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range items {
			if entry.Name() == step.name {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing exact spelling %q in %v", step.name, items)
		}
	}
}

func TestRestorePrunesOnlyUnusableEmbeddings(t *testing.T) {
	ctx := t.Context()
	s, err := library.Open(ctx, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	_, _ = restoreFixture(t, s)
	snapshotSQL(t, s, `INSERT INTO index_records SELECT seq,'embedding','siglip2-base',?,content_hash,0 FROM files;
	INSERT INTO embeddings SELECT seq,'siglip2-base',content_hash,imported_at FROM files;
	INSERT INTO vec_siglip2_base(rowid,embedding) SELECT seq,zeroblob(3072) FROM files WHERE id='f_two'`, restoreDate)
	svc := New(s)
	snap, err := svc.Create(ctx, "with index records", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Load(ctx, snap["id"].(string)); err != nil {
		t.Fatal(err)
	}
	err = s.Store.Read(ctx, func(tx *sql.Tx) error {
		var kept string
		if err := tx.QueryRowContext(ctx, `SELECT group_concat(f.id) FROM index_records r JOIN files f ON r.file_seq=f.seq WHERE r.kind='embedding'`).Scan(&kept); err != nil {
			return err
		}
		if kept != "f_two" {
			t.Errorf("kept embedding records: %q", kept)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStreamVerificationUsesGallerySamples(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	repo, err := openRepo(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	buf := bytes.Repeat([]byte("example"), 400001)
	size := int64(len(buf))
	hash, err := writeBlob(t.Context(), dir, bytes.NewReader(buf), size)
	if err != nil {
		t.Fatal(err)
	}
	content, err := media.ContentHash(bytes.NewReader(buf), size)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyMediaBlob(repo, hash, &FileDocument{Size: size, ContentHash: content}); err != nil {
		t.Fatal(err)
	}
	if err = verifyMediaBlob(repo, hash, &FileDocument{Size: size, ContentHash: strings.Repeat("0", 64)}); err == nil {
		t.Fatal("accepted mismatched manifest hash")
	}
}

func snapshotSQL(t *testing.T, s *library.Session, query string, args ...any) {
	t.Helper()
	if err := s.Store.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.ExecContext(t.Context(), query, args...); return err }); err != nil {
		t.Fatal(err)
	}
	s.Changed()
}
func restoreFixture(t *testing.T, s *library.Session) (early, late string) {
	t.Helper()
	svc := New(s)
	hash := func(content string) string {
		h, err := media.ContentHash(strings.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	snapshotSQL(t, s, `INSERT INTO groups(id,name,created_at,position) VALUES('g_first','drawing',?,0)`, restoreDate)
	snapshotSQL(t, s, `INSERT INTO color_configs VALUES('cfg','g_first','Palette',0);
	INSERT INTO color_groups VALUES('red','cfg','Red','#ff0000',0);
	UPDATE groups SET active_config_id='cfg'`)
	snapshotSQL(t, s, `INSERT INTO files(seq,id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
	VALUES(1,'f_one','g_first','one.png','One','png','image',2,2,5,?,?,?,'one.png')`, hash("early"), restoreDate, restoreDate)
	snapshotSQL(t, s, `INSERT INTO group_covers VALUES('g_first',1,0);
	INSERT INTO file_colors VALUES(1,'cfg','red');
	INSERT INTO file_user_tags VALUES(1,'early','Early',0);
	INSERT INTO file_model_tags VALUES(1,'model','Model',0.99);
	INSERT INTO file_hidden_tags VALUES(1,'model');
	INSERT INTO file_comfy(file_seq,positive) VALUES(1,'sample prompt');
	INSERT INTO gallery_prefs VALUES('home.view','{"page":1}');
	INSERT INTO group_prefs(group_id,board) VALUES('g_first','{"pin":1}');
	INSERT INTO mcp_keys VALUES('k','Key','hash','0000','2020-01-01',NULL,0,'[]');
	INSERT INTO mcp_key_groups VALUES('k','g_first');`)
	path := filepath.Join(s.Path, "library", "groups", "g_first", "files")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	save := func(name string) string {
		v, err := svc.Create(t.Context(), name, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v["id"].(string)
	}
	if err := os.WriteFile(filepath.Join(path, "one.png"), []byte("early"), 0600); err != nil {
		t.Fatal(err)
	}
	early = save("early")
	snapshotSQL(t, s, "UPDATE files SET size=4,content_hash=?,note='late' WHERE id='f_one'", hash("late"))
	snapshotSQL(t, s, `INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
	VALUES('f_two','g_first','two.png','Two','png','image',2,2,3,?,?,?,'two.png')`, hash("two"), restoreDate, restoreDate)
	snapshotSQL(t, s, `UPDATE file_user_tags SET key='later',label='Later';
	DELETE FROM file_colors;
	DELETE FROM group_covers;
	INSERT INTO group_covers SELECT 'g_first',seq,0 FROM files WHERE id='f_two';
	UPDATE color_groups SET color='#0000ff';
	UPDATE group_prefs SET board='{"pin":2}';
	UPDATE gallery_prefs SET value='{"page":2}'`)
	if err := os.WriteFile(filepath.Join(path, "one.png"), []byte("late"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "two.png"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	late = save("late")
	return early, late
}

func assertLoaded(t *testing.T, s *library.Session, id, content string) {
	t.Helper()
	p := filepath.Join(s.Path, "library", "groups", "g_first", "files")
	b, err := os.ReadFile(filepath.Join(p, "one.png"))
	if err != nil || string(b) != content {
		t.Fatalf("original %q, %v", b, err)
	}
	b, err = os.ReadFile(filepath.Join(p, "two.png"))
	if content == "early" && !errors.Is(err, os.ErrNotExist) || content == "late" && (err != nil || string(b) != "two") {
		t.Fatalf("second original %q, %v", b, err)
	}
	if err := s.Store.Read(t.Context(), func(tx *sql.Tx) error {
		head, err := headID(t.Context(), tx)
		if err != nil {
			return err
		}
		if head != id {
			t.Errorf("head %q expected %q", head, id)
		}
		var pending, keys, names, prompts int
		err = tx.QueryRow(`SELECT (SELECT count(*) FROM library_state WHERE key='snapshot.loading'),(SELECT count(*) FROM mcp_key_groups),(SELECT count(*) FROM fts_names WHERE fts_names MATCH 'one'),(SELECT count(*) FROM fts_prompts WHERE fts_prompts MATCH 'sample')`).Scan(&pending, &keys, &names, &prompts)
		if err != nil {
			return err
		}
		if pending != 0 || keys != 1 || names != 1 || prompts != 1 {
			t.Fatalf("marker=%d keys=%d names=%d prompts=%d", pending, keys, names, prompts)
		}
		db, err := capture(t.Context(), tx)
		if err != nil {
			return err
		}
		entries, err := manifestEntries(db)
		if err != nil {
			return err
		}
		baseline, err := baselineEntries(t.Context(), tx)
		if err != nil {
			return err
		}
		if len(entries) != len(baseline) {
			t.Fatalf("current entries %d baseline %d", len(entries), len(baseline))
		}
		for key, v := range entries {
			if v != baseline[key] {
				t.Fatalf("state differs from target baseline at %s", key)
			}
		}
		g := db.Groups["g_first"]
		f := db.Files["f_one"]
		if content == "early" && (g.Covers[0] != "f_one" || g.Configs[0].Colors[0].Color != "#ff0000" || len(f.Relations["file_colors"]) != 1 || *db.Gallery.Groups[g.ID].Board != `{"pin":1}` || db.Gallery.Home["home.view"] != `{"page":1}` || f.Relations["file_user_tags"][0][0] != "early") {
			t.Fatalf("early snapshot metadata differs: %#v", db)
		}
		if content == "late" && (g.Covers[0] != "f_two" || g.Configs[0].Colors[0].Color != "#0000ff" || len(f.Relations["file_colors"]) != 0 || f.Note != "late" || f.Relations["file_user_tags"][0][0] != "later") {
			t.Fatalf("late snapshot metadata differs: %#v", db)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLoadInterruptedProcess(t *testing.T) {
	ctx := t.Context()
	if dir := os.Getenv("PRISM_SNAPSHOT_CRASH_DIR"); dir != "" {
		s, err := library.Open(ctx, dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		// Leave a deterministic window after file replacement. The trigger is
		// connection-local and disappears with the killed writer.
		snapshotSQL(t, s, `CREATE TEMP TRIGGER delay_head BEFORE UPDATE ON library_state WHEN NEW.key='snapshot.head' BEGIN
		SELECT sum(n) FROM (WITH RECURSIVE delay(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM delay WHERE n<100000000) SELECT n FROM delay); END;`)
		if err = New(s).Load(ctx, os.Getenv("PRISM_SNAPSHOT_CRASH_ID")); err != nil {
			t.Fatal(err)
		}
		t.Fatal("writer completed before test interrupted it")
	}
	dir := t.TempDir()
	s, err := library.Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	early, late := restoreFixture(t, s)
	if err = s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLoadInterruptedProcess$")
	cmd.Env = append(os.Environ(), "PRISM_SNAPSHOT_CRASH_DIR="+dir, "PRISM_SNAPSHOT_CRASH_ID="+early)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	defer func() {
		if !killed {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, _ := os.ReadFile(filepath.Join(dir, "library", "groups", "g_first", "files", "one.png"))
		if string(data) == "early" {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			killed = true
			t.Fatalf("writer did not replace original: %s", output.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	killed = true
	s, err = library.OpenWithRecovery(ctx, dir, 1, Recover)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	assertLoaded(t, s, early, "early")
	svc := New(s)
	if err = svc.Load(ctx, early); err != nil {
		t.Fatal(err)
	}
	if err = svc.Load(ctx, late); err != nil {
		t.Fatal(err)
	}
	assertLoaded(t, s, late, "late")
	if err = s.Store.Read(ctx, func(tx *sql.Tx) error {
		var adds, dels, total int
		if err := tx.QueryRow("SELECT added,removed,files FROM activity_days WHERE day=?", time.Now().Format(time.DateOnly)).Scan(&adds, &dels, &total); err != nil {
			return err
		}
		if adds != 1 || dels != 1 || total != 2 {
			t.Errorf("activity added=%d removed=%d files=%d", adds, dels, total)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
