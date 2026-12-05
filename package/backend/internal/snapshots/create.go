package snapshots

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"prism/internal/media"
)

func selectedState(w *workingState, ids []string) (*Manifest, map[string]bool) {
	all := ids == nil
	sel := map[string]bool{}
	for _, id := range ids {
		sel[id] = true
	}
	if all {
		for id := range w.current.Groups {
			sel[id] = true
		}
		for id := range w.before.Groups {
			sel[id] = true
		}
	}
	m := emptyManifest()
	for id, g := range w.before.Groups {
		if !sel[id] {
			m.Groups[id] = g
		}
	}
	for id, g := range w.current.Groups {
		if sel[id] {
			m.Groups[id] = g
		}
	}
	for id, f := range w.before.Files {
		if !sel[f.GroupID] {
			m.Files[id] = f
		}
	}
	for id, f := range w.current.Files {
		if sel[f.GroupID] {
			m.Files[id] = f
		}
	}
	m.Gallery.Home = w.current.Gallery.Home
	// Shared preferences always go in. Keep the old settings of an unselected
	// deleted group if its subtree still exists in the result.
	for id := range m.Groups {
		if pref, ok := w.current.Gallery.Groups[id]; ok {
			m.Gallery.Groups[id] = pref
		} else if w.current.Groups[id] == nil {
			if pref, ok = w.before.Gallery.Groups[id]; ok {
				m.Gallery.Groups[id] = pref
			}
		}
	}
	return m, sel
}
func (s *Service) ValidateCreate(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return ErrGroups
	}
	w, err := s.working(ctx, true)
	if err != nil {
		return err
	}
	return validateSelection(w, ids)
}
func validateSelection(w *workingState, ids []string) error {
	for _, id := range ids {
		if !pathPart(id) || (w.before.Groups[id] == nil && w.current.Groups[id] == nil) {
			return ErrGroups
		}
	}
	target, _ := selectedState(w, ids)
	a, err := manifestEntries(w.before)
	if err != nil {
		return err
	}
	b, err := manifestEntries(target)
	if err != nil {
		return err
	}
	if compare(a, b, w.before, target).total == 0 {
		return ErrNothing
	}
	return nil
}

type stagedSnapshot struct {
	w           *workingState
	target      *Manifest
	paths       map[string]string
	selected    map[string]bool
	baseline    entries
	diff        delta
	changeCount int
	baseID      string
	pictures    []any
}
type mediaRevision struct {
	id, path, contentHash string
	revision              int64
}

func (s *Service) mediaBlob(ctx context.Context, root *os.Root, f *FileDocument) (string, error) {
	if !pathPart(f.GroupID) || !pathPart(f.StoredName) {
		return "", os.ErrInvalid
	}
	if s.gallery != nil {
		release, err := s.gallery.MediaReadLock(ctx)
		if err != nil {
			return "", err
		}
		defer release()
	}
	src, err := root.Open(filepath.FromSlash(mediaPath(f)))
	if err != nil {
		return "", err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != f.Size {
		return "", errors.New("media changed during snapshot")
	}
	hash, err := media.ContentHash(src, f.Size)
	if err != nil {
		return "", err
	}
	if hash != f.ContentHash {
		return "", errors.New("media content changed during snapshot")
	}
	return writeBlob(ctx, s.repoDir(), src, f.Size)
}
func (s *Service) stage(ctx context.Context, w *workingState, ids []string, blobs map[mediaRevision]string, progress func(int, int)) (*stagedSnapshot, error) {
	if _, err := finishCleanup(ctx, s.session); err != nil {
		return nil, err
	}
	if err := validateSelection(w, ids); err != nil {
		return nil, err
	}
	if _, err := openRepo(s.repoDir(), true); err != nil {
		return nil, err
	}
	m, sel := selectedState(w, ids)
	paths := maps.Clone(w.paths)
	for p := range paths {
		parts := strings.SplitN(p, "/", 3)
		if len(parts) == 3 && sel[parts[1]] {
			delete(paths, p)
		}
	}
	root, err := os.OpenRoot(filepath.Join(s.session.Path, "library"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	filesByGroup := map[string][]*FileDocument{}
	total := 0
	for _, id := range sortedKeys(m.Files) {
		f := m.Files[id]
		if sel[f.GroupID] {
			filesByGroup[f.GroupID] = append(filesByGroup[f.GroupID], f)
			total++
		}
	}
	done := 0
	write := func(path string, b []byte) error {
		hash, err := writeBlob(ctx, s.repoDir(), bytes.NewReader(b), int64(len(b)))
		if err == nil {
			paths[path] = hash
		}
		return err
	}
	for _, id := range sortedKeys(sel) {
		g := m.Groups[id]
		if g == nil {
			continue
		}
		raw, err := canonical(g)
		if err != nil {
			return nil, err
		}
		if err = write(groupDir(id)+"group.json", raw); err != nil {
			return nil, err
		}
		var lines bytes.Buffer
		for _, f := range filesByGroup[id] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			p := mediaPath(f)
			key := mediaRevision{f.ID, p, f.ContentHash, f.MetaRev}
			hash := blobs[key]
			if hash == "" {
				if prev := w.before.Files[f.ID]; prev != nil && prev.ContentHash == f.ContentHash && prev.MetaRev == f.MetaRev {
					hash = w.paths[mediaPath(prev)]
				}
			}
			if hash == "" {
				hash, err = s.mediaBlob(ctx, root, f)
				if err != nil {
					return nil, err
				}
				blobs[key] = hash
			}
			paths[p] = hash
			raw, err := canonical(f)
			if err != nil {
				return nil, err
			}
			lines.Write(raw)
			lines.WriteByte('\n')
			done++
			if progress != nil {
				progress(done, total)
			}
		}
		if err = write(groupDir(id)+"files.jsonl", lines.Bytes()); err != nil {
			return nil, err
		}
	}
	raw, err := canonical(m.Gallery)
	if err != nil {
		return nil, err
	}
	if err = write("gallery.json", raw); err != nil {
		return nil, err
	}
	all, err := manifestEntries(m)
	if err != nil {
		return nil, err
	}
	headEntries, err := manifestEntries(w.before)
	if err != nil {
		return nil, err
	}
	d := compare(headEntries, all, w.before, m)
	staged := &stagedSnapshot{w: w, target: m, paths: paths, selected: sel, baseline: all, diff: d, changeCount: d.total, baseID: w.head}
	prior := w.before
	priorPaths := w.paths
	var id, commit string
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT id,commit_hash FROM snapshots WHERE hidden=0 AND rtrim(created_at,'Z')<=rtrim(?,'Z') ORDER BY rtrim(created_at,'Z') DESC,id DESC LIMIT 1", time.Now().UTC().Format(time.RFC3339Nano)).Scan(&id, &commit)
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if id != w.head {
		previous := &workingState{hash: commit}
		if err = s.loadBase(previous); err != nil {
			return nil, err
		}
		prior = previous.before
		priorPaths = previous.paths
		a, err := manifestEntries(prior)
		if err != nil {
			return nil, err
		}
		staged.diff = compare(a, all, prior, m)
		staged.baseID = id
	}
	staged.pictures = previews(m, prior)
	staged.diff.details["files"] = changedTreePaths(priorPaths, paths)
	return staged, nil
}

// Create prepares immutable objects while ordinary writers can run, then
// publishes the commit under the exclusive gate. A busy gallery eventually
// completes the capture under that gate rather than starving indefinitely.
func (s *Service) Create(ctx context.Context, name string, groups []string, progress func(int, int), beginCommit ...func() error) (obj, error) {
	reused := map[mediaRevision]string{}
	for attempt := 0; ; attempt++ {
		exclusive := attempt >= 3
		lock := s.session.Shared
		if exclusive {
			lock = s.session.Exclusive
		}
		release, err := lock(ctx)
		if err != nil {
			return nil, err
		}
		w, err := s.working(ctx, true)
		if err != nil {
			release()
			return nil, err
		}
		staged, err := s.stage(ctx, w, groups, reused, progress)
		if err != nil {
			changed := w.version != s.session.Version()
			release()
			if changed && !exclusive && ctx.Err() == nil {
				continue
			}
			return nil, err
		}
		if !exclusive {
			release()
			release, err = s.session.Exclusive(ctx)
			if err != nil {
				return nil, err
			}
			if s.session.Version() != w.version {
				release()
				continue
			}
		}
		defer release()
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if len(beginCommit) > 0 && beginCommit[0] != nil {
			if err = beginCommit[0](); err != nil {
				return nil, err
			}
		}
		return s.publish(context.WithoutCancel(ctx), strings.TrimSpace(name), staged)
	}
}
func (s *Service) publish(ctx context.Context, name string, staged *stagedSnapshot) (obj, error) {
	repo, err := openRepo(s.repoDir(), false)
	if err != nil {
		return nil, err
	}
	w := staged.w
	meta := Metadata{ID: "s_" + uniqueID(), Name: name, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Source: "created"}
	hash, err := commitTree(repo, staged.paths, meta, w.hash)
	if err != nil {
		return nil, err
	}
	oldHead, err := repo.Reference(plumbing.HEAD, false)
	if err != nil {
		return nil, err
	}
	err = s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := saveRecord(ctx, tx, meta, hash, w.head, staged.baseID, staged.diff, staged.target, staged.pictures); err != nil {
			return err
		}
		if err := replaceBaseline(ctx, tx, staged.baseline, staged.selected); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO library_state(key,value) VALUES('snapshot.head',?)", meta.ID); err != nil {
			return err
		}
		if err := setRef(repo, meta.ID, hash); err != nil {
			return err
		}
		return setHead(repo, hash)
	})
	if err != nil {
		_ = repo.Storer.SetReference(oldHead)
		_ = repo.Storer.RemoveReference(plumbing.ReferenceName("refs/prism/snapshots/" + meta.ID))
		return nil, err
	}
	s.invalidate()
	return obj{"id": meta.ID, "changes": staged.changeCount}, nil
}
