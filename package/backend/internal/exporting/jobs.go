package exporting

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/platform"
	"prism/internal/tasks"
)

type Jobs struct {
	session   *library.Session
	scheduler *tasks.Scheduler
	gallery   *gallery.Service
	mu        sync.Mutex
	archives  map[string]*archive
}

func NewJobs(session *library.Session, scheduler *tasks.Scheduler, g *gallery.Service) *Jobs {
	return &Jobs{session: session, scheduler: scheduler, gallery: g, archives: make(map[string]*archive)}
}

func taskGroups(entries []Entry) []tasks.Group {
	seen := make(map[string]bool)
	var groups []tasks.Group
	for _, e := range entries {
		if !seen[e.GroupID] {
			seen[e.GroupID] = true
			groups = append(groups, tasks.Group{ID: e.GroupID, Name: e.GroupName})
		}
	}
	return groups
}

// Resolve the original by identity at the moment the file is opened. A moved
// file can still be exported, but a replacement must not inherit a stale name.
func (j *Jobs) original(ctx context.Context, e Entry) (*os.File, error) {
	release, err := j.session.Shared(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	unlock, err := j.gallery.MediaReadLock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var group, stored string
	err = j.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT group_id,stored_name FROM files WHERE id=? AND content_hash=?", e.ID, e.Hash).Scan(&group, &stored)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return media.OpenOriginal(j.session.Path, group, stored)
}

func transferError(err error) error {
	if platform.DiskFull(err) {
		return tasks.Failure{Code: "diskFull"}
	}
	return err
}

type transferResult struct {
	Files   int64  `json:"files"`
	Bytes   int64  `json:"bytes"`
	Skipped int64  `json:"skipped"`
	Dir     string `json:"dir,omitempty"`
	URL     string `json:"url,omitempty"`
	Name    string `json:"name,omitempty"`
}

func (r *transferResult) count(n int64, skipped bool) {
	if skipped {
		r.Skipped++
	} else {
		r.Files++
		r.Bytes += n
	}
}

// All plan paths use slash separators even on Windows. Enforce containment
// before conversion and again at each filesystem operation through os.Root.
func localPath(rel string) (string, error) {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\:") {
		return "", fs.ErrInvalid
	}
	return filepath.Localize(rel)
}

type archive struct {
	dir        *os.Root
	file, name string
	expires    time.Time
	timer      *time.Timer
}

func (j *Jobs) OpenDownload(id string) (*os.File, string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	a := j.archives[id]
	if a == nil || !time.Now().Before(a.expires) {
		return nil, "", fs.ErrNotExist
	}
	f, err := a.dir.Open(a.file)
	return f, a.name, err
}

func (j *Jobs) expire(id string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	a := j.archives[id]
	if a == nil {
		return
	}
	if err := a.dir.Remove(a.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Windows may keep an in-progress download open beyond the deadline.
		a.timer.Reset(time.Minute)
		return
	}
	_ = a.dir.Close()
	delete(j.archives, id)
}

// Close runs after joining this gallery's tasks and requests.
func (j *Jobs) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	var result error
	for id, a := range j.archives {
		a.timer.Stop()
		err := a.dir.Remove(a.file)
		if !errors.Is(err, fs.ErrNotExist) {
			result = errors.Join(result, err)
		}
		result = errors.Join(result, a.dir.Close())
		delete(j.archives, id)
	}
	return result
}
