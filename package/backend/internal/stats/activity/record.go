// Package activity records daily counters in the transaction that changed the gallery.
package activity

import (
	"context"
	"database/sql"
	"time"
)

type Change struct {
	Added, Removed, Opened, Seconds int
}

const upsert = `INSERT INTO activity_days(day,added,removed,opened,seconds,files,bytes)
VALUES(?,?,?,?,?,?,?) ON CONFLICT(day) DO UPDATE SET added=added+excluded.added,
removed=removed+excluded.removed, opened=opened+excluded.opened,seconds=seconds+excluded.seconds,
files=excluded.files,bytes=excluded.bytes`

// Record refreshes the totals from the live rows, including same-ID replacements.
func Record(ctx context.Context, tx *sql.Tx, now time.Time, c Change) error {
	var count, bytes int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(size),0) FROM files").Scan(&count, &bytes); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, upsert, now.Local().Format(time.DateOnly), c.Added, c.Removed, c.Opened, c.Seconds, count, bytes)
	return err
}

// Delta avoids rescanning the gallery for each file of a large import. The
// preceding record and the changed files share SQLite's single writer.
func Delta(ctx context.Context, tx *sql.Tx, now time.Time, c Change, files int, bytes int64) error {
	day := now.Local().Format(time.DateOnly)
	var oldFiles, oldBytes int64
	err := tx.QueryRowContext(ctx, "SELECT files,bytes FROM activity_days WHERE day<=? ORDER BY day DESC LIMIT 1", day).Scan(&oldFiles, &oldBytes)
	if err == sql.ErrNoRows {
		return Record(ctx, tx, now, c)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, upsert, day, c.Added, c.Removed, c.Opened, c.Seconds, oldFiles+int64(files), oldBytes+bytes)
	return err
}
