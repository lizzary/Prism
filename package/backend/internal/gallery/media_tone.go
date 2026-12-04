package gallery

import (
	"context"
	"database/sql"
	"errors"
)

// FillTone only publishes a change if this revision still lacks its tone.
func (g *Service) FillTone(ctx context.Context, id, hash, tone string) error {
	var group string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "UPDATE files SET tone=?,meta_rev=meta_rev+1 WHERE id=? AND content_hash=? AND coalesce(tone,'')='' RETURNING group_id", tone, id, hash).Scan(&group)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		g.changed(group)
	}
	return err
}
