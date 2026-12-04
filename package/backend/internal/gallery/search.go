package gallery

import (
	"context"
	"database/sql"
	"errors"
)

// FileRefColumns selects a file reference from files aliased as f.
const FileRefColumns = refCols

func (f *FileRef) ScanArgs() []any { return f.scanArgs() }

// FirstCover retrieves the gallery's chosen cover in the caller's read transaction.
func FirstCover(ctx context.Context, tx *sql.Tx, group string) (*FileRef, error) {
	// Search already holds a read snapshot. Reading the first cover directly
	// avoids publishing an older snapshot under a newer gallery version.
	const chosen = "SELECT " + refCols + " FROM group_covers c JOIN files f ON f.seq=c.file_seq WHERE c.group_id=? ORDER BY c.ord LIMIT 1"
	var f FileRef
	err := tx.QueryRowContext(ctx, chosen, group).Scan(f.scanArgs()...)
	if errors.Is(err, sql.ErrNoRows) {
		// The first automatic cover is the most recently imported image,
		// falling back to the most recently imported video.
		const auto = "SELECT " + refCols + " FROM files f WHERE f.group_id=? ORDER BY (kind='image') DESC,rtrim(imported_at,'Z') DESC,id DESC LIMIT 1"
		err = tx.QueryRowContext(ctx, auto, group).Scan(f.scanArgs()...)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}
