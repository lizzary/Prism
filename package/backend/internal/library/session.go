// Package library owns the resources and concurrency gate for one open gallery.
package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/sync/semaphore"

	"prism/internal/platform"
	"prism/internal/store"
)

var (
	ErrLocked = errors.New("这个数据库目录已被另一个 Prism 打开")
	ErrBusy   = errors.New("图库正在执行独占操作")
	ErrClosed = errors.New("图库已关闭")
)

// ValidatePath resolves links in the existing prefix, even for a directory
// which will be created, so an alias cannot bypass the nested-library check.
func ValidatePath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("图库目录必须使用绝对路径")
	}
	path = filepath.Clean(path)
	existing := path
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", err
		}
		existing = parent
	}
	base, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	suffix, err := filepath.Rel(existing, path)
	if err != nil {
		return "", err
	}
	path = filepath.Join(base, suffix)
	for child := path; filepath.Dir(child) != child; child = filepath.Dir(child) {
		switch strings.ToLower(filepath.Base(child)) {
		case "library", "history", "cache", "trash", "temp":
			_, err := os.Stat(filepath.Join(filepath.Dir(child), "prism.db"))
			if err == nil {
				return "", errors.New("不能在图库的内部目录中创建图库")
			}
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
	}
	if err := checkDestination(path); err != nil {
		return "", err
	}
	return path, nil
}

// A directory without a database must be empty. Check this during preflight
// so rejecting an ordinary user folder does not even leave a lock file there.
func checkDestination(path string) error {
	info, err := os.Lstat(filepath.Join(path, "prism.db"))
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("prism.db 必须是普通文件")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != ".prism.lock" {
			return errors.New("新图库需要空目录，以免修改已有文件")
		}
	}
	return nil
}

const exclusiveWeight = math.MaxInt32

type Session struct {
	Path                 string
	New                  bool
	Store                *store.Store
	lock                 *flock.Flock
	gate                 *semaphore.Weighted
	closed               bool // protected by gate
	restorePending       bool // protected by gate
	versionMu            sync.RWMutex
	baseVersion, version int64
	groups               map[string]int64
}

var lastVersion atomic.Int64

func nextVersion() int64 {
	for {
		last := lastVersion.Load()
		next := max(time.Now().UnixMilli(), last+1)
		if lastVersion.CompareAndSwap(last, next) {
			return next
		}
	}
}

func Open(ctx context.Context, path string, parallelism int) (*Session, error) {
	return OpenWithRecovery(ctx, path, parallelism, nil)
}

// OpenWithRecovery replays an interrupted snapshot before startup maintenance
// can clean temporary files or inspect a partially restored library.
func OpenWithRecovery(ctx context.Context, path string, parallelism int, recoverSnapshot func(context.Context, *Session, string) error) (_ *Session, err error) {
	path, err = ValidatePath(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(path, ".prism.lock")
	if err := platform.CheckPrivateFile(lockPath); err != nil {
		return nil, err
	}
	lock := flock.New(lockPath)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrLocked
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, lock.Unlock())
		}
	}()

	if err := checkDestination(path); err != nil {
		return nil, err
	}
	db, created, err := store.Open(ctx, filepath.Join(path, "prism.db"), parallelism)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, db.Close(context.WithoutCancel(ctx)))
		}
	}()

	base := nextVersion()
	session := &Session{Path: path, New: created, Store: db, lock: lock,
		gate: semaphore.NewWeighted(exclusiveWeight), baseVersion: base, version: base, groups: make(map[string]int64)}
	var pending string
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM library_state
			WHERE key='snapshot.loading' AND value NOT IN ('','null')),'')`).Scan(&pending)
	}); err != nil {
		return nil, err
	}
	if pending != "" {
		if recoverSnapshot == nil {
			return nil, errors.New("图库包含尚未完成的快照载入，需要先恢复快照")
		}
		if err := recoverSnapshot(ctx, session, pending); err != nil {
			return nil, fmt.Errorf("恢复快照 %s: %w", pending, err)
		}
	}
	if err := prepareLayout(ctx, path); err != nil {
		return nil, err
	}
	return session, nil
}

func prepareLayout(ctx context.Context, path string) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range []string{"library", "library/groups", "cache", "cache/previews", "trash", "temp"} {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(path, dir)
		err := root.Mkdir(dir, 0700)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe gallery directory: %s", target)
		}
	}
	temp, err := root.OpenRoot("temp")
	if err != nil {
		return err
	}
	defer temp.Close()
	entries, err := fs.ReadDir(temp.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := temp.RemoveAll(entry.Name()); err != nil {
			return fmt.Errorf("clean temporary files: %w", err)
		}
	}
	return nil
}

func (s *Session) Shared(ctx context.Context) (func(), error) {
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.gate.Acquire(wait, 1); err != nil {
		if ctx.Err() == nil {
			return nil, ErrBusy
		}
		return nil, err
	}
	if s.closed {
		s.gate.Release(1)
		return nil, ErrClosed
	}
	if s.restorePending {
		s.gate.Release(1)
		return nil, ErrBusy
	}
	return func() { s.gate.Release(1) }, nil
}

// MarkRestorePending must be called under the exclusive gate. A failed restore
// may be retried, but ordinary readers must never observe partially replaced files.
func (s *Session) MarkRestorePending(pending bool) { s.restorePending = pending }

func (s *Session) Exclusive(ctx context.Context) (func(), error) {
	if err := s.gate.Acquire(ctx, exclusiveWeight); err != nil {
		return nil, err
	}
	if s.closed {
		s.gate.Release(exclusiveWeight)
		return nil, ErrClosed
	}
	return func() { s.gate.Release(exclusiveWeight) }, nil
}

func (s *Session) Close(ctx context.Context) error {
	release, err := s.Exclusive(ctx)
	if errors.Is(err, ErrClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	s.closed = true
	return errors.Join(s.Store.Close(ctx), s.lock.Unlock())
}

func (s *Session) Version() int64 {
	s.versionMu.RLock()
	defer s.versionMu.RUnlock()
	return s.version
}

func (s *Session) GroupVersion(id string) int64 {
	s.versionMu.RLock()
	defer s.versionMu.RUnlock()
	if v, ok := s.groups[id]; ok {
		return v
	}
	return s.baseVersion
}

// Changed advances the gallery version and every affected group's version
// after a committed mutation. A gallery-wide change can omit group IDs.
func (s *Session) Changed(groupIDs ...string) {
	s.versionMu.Lock()
	defer s.versionMu.Unlock()
	s.version = nextVersion()
	for _, id := range groupIDs {
		s.groups[id] = s.version
	}
}
