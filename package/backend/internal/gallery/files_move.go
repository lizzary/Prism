package gallery

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"prism/internal/platform"
)

type fileMove struct {
	trashMove
	target string
}

// Stage originals in trash/<id> until SQLite commits the new owning path.
// Startup recovery can then finish either side of an interrupted transaction.
func (g *Service) MoveFiles(ctx context.Context, sourceGroup, targetGroup string, ids []string) error {
	if !validPathPart(sourceGroup) || !validPathPart(targetGroup) || len(ids) == 0 {
		return invalid("groupId")
	}
	g.placementMu.Lock()
	defer g.placementMu.Unlock()
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	if err := g.retryPlacement(ctx); err != nil {
		return err
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	var staged []trashMove
	var moves []fileMove
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, targetGroup); err != nil {
			return err
		}
		for _, id := range uniqueIDs(ids) {
			var seq int64
			var name, stored, ext string
			err := tx.QueryRowContext(ctx, "SELECT seq,name,stored_name,ext FROM files WHERE id=? AND group_id=?", id, sourceGroup).Scan(&seq, &name, &stored, &ext)
			if errors.Is(err, sql.ErrNoRows) {
				return notFound()
			}
			if err != nil {
				return err
			}
			if sourceGroup == targetGroup {
				continue
			}
			dest, err := g.destination(ctx, tx, root, targetGroup, name+"."+ext, ext, "keep")
			if err != nil {
				return err
			}
			if err := root.MkdirAll(mediaDir(targetGroup), 0700); err != nil {
				return err
			}
			m := trashMove{id, sourceGroup, stored}
			if err := m.stage(root); err != nil {
				return err
			}
			staged = append(staged, m)
			moves = append(moves, fileMove{m, filepath.Join(mediaDir(targetGroup), dest.stored)})
			for _, table := range []string{"file_colors", "group_covers"} {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE file_seq=?", seq); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE files SET group_id=?,name=?,stored_name=?,search_name=?,position=NULL WHERE seq=?", targetGroup, dest.display, dest.stored, Normalize(dest.display+"."+ext), seq); err != nil {
				return err
			}
			if err := updateFTS(ctx, tx, seq); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return errors.Join(err, reverseMoves(root, staged))
	}
	if len(moves) == 0 {
		return nil
	}
	g.pendingMoves = moves
	err = g.finishMoves()
	g.pendingPlacement = err != nil
	g.changed(sourceGroup, targetGroup)
	return err
}

func (g *Service) finishMoves() error {
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	for len(g.pendingMoves) > 0 {
		move := g.pendingMoves[0]
		if err := platform.RenameWithin(root, move.path(), move.target); err != nil {
			return err
		}
		g.pendingMoves = g.pendingMoves[1:]
		_ = root.Remove(filepath.Dir(move.path()))
	}
	return nil
}

// SetFileMetadata updates explicit user edits and invalidates in-flight metadata
// inference through meta_rev, while preserving the identity of the media bytes.
func (g *Service) SetFileMetadata(ctx context.Context, group string, ids []string, createdAt *time.Time, comfy *ComfyDetail) error {
	if len(ids) == 0 || (createdAt == nil && comfy == nil) {
		return invalid("metadata")
	}
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		var created any
		if createdAt != nil {
			created = createdAt.UTC().Format(time.RFC3339Nano)
		}
		for _, id := range uniqueIDs(ids) {
			var seq int64
			err := tx.QueryRowContext(ctx, "UPDATE files SET created_at=coalesce(?,created_at),meta_rev=meta_rev+1 WHERE id=? AND group_id=? RETURNING seq", created, id, group).Scan(&seq)
			if errors.Is(err, sql.ErrNoRows) {
				return notFound()
			}
			if err != nil {
				return err
			}
			if c := comfy; c != nil {
				if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO file_comfy(file_seq,model,seed,positive,negative,sampler,scheduler,steps,cfg,denoise) VALUES(?,?,?,?,?,?,?,?,?,?)", seq, c.Model, c.Seed, c.Positive, c.Negative, c.Sampler, c.Scheduler, c.Steps, c.CFG, c.Denoise); err != nil {
					return err
				}
				if err := updateFTS(ctx, tx, seq); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err == nil {
		g.changed(group)
	}
	return err
}
