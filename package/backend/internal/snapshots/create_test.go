package snapshots

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"github.com/go-git/go-git/v5/plumbing"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/media"
)

func TestSelectiveSnapshotAndHistoryLifecycle(t *testing.T) {
	ctx := t.Context()
	session, err := library.Open(ctx, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close(context.Background()) })
	g := gallery.New(session, nil)
	svc := New(session, g)
	first, err := g.CreateGroup(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := g.CreateGroup(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	b := []byte("original media")
	hash, err := media.ContentHash(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	if err = os.WriteFile(source, b, 0600); err != nil {
		t.Fatal(err)
	}
	fid, _, err := g.CommitFile(ctx, first.ID, "photo.png", source, "keep", media.Metadata{Hash: hash, Kind: "image", Ext: "png", Width: 2, Height: 2, Size: int64(len(b)), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	// A metadata write between preparation and commit must be recaptured.
	edited := false
	progress := func(int, int) {
		if edited {
			return
		}
		edited = true
		err = session.Store.Write(ctx, func(tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, "UPDATE files SET note='concurrent edit' WHERE id=?", fid)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		session.Changed()
	}
	snap, err := svc.Create(ctx, "partial", []string{first.ID}, progress)
	if err != nil {
		t.Fatal(err)
	}
	firstID := snap["id"].(string)
	w, err := svc.working(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if w.before.Files[fid].Note != "concurrent edit" || w.before.Groups[second.ID] != nil || w.diff.total != 1 {
		t.Fatalf("incorrect partial baseline: %v, %v", w.before.Files[fid], w.diff.pending)
	}
	if err = svc.ValidateCreate(ctx, []string{first.ID}); !errors.Is(err, ErrNothing) {
		t.Fatalf("expected nothing for saved group: %v", err)
	}
	h, sz, stored, err := svc.LookupBlob(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(h)
	h.Close()
	if err != nil || string(got) != string(b) || sz != int64(len(b)) || stored != "photo.png" {
		t.Fatal(got, sz, stored, err)
	}
	snap, err = svc.Create(ctx, "next", []string{second.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	secondID := snap["id"].(string)
	// The process can exit between the two ref writes and SQLite COMMIT.
	// Only SQLite's committed timeline is published when the gallery reopens.
	repo, err := openRepo(svc.repoDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	ref1, err := repo.Reference(plumbing.ReferenceName("refs/prism/snapshots/"+firstID), false)
	if err != nil {
		t.Fatal(err)
	}
	ref2, err := repo.Reference(plumbing.ReferenceName("refs/prism/snapshots/"+secondID), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = setHead(repo, ref1.Hash().String()); err != nil {
		t.Fatal(err)
	}
	if err = setRef(repo, "s_orphan", ref2.Hash().String()); err != nil {
		t.Fatal(err)
	}
	if err = repo.Storer.RemoveReference(ref2.Name()); err != nil {
		t.Fatal(err)
	}
	if err = Reconcile(ctx, session); err != nil {
		t.Fatal(err)
	}
	head, err := repo.Head()
	if err != nil || head.Hash() != ref2.Hash() {
		t.Fatal(head, err)
	}
	if _, err = repo.Reference(ref2.Name(), false); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Reference("refs/prism/snapshots/s_orphan", false); !errors.Is(err, plumbing.ErrReferenceNotFound) {
		t.Fatal(err)
	}
	if _, err = svc.Hide(ctx, secondID, false); !errors.Is(err, ErrHead) {
		t.Fatal(err)
	}
	if clear, err := svc.Hide(ctx, firstID, false); clear || err != nil {
		t.Fatal(clear, err)
	}
	if err = svc.Unhide(ctx, firstID); err != nil {
		t.Fatal(err)
	}
	details, err := svc.Changes(ctx, firstID)
	if err != nil || !strings.Contains(strings.TrimSpace(toJSON(t, details)), hash) {
		t.Fatal(details, err)
	}
	if _, err = svc.Hide(ctx, firstID, false); err != nil {
		t.Fatal(err)
	}
	if clear, err := svc.Hide(ctx, secondID, false); clear || !errors.Is(err, ErrLast) {
		t.Fatalf("unconfirmed history deletion: cleared=%v err=%v", clear, err)
	}
	if clear, err := svc.Hide(ctx, secondID, true); !clear || err != nil {
		t.Fatal(clear, err)
	}
	if _, err = os.Stat(svc.repoDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	w, err = svc.working(ctx)
	if err != nil || w.head != "" || w.diff.total < 3 {
		t.Fatal(w, err)
	}
}
func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := canonical(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPendingGroupCovers(t *testing.T) {
	old, now := emptyManifest(), emptyManifest()
	old.Groups["old"] = &GroupDocument{ID: "old"}
	now.Groups["new"] = &GroupDocument{ID: "new"}
	now.Groups["manual"] = &GroupDocument{ID: "manual", Covers: []string{"chosen"}}
	add := func(m *Manifest, id, group, kind, at string) {
		m.Files[id] = &FileDocument{ID: id, GroupID: group, Kind: kind, ImportedAt: at, ContentHash: "hash-" + id}
	}
	add(now, "new-video", "new", "video", "2026-12-05T00:00:00Z")
	add(now, "older-image", "new", "image", "2026-12-04T00:00:00Z")
	add(now, "tie-a", "new", "image", "2026-12-04T00:00:00.1Z")
	add(now, "tie-b", "new", "image", "2026-12-04T00:00:00.1Z")
	add(now, "chosen", "manual", "image", "2025-01-01T00:00:00Z")
	add(now, "latest", "manual", "image", "2026-01-01T00:00:00Z")
	add(old, "old-video", "old", "video", "2026-12-04T00:00:00Z")
	add(old, "last-video", "old", "video", "2026-12-04T00:00:00.1Z")
	before, err := manifestEntries(old)
	if err != nil {
		t.Fatal(err)
	}
	after, err := manifestEntries(now)
	if err != nil {
		t.Fatal(err)
	}
	d := compare(before, after, old, now)
	want := map[string]string{"new": "tie-b", "manual": "chosen", "old": "last-video"}
	check := func(row obj) {
		t.Helper()
		id := row["id"].(string)
		f, ok := row["cover"].(obj)
		if !ok || f["id"] != want[id] || f["contentHash"] != "hash-"+want[id] {
			t.Fatalf("incorrect cover for %s: %v", id, row)
		}
	}
	pending := d.pending["groups"].([]obj)
	if len(pending) != len(want) {
		t.Fatal(pending)
	}
	for _, row := range pending {
		check(row)
	}
	for _, block := range d.details["groups"].([]obj) {
		if block["kind"] == "group" {
			for _, row := range block["items"].([]obj) {
				check(row)
			}
		}
	}
}

func TestSnapshotOverwriteOutsideHashSamples(t *testing.T) {
	ctx := t.Context()
	session, err := library.Open(ctx, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close(context.Background())
	g := gallery.New(session, nil)
	svc := New(session, g)
	group, err := g.CreateGroup(ctx, "video")
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 2<<20)
	contentHash, err := media.ContentHash(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "source")
	m := media.Metadata{Hash: contentHash, Kind: "video", Ext: "mp4", Size: int64(len(data)), CreatedAt: time.Now()}
	var previous string
	for i := range 2 {
		data[65537] = byte(i)
		h, err := media.ContentHash(bytes.NewReader(data), m.Size)
		if err != nil || h != contentHash {
			t.Fatal("expected equal sample hashes", err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		id, _, err := g.CommitFile(ctx, group.ID, "video.mp4", path, "overwrite", m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.Create(ctx, "", []string{group.ID}, nil)
		if err != nil {
			t.Fatal(err)
		}
		w, err := svc.working(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		blob := w.paths[mediaPath(w.before.Files[id])]
		if blob == previous {
			t.Fatal("overwrite reused the old Git blob")
		}
		previous = blob
		repo, err := openRepo(svc.repoDir(), false)
		if err != nil {
			t.Fatal(err)
		}
		r, _, err := readBlob(repo, blob)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(saved, data) {
			t.Fatal("incorrect snapshot media", err)
		}
	}
}
