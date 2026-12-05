package gallery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"prism/internal/media"
	"prism/internal/stats/activity"
)

type destination struct{ stored, display, existing string }

func mediaDir(group string) string { return filepath.Join("library", "groups", group, "files") }

// Resolve both database names and files placed in the group directory outside Prism.
func (g *Service) destination(ctx context.Context, tx *sql.Tx, root *os.Root, group, name, ext, policy string) (destination, error) {
	if err := requireGroup(ctx, tx, group); err != nil {
		return destination{}, err
	}
	if !filepath.IsLocal(group) || filepath.Base(group) != group {
		return destination{}, invalid("groupId")
	}
	dir := mediaDir(group)
	var diskNames map[string]string
	if runtime.GOOS != "windows" {
		diskNames = map[string]string{}
		d, err := root.Open(dir)
		if err == nil {
			names, e := d.Readdirnames(-1)
			_ = d.Close()
			if e != nil {
				return destination{}, e
			}
			for _, n := range names {
				diskNames[strings.ToLower(n)] = n
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return destination{}, err
		}
	}
	for num := 0; ; num++ {
		if err := ctx.Err(); err != nil {
			return destination{}, err
		}
		stored := media.StoredName(name, ext, num)
		if !filepath.IsLocal(stored) || filepath.Base(stored) != stored {
			return destination{}, invalid("name")
		}
		var existing, actual string
		err := tx.QueryRowContext(ctx, "SELECT id,stored_name FROM files WHERE group_id=? AND stored_name=?", group, stored).Scan(&existing, &actual)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return destination{}, err
		}
		occupied := existing != ""
		if !occupied {
			if diskNames != nil {
				actual, occupied = diskNames[strings.ToLower(stored)]
			} else {
				_, err := root.Lstat(filepath.Join(dir, stored))
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return destination{}, err
				}
				occupied = err == nil
				actual = stored
			}
		}
		if occupied {
			switch policy {
			case "skip":
				return destination{}, nil
			case "overwrite":
				info, err := root.Lstat(filepath.Join(dir, actual))
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return destination{}, err
				}
				if err == nil && !info.Mode().IsRegular() {
					return destination{}, problem{code: "conflict", field: "name"}
				}
				stored = actual
			default:
				continue
			}
		}
		display := strings.TrimSuffix(name, filepath.Ext(name))
		if num > 0 {
			display += "(" + strconv.Itoa(num) + ")"
		}
		return destination{stored, display, existing}, nil
	}
}

func updateFTS(ctx context.Context, tx *sql.Tx, seq int64) error {
	for _, table := range []string{"fts_names", "fts_prompts"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE rowid=?", seq); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO fts_names(rowid,search_name) SELECT seq,search_name FROM files WHERE seq=?", seq); err != nil {
		return err
	}
	var pos, neg string
	err := tx.QueryRowContext(ctx, "SELECT coalesce(positive,''),coalesce(negative,'') FROM file_comfy WHERE file_seq=?", seq).Scan(&pos, &neg)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO fts_prompts(rowid,positive,negative) VALUES(?,?,?)", seq, Normalize(pos), Normalize(neg))
	return err
}

// ShouldSkip checks the same database and on-disk names as final placement.
// CommitIndexedFile checks again after inference to account for concurrent edits.
func (g *Service) ShouldSkip(ctx context.Context, group, name, ext string) (bool, error) {
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return false, err
	}
	defer root.Close()
	var dest destination
	err = g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		dest, err = g.destination(ctx, tx, root, group, name, ext, "skip")
		return err
	})
	return dest.stored == "", err
}

// CommitFile stages bytes before changing SQLite. Recover finalizes a committed
// partial file even if the process stopped between COMMIT and the rename.
// An empty ID signals a skipped file. The boolean reports replacement of an existing database row.
func (g *Service) CommitFile(ctx context.Context, group, name, source, policy string, m media.Metadata) (string, bool, error) {
	return g.CommitIndexedFile(ctx, group, name, source, policy, m, true, nil)
}

// CommitIndexedFile makes the file and its prepared index results visible in
// one transaction. Inference must finish before entering this method.
func (g *Service) CommitIndexedFile(ctx context.Context, group, name, source, policy string, m media.Metadata, fullMetadata bool, write func(context.Context, *sql.Tx, int64) error) (string, bool, error) {
	if policy != "keep" && policy != "skip" && policy != "overwrite" {
		return "", false, invalid("conflict")
	}
	g.placementMu.Lock()
	defer g.placementMu.Unlock()
	g.filesMu.Lock()
	err := g.retryPlacement(ctx)
	g.filesMu.Unlock()
	if err != nil {
		return "", false, err
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	var dest destination
	err = g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		dest, err = g.destination(ctx, tx, root, group, name, m.Ext, policy)
		return err
	})
	if err != nil || dest.stored == "" {
		return "", false, err
	}
	if err = media.Stage(ctx, g.session.Path, group, dest.stored, source); err != nil {
		return "", false, err
	}
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	id := dest.existing
	created := m.CreatedAt.UTC().Format(time.RFC3339Nano)
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		var seq int64
		searchName := Normalize(dest.display + "." + m.Ext)
		if id == "" {
			id = newID("f_")
			const q = `INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,duration,size,content_hash,created_at,imported_at,tone,search_name) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING seq`
			err := tx.QueryRowContext(ctx, q, id, group, dest.stored, dest.display, m.Ext, m.Kind, m.Width, m.Height, m.Duration, m.Size, m.Hash, created, time.Now().UTC().Format(time.RFC3339Nano), m.Tone, searchName).Scan(&seq)
			if err != nil {
				return err
			}
		} else {
			// A byte-identical replacement keeps a previously built workflow
			// when this upload only requests the basic file information.
			if _, err := tx.ExecContext(ctx, `DELETE FROM file_comfy WHERE file_seq IN
				(SELECT seq FROM files WHERE id=? AND (content_hash<>? OR ?))`, id, m.Hash, fullMetadata); err != nil {
				return err
			}
			const q = `UPDATE files SET kind=?,width=?,height=?,duration=?,size=?,content_hash=?,created_at=?,tone=?,meta_rev=meta_rev+1 WHERE id=? RETURNING seq`
			if err := tx.QueryRowContext(ctx, q, m.Kind, m.Width, m.Height, m.Duration, m.Size, m.Hash, created, m.Tone, id).Scan(&seq); err != nil {
				return err
			}
		}
		if err := insertComfy(ctx, tx, seq, m.Comfy); err != nil {
			return err
		}
		if write != nil {
			if err := write(ctx, tx, seq); err != nil {
				return err
			}
		}
		if err := updateFTS(ctx, tx, seq); err != nil {
			return err
		}
		if dest.existing == "" {
			return activity.Delta(ctx, tx, time.Now(), activity.Change{Added: 1}, 1, m.Size)
		}
		return activity.Record(ctx, tx, time.Now(), activity.Change{})
	})
	if err != nil {
		return "", false, errors.Join(err, media.Discard(g.session.Path, group, dest.stored))
	}
	err = media.Finish(g.session.Path, group, dest.stored)
	if write != nil {
		g.tagVersion.Add(1)
	}
	g.changed(group)
	if dest.existing == "" {
		g.fileEvent("filesAdded", []string{group}, 1, m.Size)
	}
	if err != nil {
		g.pendingPlacement = true
		return "", false, fmt.Errorf("finish committed media %s: %w", id, err)
	}
	return id, dest.existing != "", nil
}
