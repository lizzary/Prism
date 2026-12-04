package exporting

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"github.com/oklog/ulid/v2"
	"golang.org/x/sync/errgroup"

	"prism/internal/platform"
	"prism/internal/tasks"
)

func (j *Jobs) Export(outputDir, conflict string, total int, prepare func(context.Context) ([]Entry, error)) (string, error) {
	if !filepath.IsAbs(outputDir) || (conflict != "keep" && conflict != "skip" && conflict != "overwrite") || prepare == nil {
		return "", fs.ErrInvalid
	}
	spec := tasks.Spec{Type: "export", Session: j.session.Path, Total: int64(total)}
	return j.scheduler.Submit(spec, func(ctx context.Context, p *tasks.Progress) (any, error) {
		result := transferResult{Dir: outputDir}
		entries, err := prepare(ctx)
		if err != nil {
			return result, err
		}
		p.SetGroups(taskGroups(entries))
		p.Report("copying", 0, int64(len(entries)))
		err = j.copyPlan(ctx, outputDir, conflict, entries, &result, p)
		return result, transferError(err)
	})
}

func (j *Jobs) copyPlan(ctx context.Context, outputDir, conflict string, entries []Entry, result *transferResult, p *tasks.Progress) error {
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return err
	}
	defer root.Close()
	// A keep-on-conflict rename must never take another planned file's name,
	// including names that a slower worker has yet to create.
	planned := make(map[string]bool, len(entries))
	for _, e := range entries {
		rel, err := localPath(e.RelPath)
		if err != nil {
			return err
		}
		for key := strings.ToLower(rel); key != "." && !planned[key]; key = filepath.Dir(key) {
			planned[key] = true
		}
	}
	var mu sync.Mutex
	workers, workCtx := errgroup.WithContext(ctx)
	workers.SetLimit(32) // scheduler has at most 32 process-wide work slots
	for _, e := range entries {
		if workCtx.Err() != nil {
			break
		}
		workers.Go(func() (err error) {
			// Scheduler.execute recovers its own goroutine. Report a worker
			// panic through the same failure path, preserving its stack in the log.
			defer func() {
				if v := recover(); v != nil {
					err = fmt.Errorf("copy worker panic: %v\n%s", v, debug.Stack())
				}
			}()
			return j.scheduler.Unit(workCtx, func() error {
				// A running unit completes even if the task is canceled.
				source, err := j.original(context.WithoutCancel(workCtx), e)
				skipped := errors.Is(err, fs.ErrNotExist)
				var n int64
				if !skipped {
					if err != nil {
						return err
					}
					defer source.Close()
					n, skipped, err = copyOriginal(root, e.RelPath, conflict, planned, source)
					if err != nil {
						return err
					}
				}
				mu.Lock()
				defer mu.Unlock()
				result.count(n, skipped)
				p.Report("copying", result.Files+result.Skipped, int64(len(entries)))
				return nil
			})
		})
	}
	return workers.Wait()
}

// NTFS checks name collisions as part of opening the destination. On a
// case-sensitive filesystem find the existing spelling for Windows semantics.
func diskName(root *os.Root, rel string) (string, error) {
	if runtime.GOOS == "windows" {
		return rel, nil
	}
	dir, err := root.Open(filepath.Dir(rel))
	if err != nil {
		return "", err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return "", err
	}
	for _, n := range names {
		if strings.EqualFold(filepath.Base(rel), n) {
			return filepath.Join(filepath.Dir(rel), n), nil
		}
	}
	return rel, nil
}

func copyOriginal(root *os.Root, rel, policy string, planned map[string]bool, source *os.File) (int64, bool, error) {
	target, err := localPath(rel)
	if err != nil {
		return 0, false, err
	}
	if err = root.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return 0, false, err
	}
	info, err := source.Stat()
	if err != nil {
		return 0, false, err
	}
	ext := filepath.Ext(target)
	stem := strings.TrimSuffix(target, ext)
	var out *os.File
	var name string
	for number := 0; ; number++ {
		name = target
		if number > 0 {
			name = stem + "(" + strconv.Itoa(number) + ")" + ext
			if planned[strings.ToLower(name)] {
				continue
			}
		}
		name, err = diskName(root, name)
		if err != nil {
			return 0, false, err
		}
		if policy == "overwrite" {
			// Copy to a private sibling so a full disk, hard link, or failed
			// copy cannot truncate an existing file.
			break
		}
		out, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
		if policy == "skip" {
			return 0, true, nil
		}
	}
	if err != nil {
		return 0, false, err
	}
	temp := name
	if policy == "overwrite" {
		temp = filepath.Join(filepath.Dir(name), ".prism-"+ulid.Make().String()+".tmp")
		out, err = root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return 0, false, err
		}
	}
	n, err := io.Copy(out, source)
	err = errors.Join(err, out.Close())
	if err == nil {
		err = root.Chtimes(temp, info.ModTime(), info.ModTime())
	}
	if err == nil && policy == "overwrite" {
		err = platform.RenameWithin(root, temp, name)
	}
	if err != nil {
		return 0, false, errors.Join(err, root.Remove(temp))
	}
	return n, false, nil
}
