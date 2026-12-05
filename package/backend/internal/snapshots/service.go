package snapshots

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"prism/internal/gallery"
	"prism/internal/library"
)

var (
	ErrNothing = errors.New("nothing")
	ErrGroups  = errors.New("groups")
	ErrHead    = errors.New("head")
	ErrLast    = errors.New("last snapshot requires confirmation")
)

type Service struct {
	session *library.Session
	gallery *gallery.Service
	cacheMu sync.Mutex
	cached  *workingState
	bytes   int64
}

func New(s *library.Session, g ...*gallery.Service) *Service {
	svc := &Service{session: s, bytes: -1}
	if len(g) > 0 {
		svc.gallery = g[0]
	}
	return svc
}
func (s *Service) repoDir() string { return filepath.Join(s.session.Path, "history") }
func (s *Service) invalidate()     { s.cacheMu.Lock(); s.cached = nil; s.bytes = -1; s.cacheMu.Unlock() }
func (s *Service) HistorySize() (int64, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.bytes >= 0 {
		return s.bytes, nil
	}
	var size int64
	err := filepath.WalkDir(s.repoDir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	s.bytes = size
	return size, nil
}

type workingState struct {
	version         int64
	head, hash      string
	before, current *Manifest
	paths           map[string]string
	diff            delta
}

func (s *Service) loadBase(w *workingState) error {
	if w.hash == "" {
		w.before = emptyManifest()
		w.paths = map[string]string{}
		return nil
	}
	repo, err := openRepo(s.repoDir(), false)
	if err != nil {
		return err
	}
	w.paths, err = treeFiles(repo, w.hash)
	if err != nil {
		return err
	}
	w.before, err = readManifest(repo, w.paths)
	return err
}
func (s *Service) working(ctx context.Context, needBase ...bool) (*workingState, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	version := s.session.Version()
	if s.cached != nil && s.cached.version == version {
		if len(needBase) > 0 && needBase[0] && s.cached.before == nil {
			w := *s.cached
			if err := s.loadBase(&w); err != nil {
				return nil, err
			}
			s.cached = &w
		}
		return s.cached, nil
	}
	w := &workingState{version: version}
	var base entries
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if w.head, err = headID(ctx, tx); err != nil {
			return err
		}
		if w.hash, err = commitHash(ctx, tx, w.head); err != nil {
			return err
		}
		if w.current, err = capture(ctx, tx); err != nil {
			return err
		}
		base, err = baselineEntries(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	if s.cached != nil && s.cached.hash == w.hash && s.cached.before != nil {
		w.before, w.paths = s.cached.before, s.cached.paths
	}
	after, err := collectEntries(w.current, base)
	if err != nil {
		return nil, err
	}
	if w.before == nil {
		// Only deleted entries need display fields from the previous commit.
		load := len(needBase) > 0 && needBase[0]
		for key := range base {
			if _, found := after[key]; !found {
				load = true
				break
			}
		}
		if load {
			if err = s.loadBase(w); err != nil {
				return nil, err
			}
		}
	}
	w.diff = compare(base, after, w.before, w.current)
	if version == s.session.Version() {
		s.cached = w
	}
	return w, nil
}
func (s *Service) Overview(ctx context.Context, busy string) (obj, error) {
	w, err := s.working(ctx)
	if err != nil {
		return nil, err
	}
	size, err := s.HistorySize()
	if err != nil {
		return nil, err
	}
	list := []obj{}
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return eachRow(ctx, tx, "SELECT id,name,created_at,source,totals,summary,previews FROM snapshots WHERE hidden=0 ORDER BY rtrim(created_at,'Z'),id", func(r *sql.Rows) error {
			var id, at, source string
			var name *string
			var raw [3]string
			if err := r.Scan(&id, &name, &at, &source, &raw[0], &raw[1], &raw[2]); err != nil {
				return err
			}
			row := obj{"id": id, "name": name, "createdAt": at, "source": source}
			for i, key := range []string{"totals", "changes", "previews"} {
				var v any
				if err := json.Unmarshal([]byte(raw[i]), &v); err != nil {
					return err
				}
				row[key] = v
			}
			list = append(list, row)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return obj{"dbPath": s.session.Path, "storage": size, "head": optional(w.head), "busy": optional(busy), "current": obj{"groups": len(w.current.Groups), "files": len(w.current.Files)}, "pending": w.diff.pending, "snapshots": list}, nil
}
func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func (s *Service) Changes(ctx context.Context, id string) (obj, error) {
	if id == "working" {
		w, err := s.working(ctx)
		if err != nil {
			return nil, err
		}
		out := obj{}
		for k, v := range w.diff.details {
			out[k] = v
		}
		err = s.session.Store.Read(ctx, func(tx *sql.Tx) error { var e error; out["base"], e = snapshotBase(ctx, tx, w.head); return e })
		return out, err
	}
	var out obj
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var raw string
		if err := tx.QueryRowContext(ctx, "SELECT details FROM snapshots WHERE id=? AND hidden=0", id).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return err
		}
		blocks, _ := out["groups"].([]any)
		for _, block := range blocks {
			b := block.(map[string]any)
			table := "files"
			if b["kind"] == "group" {
				table = "groups"
			}
			items, _ := b["items"].([]any)
			for _, item := range items {
				i := item.(map[string]any)
				var live bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=?)", i["id"]).Scan(&live); err != nil {
					return err
				}
				i["inLibrary"] = live
			}
		}
		return nil
	})
	return out, err
}
func (s *Service) Hide(ctx context.Context, id string, allowClear bool) (bool, error) {
	if previous, err := finishCleanup(ctx, s.session); err != nil || previous == id && previous != "" {
		return previous == id, err
	}
	clear := false
	err := s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		var visible int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM snapshots WHERE hidden=0").Scan(&visible); err != nil {
			return err
		}
		var hidden bool
		if err := tx.QueryRowContext(ctx, "SELECT hidden FROM snapshots WHERE id=?", id).Scan(&hidden); err != nil {
			return err
		}
		if hidden {
			return nil
		}
		head, err := headID(ctx, tx)
		if err != nil {
			return err
		}
		if visible == 1 {
			if !allowClear {
				return ErrLast
			}
			clear = true
			for _, q := range []string{"DELETE FROM snapshots", "DELETE FROM snapshot_baseline", "DELETE FROM library_state WHERE key='snapshot.head'"} {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO library_state(key,value) VALUES('snapshot.cleanup',?)", id)
			return err
		}
		if id == head {
			return ErrHead
		}
		_, err = tx.ExecContext(ctx, "UPDATE snapshots SET hidden=1 WHERE id=?", id)
		return err
	})
	if err != nil {
		return false, err
	}
	s.invalidate()
	if clear {
		_, err := finishCleanup(ctx, s.session)
		return true, err
	}
	return false, nil
}
func (s *Service) Unhide(ctx context.Context, id string) error {
	return s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE snapshots SET hidden=0 WHERE id=?", id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return sql.ErrNoRows
		}
		return err
	})
}

// LookupBlob is a fallback for a missing preview. The normal path serves the
// hash-keyed preview cache. Only manifests are inspected to find an original.
func (s *Service) LookupBlob(ctx context.Context, contentHash string) (io.ReadCloser, int64, string, error) {
	var commits []string
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return eachRow(ctx, tx, "SELECT commit_hash FROM snapshots ORDER BY rtrim(created_at,'Z') DESC,id DESC", func(r *sql.Rows) error {
			var hash string
			if err := r.Scan(&hash); err != nil {
				return err
			}
			commits = append(commits, hash)
			return nil
		})
	})
	if err != nil {
		return nil, 0, "", err
	}
	if len(commits) == 0 {
		return nil, 0, "", sql.ErrNoRows
	}
	repo, err := openRepo(s.repoDir(), false)
	if err != nil {
		return nil, 0, "", err
	}
	for _, hash := range commits {
		if err := ctx.Err(); err != nil {
			return nil, 0, "", err
		}
		paths, err := treeFiles(repo, hash)
		if err != nil {
			return nil, 0, "", err
		}
		m, err := readManifest(repo, paths)
		if err != nil {
			return nil, 0, "", err
		}
		for _, f := range m.Files {
			if f.ContentHash == contentHash {
				r, n, err := readBlob(repo, paths[mediaPath(f)])
				return r, n, f.StoredName, err
			}
		}
	}
	return nil, 0, "", sql.ErrNoRows
}
