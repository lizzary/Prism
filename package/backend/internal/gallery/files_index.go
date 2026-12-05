package gallery

import (
	"context"
	"database/sql"
	"time"

	"prism/internal/media"
)

// WriteModelTags replaces the generated layer, preserving manual additions
// and the user's exclusions across reindexing.
func WriteModelTags(ctx context.Context, tx *sql.Tx, seq int64, tags []Tag) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_model_tags WHERE file_seq=?", seq); err != nil {
		return err
	}
	const insert = `INSERT INTO file_model_tags(file_seq,key,name,score) VALUES(?,?,?,?)
		ON CONFLICT(file_seq,key) DO UPDATE SET name=excluded.name,score=excluded.score
		WHERE excluded.score>file_model_tags.score`
	for _, t := range tags {
		key := Normalize(t.Name)
		if key != "" {
			if _, err := tx.ExecContext(ctx, insert, seq, key, t.Name, t.Score); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertComfy(ctx context.Context, tx *sql.Tx, seq int64, c *media.Comfy) error {
	if c == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO file_comfy(file_seq,model,seed,positive,negative,sampler,scheduler,steps,cfg,denoise)
		VALUES(?,nullif(?,''),nullif(?,''),nullif(?,''),nullif(?,''),nullif(?,''),nullif(?,''),?,?,?)`,
		seq, c.Model, c.Seed, c.Positive, c.Negative, c.Sampler, c.Scheduler, c.Steps, c.CFG, c.Denoise)
	return err
}

// WriteMetadata is called after checking the source hash and metadata revision
// in the same transaction. An external edit may have changed the actual bytes.
func WriteMetadata(ctx context.Context, tx *sql.Tx, seq int64, m media.Metadata) error {
	_, err := tx.ExecContext(ctx, `UPDATE files SET width=?,height=?,duration=?,size=?,content_hash=?,created_at=?,tone=?,meta_rev=meta_rev+1 WHERE seq=?`,
		m.Width, m.Height, m.Duration, m.Size, m.Hash, m.CreatedAt.UTC().Format(time.RFC3339Nano), m.Tone, seq)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_comfy WHERE file_seq=?", seq); err != nil {
		return err
	}
	if err := insertComfy(ctx, tx, seq, m.Comfy); err != nil {
		return err
	}
	return updateFTS(ctx, tx, seq)
}

func (g *Service) Indexed(groups []string, tags, rowsChanged bool) {
	if rowsChanged {
		g.changed(groups...)
	} else {
		g.edited(groups, tags)
	}
}
