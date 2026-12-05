package gallery

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/platform"
)

func filesFixture(t *testing.T) (*Service, string) {
	t.Helper()
	session, err := library.Open(t.Context(), t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	g := New(session, events.New())
	t.Cleanup(func() {
		if err := g.CloseFiles(); err != nil {
			t.Error(err)
		}
		if err := session.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	c, err := g.CreateGroup(t.Context(), "files")
	if err != nil {
		t.Fatal(err)
	}
	return g, c.ID
}
func fileContent(t *testing.T, content string) (string, media.Metadata) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := media.ContentHash(strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	return p, media.Metadata{Hash: hash, Kind: "image", Ext: "png", Width: 3, Height: 4, Tone: "#445566", Size: int64(len(content)), CreatedAt: time.Now(), Comfy: &media.Comfy{Positive: "Ｌong_Hair", Seed: "18446744073709551615"}}
}

func TestMoveFilesAndEditMetadata(t *testing.T) {
	ctx := t.Context()
	g, source := filesFixture(t)
	dest, err := g.CreateGroup(ctx, "destination")
	if err != nil {
		t.Fatal(err)
	}
	input, meta := fileContent(t, "source bytes")
	id, _, err := g.CommitFile(ctx, source, "a.png", input, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	other, otherMeta := fileContent(t, "existing bytes")
	if _, _, err := g.CommitFile(ctx, dest.ID, "a.png", other, "keep", otherMeta); err != nil {
		t.Fatal(err)
	}
	if err := g.MoveFiles(ctx, source, dest.ID, []string{id, "unknown"}); err == nil {
		t.Fatal("missing file should roll back the entire move")
	}
	if err := g.MoveFiles(ctx, source, dest.ID, []string{id}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"a.png": "existing bytes", "a(1).png": "source bytes"} {
		data, err := os.ReadFile(filepath.Join(g.session.Path, mediaDir(dest.ID), name))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(g.session.Path, mediaDir(source), "a.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old original still present: %v", err)
	}
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	prompt := "soft light"
	if err := g.SetFileMetadata(ctx, source, []string{id}, &at, nil); err == nil {
		t.Fatal("accepted an edit in the wrong group")
	}
	if err := g.SetFileMetadata(ctx, dest.ID, []string{id}, &at, &ComfyDetail{Positive: &prompt}); err != nil {
		t.Fatal(err)
	}
	file, err := g.File(ctx, id)
	if err != nil || file.Group.ID != dest.ID || file.Name != "a(1)" || file.Comfy == nil || file.Comfy.Positive == nil || *file.Comfy.Positive != prompt || file.CreatedAt != localTime(at.Format(time.RFC3339)) {
		t.Fatalf("file after edit: %+v, %v", file, err)
	}
}

func TestRecoverMoveAfterCommitBeforeRename(t *testing.T) {
	ctx := t.Context()
	g, source := filesFixture(t)
	dest, err := g.CreateGroup(ctx, "new owner")
	if err != nil {
		t.Fatal(err)
	}
	path, meta := fileContent(t, "staged original")
	id, _, err := g.CommitFile(ctx, source, "frame.png", path, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll(mediaDir(dest.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := (trashMove{id, source, "frame.png"}).stage(root); err != nil {
		t.Fatal(err)
	}
	if err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE files SET group_id=?,stored_name='frame(1).png' WHERE id=?", dest.ID, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := g.RecoverFiles(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := root.ReadFile(filepath.Join(mediaDir(dest.ID), "frame(1).png"))
	if err != nil || string(got) != "staged original" {
		t.Fatalf("recovered bytes %q, %v", got, err)
	}
}

func TestIndexCommitFailureDoesNotPublishReplacement(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	path, m := fileContent(t, "original")
	id, _, err := g.CommitFile(ctx, group, "frame.png", path, "keep", m)
	if err != nil {
		t.Fatal(err)
	}
	version := g.session.GroupVersion(group)
	path, m = fileContent(t, "replacement")
	failed := errors.New("cannot write index record")
	_, _, err = g.CommitIndexedFile(ctx, group, "frame.png", path, "overwrite", m, true, func(ctx context.Context, tx *sql.Tx, seq int64) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO index_records VALUES(?,'metadata','meta-1','now',?,0)`, seq, m.Hash); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) || g.session.GroupVersion(group) != version {
		t.Fatalf("replacement published after failed index commit: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(g.session.Path, mediaDir(group), "frame.png"))
	if err != nil || string(content) != "original" {
		t.Fatal(string(content), err)
	}
	if err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var size, indexes int
		if err := tx.QueryRowContext(ctx, "SELECT size, (SELECT count(*) FROM index_records) FROM files WHERE id=?", id).Scan(&size, &indexes); err != nil {
			return err
		}
		if size != len("original") || indexes != 0 {
			t.Errorf("after rollback: size=%d records=%d", size, indexes)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestFileConflictTagsAndRestore(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	before := g.bus.SubscribeDomain()
	defer before.Close()
	path, m := fileContent(t, "first")
	commit := func(policy string) string {
		t.Helper()
		id, overwritten, err := g.CommitFile(ctx, group, "Ｓnow.PNG", path, policy, m)
		if overwritten != (policy == "overwrite") {
			t.Fatalf("policy %s, overwritten=%v", policy, overwritten)
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := commit("keep")
	if got := commit("skip"); got != "" {
		t.Fatal(got)
	}
	duplicate := commit("keep")
	if duplicate == id {
		t.Fatal("duplicate did not get new ID")
	}
	f, err := g.File(ctx, duplicate)
	if err != nil || f.Name != "Ｓnow(1)" {
		t.Fatal(f, err)
	}
	covers := []string{id}
	if _, err = g.PatchGroup(ctx, group, nil, &covers); err != nil {
		t.Fatal(err)
	}
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO file_model_tags SELECT seq,'long hair','long_hair',0.75 FROM files WHERE id=?`, id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO index_records SELECT seq,'tagging','test',created_at,content_hash,0 FROM files WHERE id=?", id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	v := g.session.GroupVersion(group)
	tv := g.TagVersion()
	got, err := g.BatchTags(ctx, []string{id, id}, []string{"ＳNOW", "snow"}, []string{"long__hair"})
	if err != nil || !reflect.DeepEqual(got, []string{id}) {
		t.Fatal(got, err)
	}
	if g.session.GroupVersion(group) != v || g.TagVersion() == tv {
		t.Fatal("incorrect version change")
	}
	got, err = g.BatchTags(ctx, []string{id}, []string{"snow"}, []string{"long hair"})
	if err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	tags := []string{"Long Hair", "Lady", "lady"}
	note := "  Snow  "
	f, err = g.EditFile(ctx, id, FilePatch{UserTags: &tags, Note: &note})
	if err != nil || len(f.Tags) != 2 || f.Tags[0].Source != "model" || f.Note != "Snow" {
		t.Fatal(f, err)
	}
	if f.Cover == nil || f.Cover.Auto || f.Cover.Index != 0 {
		t.Fatal(f.Cover)
	}
	previous, err := g.BatchNotes(ctx, map[string]string{duplicate: "Snow"})
	if err != nil || previous[duplicate] != "" {
		t.Fatal(previous, err)
	}
	summary, err := g.Summary(ctx, []string{id, duplicate})
	if err != nil || summary.Notes.Common == nil || *summary.Notes.Common != "Snow" || len(summary.Tags) != 2 {
		t.Fatal(summary, err)
	}
	path, m = fileContent(t, "second")
	if updated := commit("overwrite"); updated != id {
		t.Fatal(updated)
	}
	f, err = g.File(ctx, id)
	if err != nil || f.Note != "Snow" || len(f.Tags) != 2 || f.Cover == nil || f.V != m.Hash[:12] {
		t.Fatal(f, err)
	}
	if n, err := g.DeleteFiles(ctx, []string{id}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err = g.File(ctx, id); err == nil {
		t.Fatal("deleted file found")
	}
	checkFTS := func(want int) {
		t.Helper()
		err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
			for _, query := range []string{"SELECT count(*) FROM fts_names WHERE fts_names MATCH 'snow'", "SELECT count(*) FROM fts_prompts WHERE fts_prompts MATCH 'hair'"} {
				var n int
				if err := tx.QueryRowContext(ctx, query).Scan(&n); err != nil {
					return err
				}
				if n != want {
					t.Fatalf("%s: %d, want %d", query, n, want)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	checkFTS(1)
	replacement := commit("keep")
	if replacement == id {
		t.Fatal("new ID reused")
	}
	if n, err := g.RestoreFiles(ctx, []string{id}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	f, err = g.File(ctx, id)
	if err != nil || f.Name != "Ｓnow(2)" || f.Comfy == nil || *f.Comfy.Seed != "18446744073709551615" || len(f.Tags) != 2 || f.Cover == nil || f.Cover.Auto {
		t.Fatal(f, err)
	}
	checkFTS(3)
	types := map[string]int{}
	for _, e := range before.Drain() {
		types[e.Kind] += e.Count
	}
	if types["filesAdded"] != 3 || types["filesDeleted"] != 1 || types["filesRestored"] != 1 {
		t.Fatal(types)
	}
}

func TestFileTransactionFailureAndInterruptedDeletion(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	path, meta := fileContent(t, "contents")
	id, _, err := g.CommitFile(ctx, group, "A.png", path, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "CREATE TRIGGER reject_delete BEFORE DELETE ON files BEGIN SELECT RAISE(ABORT,'fixture'); END")
		return err
	})
	sub := g.bus.SubscribeDomain()
	defer sub.Close()
	v := g.session.GroupVersion(group)
	if _, err = g.DeleteFiles(ctx, []string{id}); err == nil {
		t.Fatal("expected aborted delete")
	}
	if g.session.GroupVersion(group) != v || len(sub.Drain()) != 0 {
		t.Fatal("aborted transaction notified subscribers")
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := trashMove{id, group, "A.png"}
	if err = m.stage(root); err != nil {
		t.Fatal(err)
	}
	if err = g.RecoverFiles(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile(m.source())
	if err != nil || string(data) != "contents" {
		t.Fatal(string(data), err)
	}
	if _, err := root.Stat(m.path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestMediaHandleSurvivesOverwriteAndExpiredUndo(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	source, meta := fileContent(t, "old bytes")
	id, _, err := g.CommitFile(ctx, group, "stream.png", source, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	release, err := g.MediaReadLock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.OpenOriginal(g.session.Path, group, "stream.png")
	release()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	source, meta = fileContent(t, "new bytes")
	if _, _, err = g.CommitFile(ctx, group, "stream.png", source, "overwrite", meta); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil || string(data) != "old bytes" {
		t.Fatalf("stream changed during overwrite: %q, %v", data, err)
	}
	detail, err := g.File(ctx, id)
	if err != nil || detail.V != meta.Hash[:12] {
		t.Fatal(detail, err)
	}
	if _, err = g.DeleteFiles(ctx, []string{id}); err != nil {
		t.Fatal(err)
	}
	g.filesMu.Lock()
	g.trash[id].expires = time.Now().Add(-time.Minute)
	err = g.expire(false)
	g.filesMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := g.RestoreFiles(ctx, []string{id}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if _, err = os.Lstat(filepath.Join(g.session.Path, "trash", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestRecoverCommittedRestoreHardlink(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	path, meta := fileContent(t, "restored")
	id, _, err := g.CommitFile(ctx, group, "image(1).png", path, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	root := g.session.Path
	original := filepath.Join(root, mediaDir(group), "image(1).png")
	partial := original + ".prism-partial"
	if err = os.Rename(original, partial); err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(root, "trash", id)
	if err = os.Mkdir(trash, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(partial, filepath.Join(trash, "image.png")); err != nil {
		t.Fatal(err)
	}
	if err = media.Recover(ctx, root, g.session.Store); err != nil {
		t.Fatal(err)
	}
	if err = g.RecoverFiles(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil || string(data) != "restored" {
		t.Fatal(string(data), err)
	}
	if err = platform.CheckPrivateFile(original); err != nil {
		t.Fatal("restored bytes still have a second link:", err)
	}
	if _, err = os.Stat(trash); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestConflictsWithUntrackedFile(t *testing.T) {
	ctx := t.Context()
	g, group := filesFixture(t)
	dir := filepath.Join(g.session.Path, mediaDir(group))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manual := filepath.Join(dir, "Manual.png")
	if err := os.WriteFile(manual, []byte("placed by user"), 0600); err != nil {
		t.Fatal(err)
	}
	source, meta := fileContent(t, "uploaded")
	if id, _, err := g.CommitFile(ctx, group, "manual.PNG", source, "skip", meta); id != "" || err != nil {
		t.Fatal(id, err)
	}
	id, _, err := g.CommitFile(ctx, group, "manual.PNG", source, "keep", meta)
	if err != nil {
		t.Fatal(err)
	}
	d, err := g.File(ctx, id)
	if err != nil || d.Name != "manual(1)" {
		t.Fatal(d, err)
	}
	data, err := os.ReadFile(manual)
	if err != nil || string(data) != "placed by user" {
		t.Fatal(string(data), err)
	}
	id, overwritten, err := g.CommitFile(ctx, group, "manual.PNG", source, "overwrite", meta)
	if overwritten {
		t.Fatal("new registration counted as overwrite")
	}
	if err != nil || id == "" {
		t.Fatal(id, err)
	}
	data, err = os.ReadFile(manual)
	if err != nil || string(data) != "uploaded" {
		t.Fatal(string(data), err)
	}
	reserved := filepath.Join(dir, "folder.png")
	if err = os.Mkdir(reserved, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err = g.CommitFile(ctx, group, "folder.png", source, "overwrite", meta); err == nil {
		t.Fatal("overwrote a directory")
	}
	st, err := os.Lstat(reserved)
	if err != nil || !st.IsDir() {
		t.Fatal(st, err)
	}
}
