package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSchemaAndConnectionPools(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "图库 #50% ?.db")
	if os.PathSeparator == '\\' {
		path = filepath.Join(t.TempDir(), "图库 #50%.db")
	}
	s, created, err := Open(ctx, path, 2)
	if err != nil || !created {
		t.Fatalf("open new database: created=%v err=%v", created, err)
	}
	defer func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if s.reader.Stats().MaxOpenConnections < 4 || s.writer.Stats().MaxOpenConnections != 1 {
		t.Fatal("incorrect pool sizes")
	}
	if err := s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO groups(id,name,created_at,position) VALUES('g','G','now',0);
			INSERT INTO files(seq,id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
			   VALUES(1,'f','g','rose.jpg','rose','jpg','image',1,1,123,'abc','now','now','rose.jpg');
			INSERT INTO fts_names(rowid,search_name) VALUES(1,'rose.jpg');
			INSERT INTO fts_prompts(rowid,positive) VALUES(1,'shining rose');
			INSERT INTO file_user_tags VALUES(1,'华','华',0);
			INSERT INTO vec_siglip2_base(rowid,embedding) VALUES(1,zeroblob(4*768));`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(ctx, func(tx *sql.Tx) error {
		var id int
		if err := tx.QueryRowContext(ctx, "SELECT rowid FROM fts_names WHERE fts_names MATCH 'ose'").Scan(&id); err != nil || id != 1 {
			t.Fatalf("trigram search rowid=%d error=%v", id, err)
		}
		var folded bool
		if err := tx.QueryRowContext(ctx, "SELECT 'ÜΣ.jpg' = 'üς.JPG' COLLATE prism_nocase").Scan(&folded); err != nil || !folded {
			t.Fatalf("unicode filename equality=%t: %v", folded, err)
		}
		for pragma, want := range map[string]int{"foreign_keys": 1, "temp_store": 2, "busy_timeout": 5000, "synchronous": 1} {
			var got int
			if err := tx.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
				t.Fatalf("%s=%d want %d: %v", pragma, got, want, err)
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM files"); err == nil {
			t.Fatal("reader allowed writes")
		}
		// This snapshot retains the file while another connection commits.
		if err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, "DELETE FROM groups WHERE id='g'"); return err }); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT seq FROM files WHERE id='f'").Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"files", "file_user_tags", "fts_names", "fts_prompts"} {
			var n int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
				t.Fatalf("%s has %d rows: %v", table, n, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaVersionRejectsExistingFile(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "prism.db")
	s, _, err := Open(ctx, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, "PRAGMA user_version=99"); return err }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(ctx, path, 1); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("unexpected version guard error: %v", err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(ctx, path, 1); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("existing empty file silently initialized: %v", err)
	}
}
