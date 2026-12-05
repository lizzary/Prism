// Package ingest runs upload and local import through the same media pipeline.
package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/platform"
	"prism/internal/settings"
	"prism/internal/tasks"
)

type Service struct {
	session   *library.Session
	gallery   *gallery.Service
	media     *media.Service
	index     *indexing.Service
	scheduler *tasks.Scheduler
	bus       *events.Bus
	log       *slog.Logger
	idle      time.Duration
	available func(string) (uint64, error)

	mu       sync.Mutex
	uploads  map[string]*upload
	reserved uint64
	monitors sync.WaitGroup
}

func New(session *library.Session, g *gallery.Service, m *media.Service, index *indexing.Service, scheduler *tasks.Scheduler, bus *events.Bus, log *slog.Logger) *Service {
	return &Service{session: session, gallery: g, media: m, index: index, scheduler: scheduler, bus: bus, log: log, idle: 2 * time.Minute, available: freeBytes, uploads: make(map[string]*upload)}
}

func (s *Service) batchEnded(group string, result *Result) {
	s.bus.Emit(events.DomainEvent{Kind: "ingestFinished", Groups: []string{group}, Count: result.Added + result.Overwritten})
}

// Wait joins temporary-file cleanup after the session's tasks and HTTP receivers finish.
func (s *Service) Wait() { s.monitors.Wait() }

type Entry struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Type       string    `json:"type"`
	ModifiedAt time.Time `json:"modifiedAt"`
}
type Accepted struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Slot  int    `json:"slot"`
}
type Rejected struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}
type Manifest struct {
	TaskID   string     `json:"taskId"`
	Accepted []Accepted `json:"accepted"`
	Skipped  []Rejected `json:"skipped"`
}
type Result struct {
	Added        int        `json:"added"`
	Overwritten  int        `json:"overwritten"`
	Skipped      int        `json:"skipped"`
	Failed       []Rejected `json:"failed"`
	SkippedFiles []Rejected `json:"skippedFiles,omitempty"`
}

type inputError struct{ code, field, msg string }

func (e inputError) Error() string { return e.msg }
func (e inputError) Code() string  { return e.code }
func (e inputError) Field() string { return e.field }

func candidate(name, mime string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".mp4", ".mov", ".m4v", ".mkv", ".webm":
		return true
	}
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp", "image/x-ms-bmp", "image/tiff", "video/mp4", "video/x-m4v", "video/quicktime", "video/webm", "video/x-matroska":
		return true
	}
	return false
}

func (s *Service) options(ctx context.Context, groupID string) (*tasks.Group, string, error) {
	release, err := s.session.Shared(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()
	name, err := s.gallery.GroupName(ctx, groupID)
	if err != nil {
		return nil, "", err
	}
	v, err := settings.Get(ctx, s.session)
	return &tasks.Group{ID: groupID, Name: name}, v.Conflict, err
}

type preparedFile struct {
	entry  Entry
	path   string
	meta   media.Metadata
	upload settings.Upload
	full   bool
	err    error
}

func (s *Service) prepare(ctx context.Context, path string, e Entry) preparedFile {
	file := preparedFile{entry: e, path: path}
	file.err = s.scheduler.Unit(ctx, func() error {
		release, err := s.session.Shared(ctx)
		if err != nil {
			return err
		}
		opts, err := settings.Get(ctx, s.session)
		release()
		if err != nil {
			return err
		}
		file.upload = opts.Indexing.Upload
		file.full = file.upload.On && slices.Contains(file.upload.Kinds, "metadata")
		file.meta, err = s.media.PrepareFile(ctx, path, e.ModifiedAt, file.full)
		return err
	})
	return file
}

func (s *Service) process(ctx context.Context, groupID, policy, path string, e Entry, result *Result) error {
	return s.commit(ctx, groupID, policy, s.prepare(ctx, path, e), result)
}

func (s *Service) commit(ctx context.Context, groupID, policy string, file preparedFile, result *Result) error {
	var id string
	var overwritten bool
	upload, meta, path, e := file.upload, file.meta, file.path, file.entry
	err := file.err
	if err == nil {
		err = s.scheduler.Unit(ctx, func() error {
			var write func(context.Context, *sql.Tx, int64) error
			var err error
			if upload.On {
				if policy == "skip" {
					release, err := s.session.Shared(ctx)
					if err != nil {
						return err
					}
					skip, err := s.gallery.ShouldSkip(ctx, groupID, e.Name, meta.Ext)
					release()
					if err != nil || skip {
						return err
					}
				}
				write, err = s.index.PrepareUpload(ctx, path, meta, upload.Kinds)
				if err != nil {
					return err
				}
			}
			release, err := s.session.Shared(ctx)
			if err != nil {
				return err
			}
			defer release()
			// Once placement starts, finish this file at a consistent boundary.
			id, overwritten, err = s.gallery.CommitIndexedFile(context.WithoutCancel(ctx), groupID, e.Name, path, policy, meta, file.full, write)
			return err
		})
	}
	var coded interface{ Code() string }
	switch {
	case err == nil:
		if id == "" {
			result.Skipped++
			result.SkippedFiles = append(result.SkippedFiles, Rejected{e.Name, "duplicate"})
		} else if overwritten {
			result.Overwritten++
		} else {
			result.Added++
		}
	case errors.Is(err, media.ErrUnsupported):
		result.Skipped++
		result.Failed = append(result.Failed, Rejected{e.Name, "unsupported"})
	case errors.Is(err, media.ErrUnreadable):
		result.Skipped++
		result.Failed = append(result.Failed, Rejected{e.Name, "unreadable"})
	case errors.As(err, &coded) && (coded.Code() == "notFound" || coded.Code() == "groupMissing"):
		return tasks.Failure{Code: "groupMissing"}
	case errors.Is(err, context.Canceled):
		return err
	case platform.DiskFull(err):
		return tasks.Failure{Code: "diskFull"}
	default:
		s.log.Error("File ingest failed", "name", e.Name, "error", err)
		result.Failed = append(result.Failed, Rejected{e.Name, "internal"})
		return err
	}
	return nil
}

// copyTemp closes the file before exposing its path to the processing lane.
func (s *Service) copyTemp(src io.Reader) (string, int64, error) {
	f, err := os.CreateTemp(filepath.Join(s.session.Path, "temp"), "ingest-*")
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", n, err
	}
	return f.Name(), n, nil
}
func (s *Service) reserve(size int64) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	space, err := s.available(s.session.Path)
	if err != nil {
		return nil, err
	}
	const margin = 1 << 30
	if space < margin || space-margin < s.reserved || uint64(size) > space-margin-s.reserved {
		return nil, inputError{"diskFull", "", "Insufficient disk space for file and 1 GiB reserve."}
	}
	s.reserved += uint64(size)
	return func() { s.mu.Lock(); s.reserved -= uint64(size); s.mu.Unlock() }, nil
}

// Import accepts one local file or the regular files directly in a directory.
func (s *Service) Import(ctx context.Context, groupID, source string) (string, error) {
	release, err := s.session.Shared(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return s.ImportPaths(ctx, groupID, []string{source}, "")
}

// ImportPaths submits one batch under the caller's shared library gate.
func (s *Service) ImportPaths(ctx context.Context, groupID string, sources []string, initiator string) (string, error) {
	if len(sources) == 0 {
		return "", inputError{"invalid", "paths", "Expected file or directory paths."}
	}
	var paths []string
	for _, source := range sources {
		if !filepath.IsAbs(source) {
			return "", inputError{"invalid", "paths", "Expected absolute paths."}
		}
		st, err := os.Stat(source)
		if err != nil {
			return "", inputError{"invalid", "paths", "Cannot read import source."}
		}
		switch {
		case st.Mode().IsRegular():
			paths = append(paths, source)
		case st.IsDir():
			entries, err := os.ReadDir(source)
			if err != nil {
				return "", inputError{"invalid", "paths", "Cannot read source directory."}
			}
			for _, e := range entries {
				if e.Type().IsRegular() && candidate(e.Name(), "") {
					paths = append(paths, filepath.Join(source, e.Name()))
				}
			}
		default:
			return "", inputError{"invalid", "paths", "Expected a regular file or directory."}
		}
	}
	name, err := s.gallery.GroupName(ctx, groupID)
	if err != nil {
		return "", err
	}
	val, err := settings.Get(ctx, s.session)
	if err != nil {
		return "", err
	}
	policy := val.Conflict
	spec := tasks.Spec{Type: "import", Session: s.session.Path, Initiator: initiator, Group: &tasks.Group{ID: groupID, Name: name}, Label: filepath.Base(sources[0])}
	return s.scheduler.Submit(spec, func(ctx context.Context, p *tasks.Progress) (any, error) {
		result := Result{Failed: []Rejected{}}
		defer s.batchEnded(groupID, &result)
		total := int64(len(paths))
		p.Report("importing", 0, total)
		for i, path := range paths {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			err := s.importOne(ctx, groupID, policy, path, &result)
			if err != nil {
				return result, err
			}
			p.Report("importing", int64(i+1), total)
		}
		return result, nil
	})
}

func (s *Service) importOne(ctx context.Context, groupID, policy, path string, result *Result) error {
	src, err := os.Open(path)
	if err != nil {
		result.Failed = append(result.Failed, Rejected{filepath.Base(path), "unreadable"})
		return nil
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("import source changed: %s", path)
	}
	release, err := s.reserve(st.Size())
	if err != nil {
		var e inputError
		if errors.As(err, &e) {
			return tasks.Failure{Code: e.code}
		}
		return err
	}
	defer release()
	var tmp string
	err = s.scheduler.Unit(ctx, func() error {
		var n int64
		var copyErr error
		tmp, n, copyErr = s.copyTemp(io.LimitReader(src, st.Size()+1))
		if copyErr == nil && n != st.Size() {
			_ = os.Remove(tmp)
			return fmt.Errorf("import source changed size: %s", path)
		}
		return copyErr
	})
	if err != nil {
		if platform.DiskFull(err) {
			return tasks.Failure{Code: "diskFull"}
		}
		return err
	}
	defer os.Remove(tmp)
	return s.process(ctx, groupID, policy, tmp, Entry{Name: filepath.Base(path), ModifiedAt: st.ModTime()}, result)
}
