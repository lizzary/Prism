package snapshots

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/platform"
	"prism/internal/stats"
	"prism/internal/store"
)

// Load owns the exclusive gallery gate. Once replacement begins, a disconnected
// HTTP client cannot strand the session halfway through a restore.
func (s *Service) Load(ctx context.Context, id string, after ...func(context.Context) error) error {
	ctx = context.WithoutCancel(ctx)
	release, err := s.session.Exclusive(ctx)
	if err != nil {
		return err
	}
	defer release()
	if s.gallery != nil {
		// Finish any committed upload whose final rename was interrupted.
		unlock, err := s.gallery.MediaReadLock(ctx)
		if err != nil {
			return err
		}
		unlock()
	}
	if err := applySnapshot(ctx, s.session, id); err != nil {
		return err
	}
	s.invalidate()
	for _, fn := range after {
		if err := fn(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Recover is the callback for library.OpenWithRecovery. The session has not
// been exposed to any readers or background workers at this point.
func Recover(ctx context.Context, s *library.Session, id string) error {
	if err := stats.Backfill(ctx, s); err != nil {
		return err
	}
	return applySnapshot(ctx, s, id)
}

func applySnapshot(ctx context.Context, s *library.Session, id string) error {
	var current *Manifest
	var commit, head, pending string
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM library_state WHERE key='snapshot.loading'),'')`).Scan(&pending); err != nil {
			return err
		}
		if pending != "" && pending != id {
			return fmt.Errorf("snapshot %s must finish loading first", pending)
		}
		if err = tx.QueryRowContext(ctx, `SELECT commit_hash FROM snapshots WHERE id=? AND hidden=0`, id).Scan(&commit); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT commit_hash FROM snapshots WHERE id=(SELECT value FROM library_state WHERE key='snapshot.head')),'')`).Scan(&head); err != nil {
			return err
		}
		current, err = capture(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	repo, err := openRepo(filepath.Join(s.Path, "history"), false)
	if err != nil {
		return err
	}
	paths, err := treeFiles(repo, commit)
	if err != nil {
		return err
	}
	target, err := readManifest(repo, paths)
	if err != nil {
		return err
	}
	if err = validateManifest(target, paths); err != nil {
		return err
	}
	if err = checkRestoreDirs(s.Path, current, target); err != nil {
		return err
	}
	var basePaths map[string]string
	if head != "" {
		basePaths, err = treeFiles(repo, head)
		if err != nil {
			return err
		}
	}
	existing := make(map[string]*FileDocument, len(current.Files))
	for _, f := range current.Files {
		if !safeComponent(f.GroupID) || !safeComponent(f.StoredName) {
			return fmt.Errorf("invalid local media path for %q", f.ID)
		}
		existing[mediaPath(f)] = f
	}
	var replacements []*FileDocument
	var onDisk map[string]bool
	var partials map[string][]string
	if pending != "" {
		onDisk, partials, err = inspectRestoreFiles(s.Path, target)
		if err != nil {
			return err
		}
	}
	for _, f := range target.Files {
		name := mediaPath(f)
		old := existing[name]
		if old != nil && old.ContentHash == f.ContentHash && old.Size == f.Size && basePaths[name] == paths[name] && (pending == "" || onDisk[name] && len(partials[store.FoldName(name)]) == 0) {
			if old.ID == f.ID && old.MetaRev == f.MetaRev {
				continue
			}
			// A large original is identified by samples. An overwrite which
			// touched only the gaps can share its content hash with the target.
			equal, err := matchesOriginal(s.Path, f, paths[name])
			if err != nil {
				return err
			}
			if equal {
				continue
			}
		}
		if err = verifyMediaBlob(repo, paths[name], f); err != nil {
			return err
		}
		replacements = append(replacements, f)
	}
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO library_state(key,value) VALUES('snapshot.loading',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.MarkRestorePending(true)
	if err = restoreMedia(s.Path, repo, current, target, replacements, paths); err != nil {
		return err
	}
	// A later startup media sweep uses the sampled content hash. It must
	// never promote a stale staged upload over the exact Git bytes.
	if len(partials) > 0 {
		root, err := os.OpenRoot(s.Path)
		if err != nil {
			return err
		}
		defer root.Close()
		for _, paths := range partials {
			for _, name := range paths {
				if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := restoreRows(ctx, tx, current, target); err != nil {
			return err
		}
		if err := writeBaseline(ctx, tx, target); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_state(key,value) VALUES('snapshot.head',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM library_state WHERE key='snapshot.loading'"); err != nil {
			return err
		}
		// If the process exits before COMMIT, the original marker remains.
		// Replaying uses SQLite's old head and rewrites the Git reference.
		return setHead(repo, commit)
	})
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(current.Groups)+len(target.Groups))
	for id := range current.Groups {
		ids = append(ids, id)
	}
	for id := range target.Groups {
		ids = append(ids, id)
	}
	s.Changed(ids...)
	s.MarkRestorePending(false)
	return nil
}

// Inspect only during replay. The process might have died between placement
// of media files and the corresponding database commit.
func inspectRestoreFiles(dir string, target *Manifest) (map[string]bool, map[string][]string, error) {
	present := map[string]bool{}
	partials := map[string][]string{}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	for group := range target.Groups {
		prefix := groupDir(group) + "files/"
		entries, err := fs.ReadDir(root.FS(), "library/"+strings.TrimSuffix(prefix, "/"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			p := prefix + e.Name()
			if original, ok := strings.CutSuffix(p, media.PartialSuffix); ok {
				key := store.FoldName(original)
				partials[key] = append(partials[key], filepath.FromSlash("library/"+p))
			} else {
				present[p] = true
			}
		}
	}
	return present, partials, nil
}

func matchesOriginal(dir string, doc *FileDocument, hash string) (bool, error) {
	f, err := media.OpenOriginal(dir, doc.GroupID, doc.StoredName)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", doc.Size)
	n, err := io.Copy(h, f)
	return n == doc.Size && hex.EncodeToString(h.Sum(nil)) == hash, err
}

func checkRestoreDirs(dir string, manifests ...*Manifest) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// In particular, a redirected group must never give a deletion access
	// to another group, the database or the object's history.
	for _, name := range []string{"library", "library/groups", "temp"} {
		info, err := root.Lstat(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unsafe snapshot directory %q", name)
		}
	}
	seen := map[string]bool{}
	for _, m := range manifests {
		for id := range m.Groups {
			if !safeComponent(id) {
				return fmt.Errorf("unsafe group %q", id)
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			group := filepath.Join("library", "groups", id)
			for _, name := range []string{group, filepath.Join(group, "files")} {
				info, err := root.Lstat(name)
				if errors.Is(err, os.ErrNotExist) {
					break
				}
				if err != nil {
					return err
				}
				if !info.IsDir() {
					return fmt.Errorf("unsafe group directory %q", name)
				}
			}
		}
	}
	return nil
}

func restoreMedia(dir string, repo *git.Repository, current, target *Manifest, replacements []*FileDocument, paths map[string]string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// At most one replacement is staged. Reclaim an interrupted copy before
	// replay so recovery does not require room for two large temporary files.
	if err := root.Remove(restoreTemp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, f := range current.Files {
		name := mediaPath(f)
		if _, ok := paths[name]; ok {
			continue
		}
		if err := root.Remove(filepath.Join("library", filepath.FromSlash(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, f := range replacements {
		name := mediaPath(f)
		if err := writeOriginal(root, repo, paths[name], f); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	hasMedia := make(map[string]bool)
	for _, f := range target.Files {
		hasMedia[f.GroupID] = true
	}
	for id := range current.Groups {
		if !hasMedia[id] {
			group := filepath.Join("library", "groups", id)
			// Preserve any unrelated files left here by the owner.
			_ = root.Remove(filepath.Join(group, "files"))
			_ = root.Remove(group)
		}
	}
	return nil
}

// ContentHash requests its non-overlapping samples in ascending order. This
// adapter verifies both the full Git blob and the gallery hash in one pass.
type forwardSamples struct {
	r      io.Reader
	offset int64
}

func (s *forwardSamples) ReadAt(p []byte, off int64) (int, error) {
	if off < s.offset {
		return 0, errors.New("overlapping sample")
	}
	if _, err := io.CopyN(io.Discard, s.r, off-s.offset); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(s.r, p)
	s.offset = off + int64(n)
	return n, err
}
func verifyMediaBlob(repo *git.Repository, hash string, doc *FileDocument) error {
	r, size, err := readBlob(repo, hash)
	if err != nil {
		return err
	}
	defer r.Close()
	if doc.Size != size {
		return errors.New("media blob size mismatch")
	}
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", size)
	samples := &forwardSamples{r: io.TeeReader(r, h)}
	content, err := media.ContentHash(samples, size)
	if err != nil {
		return err
	}
	if content != doc.ContentHash || hex.EncodeToString(h.Sum(nil)) != hash {
		return fmt.Errorf("corrupt media blob %s", hash)
	}
	return nil
}

const restoreTemp = "temp/snapshot-restore.partial"

func writeOriginal(root *os.Root, repo *git.Repository, hash string, doc *FileDocument) error {
	reader, size, err := readBlob(repo, hash)
	if err != nil {
		return err
	}
	defer reader.Close()
	if size != doc.Size {
		return errors.New("media blob size mismatch")
	}
	rel := filepath.Join("library", filepath.FromSlash(mediaPath(doc)))
	if err = root.MkdirAll(filepath.Dir(rel), 0700); err != nil {
		return err
	}
	tmp := filepath.FromSlash(restoreTemp)
	f, err := root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	n, err := io.Copy(f, reader)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		var found string
		found, err = media.ContentHash(f, size)
		if err == nil && found != doc.ContentHash {
			err = errors.New("media content hash mismatch")
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return platform.RenameWithin(root, tmp, rel)
}
