// Package store owns the SQLite connection pools and the versioned schema.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/mattn/go-sqlite3"

	"prism/internal/platform"
)

//go:embed schema.sql
var schema string

const SchemaVersion = 1

var ErrIncompatible = errors.New("这个数据库由不兼容的 Prism 版本创建")

// Register installs sqlite-vec before the first connection opens. The hook runs
// on every physical connection, including lazy additions to the reader pool.
var Register = sync.OnceFunc(func() {
	vec.Auto()
	sql.Register("prism-sqlite", &sqlite3.SQLiteDriver{
		ConnectHook: func(c *sqlite3.SQLiteConn) error {
			if err := c.RegisterCollation("prism_nocase", compareNames); err != nil {
				return err
			}
			// A 100k-image KNN scan touches 293–391 MiB of vector pages.
			// Map a large enough file window without growing SQLite's heap cache.
			_, err := c.Exec("PRAGMA temp_store=MEMORY; PRAGMA cache_size=-8192; PRAGMA mmap_size=1073741824", nil)
			return err
		},
	})
})

// SQLite's built-in NOCASE folds only ASCII. Pick one representative of
// each Unicode simple-fold cycle to preserve equality and stable index order.
func foldRune(r rune) rune {
	lowest := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		lowest = min(lowest, next)
	}
	return lowest
}

// FoldName is the canonical key for the database's prism_nocase collation.
func FoldName(name string) string { return strings.Map(foldRune, name) }

func compareNames(a, b string) int {
	return strings.Compare(FoldName(a), FoldName(b))
}

type Store struct {
	writer *sql.DB
	reader *sql.DB
}

func connect(path string, writable bool, poolSize int) (*sql.DB, error) {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // SQLite file URI with a Windows drive letter
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"_foreign_keys": {"on"}, "_busy_timeout": {"5000"}, "_synchronous": {"NORMAL"}}
	if writable {
		q.Set("mode", "rw")
		q.Set("_txlock", "immediate")
	} else {
		q.Set("mode", "ro")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("prism-sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(poolSize)
	db.SetMaxIdleConns(poolSize)
	return db, nil
}

// Open requires an absolute file path. The caller owns the directory lock.
func Open(ctx context.Context, path string, parallelism int) (_ *Store, created bool, err error) {
	Register()
	if !filepath.IsAbs(path) {
		return nil, false, errors.New("database path must be absolute")
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := platform.CheckPrivateFile(path + suffix); err != nil {
			return nil, false, err
		}
	}
	info, statErr := os.Lstat(path)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		f, createErr := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if createErr != nil {
			return nil, false, createErr
		}
		created = true
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Remove(path))
			}
		}()
		if err := f.Close(); err != nil {
			return nil, false, err
		}
	case statErr != nil:
		return nil, false, statErr
	case !info.Mode().IsRegular():
		return nil, false, fmt.Errorf("database must be a regular file: %s", path)
	}
	w, err := connect(path, true, 1)
	if err != nil {
		return nil, false, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	if !created {
		var version int
		if err := w.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return nil, false, fmt.Errorf("read schema version: %w", err)
		}
		if version != SchemaVersion {
			return nil, false, fmt.Errorf("%w (database %d, program %d)", ErrIncompatible, version, SchemaVersion)
		}
	}
	var journal string
	if err := w.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journal); err != nil {
		return nil, false, err
	}
	if journal != "wal" {
		return nil, false, fmt.Errorf("cannot enable WAL: journal mode %s", journal)
	}
	s := &Store{writer: w}
	if created {
		err = s.Write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, schema); err != nil {
				return fmt.Errorf("create Prism schema: %w", err)
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", SchemaVersion))
			return err
		})
		if err != nil {
			return nil, false, err
		}
	}
	// These secondary indexes also apply to libraries created by earlier builds.
	// Both queries serve ordinary UI reads and must stay cheap in 50k-file groups.
	if _, err = w.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS files_cover_order
		ON files(group_id,kind,rtrim(imported_at,'Z') DESC,id DESC);
		CREATE INDEX IF NOT EXISTS file_colors_members ON file_colors(color_group_id);`); err != nil {
		return nil, false, err
	}
	s.reader, err = connect(path, false, max(4, parallelism))
	if err != nil {
		return nil, false, err
	}
	if err := s.reader.PingContext(ctx); err != nil {
		return nil, false, errors.Join(err, s.reader.Close())
	}
	return s, created, nil
}

func transaction(ctx context.Context, pool *sql.DB, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	tx, err := pool.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	return transaction(ctx, s.writer, nil, fn)
}

func (s *Store) Read(ctx context.Context, fn func(*sql.Tx) error) error {
	return transaction(ctx, s.reader, &sql.TxOptions{ReadOnly: true}, fn)
}

func (s *Store) Close(ctx context.Context) error {
	readErr := s.reader.Close()
	_, optimizeErr := s.writer.ExecContext(ctx, "PRAGMA optimize")
	var busy, pages, done int
	checkpointErr := s.writer.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &pages, &done)
	if checkpointErr == nil && busy != 0 {
		checkpointErr = fmt.Errorf("WAL checkpoint busy (%d of %d pages)", done, pages)
	}
	return errors.Join(readErr, optimizeErr, checkpointErr, s.writer.Close())
}
