package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"prism/internal/gallery"
	"prism/internal/httpapi"
	"prism/internal/indexing/vector"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/tasks"
)

type mediaRecord struct {
	id, hash, kind string
	needsTone      bool
}

func startMediaMaintenance(res *httpapi.Resources, scheduler *tasks.Scheduler, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	ctx, session, g, m := res.Lifetime, res.Session, res.Gallery, res.Media
	go func() {
		defer close(done)
		if err := maintainMedia(ctx, session, g, m, scheduler, logger); err != nil && ctx.Err() == nil {
			logger.Warn("Gallery preview maintenance", "error", err)
		}
	}()
	return done
}

func maintainMedia(ctx context.Context, session *library.Session, g *gallery.Service, m *media.Service, scheduler *tasks.Scheduler, logger *slog.Logger) error {
	release, err := session.Shared(ctx)
	if err != nil {
		return err
	}
	var records []mediaRecord
	refs := make(map[string]bool)
	err = session.Store.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,content_hash,kind,coalesce(tone,'')='' FROM files")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var record mediaRecord
			if err := rows.Scan(&record.id, &record.hash, &record.kind, &record.needsTone); err != nil {
				return err
			}
			refs[record.hash] = true
			records = append(records, record)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		var snapshots bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM snapshots)").Scan(&snapshots); err != nil {
			return err
		}
		if snapshots {
			refs = nil
		}
		return nil
	})
	if err == nil {
		err = m.Prune(ctx, refs)
	} else {
		_ = m.Prune(ctx, nil)
	}
	if err == nil {
		err = g.WithUndoHashes(ctx, func(hashes []string) error {
			return session.Store.Write(ctx, func(tx *sql.Tx) error { return vector.Prune(ctx, tx, hashes) })
		})
	}
	release()
	if err != nil {
		return err
	}
	var failed int
	var last error
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !record.needsTone && m.HasPreviews(record.hash, record.kind) {
			continue
		}
		err := scheduler.Unit(ctx, func() error {
			release, err := session.Shared(ctx)
			if err != nil {
				return err
			}
			defer release()
			unlock, err := g.MediaReadLock(ctx)
			if err != nil {
				return err
			}
			defer unlock()
			var group, name string
			err = session.Store.Read(ctx, func(tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, "SELECT group_id,stored_name FROM files WHERE id=? AND content_hash=?", record.id, record.hash).Scan(&group, &name)
			})
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			f, err := media.OpenOriginal(session.Path, group, name)
			if err != nil {
				return err
			}
			defer f.Close()
			tone, err := m.GenerateMissing(ctx, f, record.hash)
			if err != nil {
				return err
			}
			if record.needsTone {
				return g.FillTone(ctx, record.id, record.hash, tone)
			}
			return nil
		})
		if err != nil {
			failed++
			last = err
		}
	}
	if failed > 0 && ctx.Err() == nil {
		logger.Warn("Could not restore all gallery previews", "count", failed, "error", last)
	}
	return ctx.Err()
}
