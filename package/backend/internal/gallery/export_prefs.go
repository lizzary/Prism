package gallery

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"errors"

	"prism/internal/library"
)

// ExportPreference keeps each preference document opaque to gallery, including
// fields introduced by newer clients. A missing preference is JSON null.
func ExportPreference(ctx context.Context, s *library.Session, scope string) (jsontext.Value, error) {
	value := "null"
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if scope == "home" {
			err = tx.QueryRowContext(ctx, "SELECT value FROM gallery_prefs WHERE key='home.export'").Scan(&value)
		} else {
			if err := requireGroup(ctx, tx, scope); err != nil {
				return err
			}
			err = tx.QueryRowContext(ctx, "SELECT coalesce(export,'null') FROM group_prefs WHERE group_id=?", scope).Scan(&value)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return jsontext.Value(value), err
}

func SaveExportPreference(ctx context.Context, s *library.Session, scope string, doc jsontext.Value) error {
	err := s.Store.Write(ctx, func(tx *sql.Tx) error {
		if scope == "home" {
			_, err := tx.ExecContext(ctx, `INSERT INTO gallery_prefs(key,value) VALUES('home.export',?)
    ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(doc))
			return err
		}
		if err := requireGroup(ctx, tx, scope); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO group_prefs(group_id,export) VALUES(?,?)
    ON CONFLICT(group_id) DO UPDATE SET export=excluded.export`, scope, string(doc))
		return err
	})
	if err == nil {
		s.Changed()
	}
	return err
}
