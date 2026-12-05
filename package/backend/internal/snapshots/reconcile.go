package snapshots

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"prism/internal/library"
)

// finishCleanup is retryable after a filesystem error or process exit. The
// removal intent and deletion of the last timeline entry commit together.
func finishCleanup(ctx context.Context, s *library.Session) (string, error) {
	var id string
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT value FROM library_state WHERE key='snapshot.cleanup'").Scan(&id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(s.Path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = root.RemoveAll("history"); err != nil {
		return "", err
	}
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM library_state WHERE key='snapshot.cleanup'")
		return err
	})
	return id, err
}

// Reconcile repairs the boundary between SQLite transactions and Git's
// individually atomic reference updates before opening a gallery to clients.
func Reconcile(ctx context.Context, s *library.Session) error {
	if _, err := finishCleanup(ctx, s); err != nil {
		return err
	}
	known := map[string]string{}
	var head string
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		head, err = headID(ctx, tx)
		if err != nil {
			return err
		}
		return eachRow(ctx, tx, "SELECT id,commit_hash FROM snapshots", func(r *sql.Rows) error {
			var id, hash string
			if err := r.Scan(&id, &hash); err != nil {
				return err
			}
			known[id] = hash
			return nil
		})
	})
	if err != nil {
		return err
	}
	repo, err := openRepo(filepath.Join(s.Path, "history"), false)
	if err != nil {
		if len(known) == 0 && (errors.Is(err, os.ErrNotExist) || errors.Is(err, git.ErrRepositoryNotExists)) {
			return nil
		}
		return err
	}
	refs, err := repo.References()
	if err != nil {
		return err
	}
	stale := []plumbing.ReferenceName{}
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		id, ok := strings.CutPrefix(ref.Name().String(), "refs/prism/snapshots/")
		if ok && known[id] == "" {
			stale = append(stale, ref.Name())
		}
		return nil
	})
	refs.Close()
	if err != nil {
		return err
	}
	for _, ref := range stale {
		if err := repo.Storer.RemoveReference(ref); err != nil {
			return err
		}
	}
	for id, hash := range known {
		ref, err := repo.Reference(plumbing.ReferenceName("refs/prism/snapshots/"+id), false)
		if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
			return err
		}
		if ref == nil || ref.Hash().String() != hash {
			if err := setRef(repo, id, hash); err != nil {
				return err
			}
		}
	}
	ref, err := repo.Reference(plumbing.HEAD, false)
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	if head != "" {
		if ref == nil || ref.Hash().String() != known[head] {
			return setHead(repo, known[head])
		}
	} else if ref == nil || ref.Type() != plumbing.SymbolicReference {
		return repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.Master))
	}
	return nil
}
