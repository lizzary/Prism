package snapshots

import (
	"bytes"
	"context"
	"database/sql"
	"reflect"
	"time"

	"prism/internal/gallery"
	"prism/internal/models"
	"prism/internal/stats/activity"
)

// SQLite integer relation values decode from JSON as float64. Empty JSON
// arrays can also originate from nil slices. Compare their persisted form.
func sameDocument(a, b any) (bool, error) {
	left, err := canonical(a)
	if err != nil {
		return false, err
	}
	right, err := canonical(b)
	return bytes.Equal(left, right), err
}

func restoreRows(ctx context.Context, tx *sql.Tx, current, target *Manifest) error {
	covers := map[string]bool{}
	toInsert := make(map[string]*FileDocument)
	oldSeq := make(map[string]int64)
	var change activity.Change
	var changedBytes bool
	for id, f := range target.Files {
		old := current.Files[id]
		if old == nil {
			change.Added++
		} else {
			equal, err := sameDocument(old, f)
			if err != nil {
				return err
			}
			if equal {
				continue
			}
			changedBytes = changedBytes || old.Size != f.Size
		}
		toInsert[id] = f
		covers[f.GroupID] = true
	}
	// Remove conflicting names first, including both sides of a rename swap.
	for id, f := range current.Files {
		if target.Files[id] == nil {
			change.Removed++
		} else if toInsert[id] == nil {
			continue
		}
		var seq int64
		if err := tx.QueryRowContext(ctx, "DELETE FROM files WHERE id=? RETURNING seq", id).Scan(&seq); err != nil {
			return err
		}
		if toInsert[id] != nil {
			oldSeq[id] = seq
		}
		covers[f.GroupID] = true
	}
	for id := range current.Groups {
		if target.Groups[id] == nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM groups WHERE id=?", id); err != nil {
				return err
			}
		}
	}
	for id, g := range target.Groups {
		old := current.Groups[id]
		equal, err := sameDocument(old, g)
		if err != nil {
			return err
		}
		if equal {
			continue
		}
		covers[id] = true
		if err := restoreGroup(ctx, tx, old, g); err != nil {
			return err
		}
	}
	// Keep the row IDs of edits, including renamed files. Reinsert these
	// before new files can receive one of their reserved row IDs.
	for id, seq := range oldSeq {
		if _, err := gallery.RestoreDocument(ctx, tx, toInsert[id], &seq); err != nil {
			return err
		}
		delete(toInsert, id)
	}
	for _, id := range sortedKeys(toInsert) {
		if _, err := gallery.RestoreDocument(ctx, tx, toInsert[id], nil); err != nil {
			return err
		}
	}
	for id := range covers {
		g := target.Groups[id]
		if g == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM group_covers WHERE group_id=?", id); err != nil {
			return err
		}
		for ord, f := range g.Covers {
			if _, err := tx.ExecContext(ctx, "INSERT INTO group_covers(group_id,file_seq,ord) SELECT ?,seq,? FROM files WHERE id=? AND group_id=?", id, ord, f, id); err != nil {
				return err
			}
		}
	}
	if err := restorePreferences(ctx, tx, current.Gallery, target.Gallery); err != nil {
		return err
	}
	if err := pruneMissingVectors(ctx, tx); err != nil {
		return err
	}
	if change.Added != 0 || change.Removed != 0 || changedBytes {
		return activity.Record(ctx, tx, time.Now(), change)
	}
	return nil
}

func restoreGroup(ctx context.Context, tx *sql.Tx, old, g *GroupDocument) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO groups(id,name,created_at,position) VALUES(?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET name=excluded.name,created_at=excluded.created_at,position=excluded.position`, g.ID, g.Name, g.CreatedAt, g.Position)
	if err != nil {
		return err
	}
	configs, colors := map[string]bool{}, map[string]bool{}
	for _, c := range g.Configs {
		configs[c.ID] = true
		if _, err = tx.ExecContext(ctx, `INSERT INTO color_configs(id,group_id,name,position) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET group_id=excluded.group_id,name=excluded.name,position=excluded.position`, c.ID, g.ID, c.Name, c.Position); err != nil {
			return err
		}
		for _, v := range c.Colors {
			colors[v.ID] = true
			if _, err = tx.ExecContext(ctx, `INSERT INTO color_groups(id,config_id,name,color,position) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET config_id=excluded.config_id,name=excluded.name,color=excluded.color,position=excluded.position`, v.ID, c.ID, v.Name, v.Color, v.Position); err != nil {
				return err
			}
		}
	}
	if old != nil {
		for _, c := range old.Configs {
			if !configs[c.ID] {
				if _, err = tx.ExecContext(ctx, "DELETE FROM color_configs WHERE id=? AND group_id=?", c.ID, g.ID); err != nil {
					return err
				}
			} else {
				for _, v := range c.Colors {
					if !colors[v.ID] {
						if _, err = tx.ExecContext(ctx, "DELETE FROM color_groups WHERE id=? AND config_id=?", v.ID, c.ID); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE groups SET active_config_id=? WHERE id=?", g.ActiveConfigID, g.ID)
	return err
}

func restorePreferences(ctx context.Context, tx *sql.Tx, old, next GalleryDocument) error {
	for k := range old.Home {
		if _, ok := next.Home[k]; !ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM gallery_prefs WHERE key=?", k); err != nil {
				return err
			}
		}
	}
	for k, v := range next.Home {
		if old.Home[k] == v {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gallery_prefs(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return err
		}
	}
	for id := range old.Groups {
		if _, ok := next.Groups[id]; !ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM group_prefs WHERE group_id=?", id); err != nil {
				return err
			}
		}
	}
	for id, p := range next.Groups {
		if prior, ok := old.Groups[id]; ok && reflect.DeepEqual(prior, p) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO group_prefs(group_id,view,board,export) VALUES(?,?,?,?)
		ON CONFLICT(group_id) DO UPDATE SET view=excluded.view,board=excluded.board,export=excluded.export`, id, p.View, p.Board, p.Export); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot archives omit vector data. Even an embeddings metadata row left
// behind without its sqlite-vec payload must not count as a completed index.
func pruneMissingVectors(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM index_records WHERE kind='embedding' AND failed=0 AND NOT EXISTS
	(SELECT 1 FROM embeddings e WHERE e.model_id=index_records.built_by AND e.content_hash=index_records.content_hash)`)
	if err != nil {
		return err
	}
	for _, model := range models.Catalog() {
		if spec, ok := model.Embedding(); ok {
			_, err = tx.ExecContext(ctx, `DELETE FROM index_records WHERE kind='embedding' AND failed=0 AND built_by=? AND NOT EXISTS
			(SELECT 1 FROM embeddings e JOIN `+spec.Table+` v ON v.rowid=e.rowid WHERE e.model_id=index_records.built_by AND e.content_hash=index_records.content_hash)`, model.ID)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
