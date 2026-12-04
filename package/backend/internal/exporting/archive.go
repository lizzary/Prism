package exporting

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"prism/internal/exporting/naming"
	"prism/internal/tasks"
)

func (j *Jobs) Pack(entries []Entry, now time.Time) (string, error) {
	spec := tasks.Spec{Type: "download", Session: j.session.Path, Total: int64(len(entries)), Groups: taskGroups(entries)}
	for _, e := range entries {
		rel, err := localPath(e.RelPath)
		if err != nil || filepath.Base(rel) != rel {
			return "", fs.ErrInvalid
		}
	}
	group := "文件"
	if len(spec.Groups) == 1 {
		spec.Group = &spec.Groups[0]
		if name := naming.Finish(naming.Clean(spec.Group.Name)); name != "" {
			group = name
		}
	}
	name := "Prism-" + group + "-" + now.Local().Format("2006-01-02_15-04-05") + ".zip"
	return j.scheduler.Submit(spec, func(ctx context.Context, p *tasks.Progress) (any, error) {
		result := transferResult{}
		err := j.pack(ctx, entries, name, &result, p)
		return result, transferError(err)
	})
}

func (j *Jobs) pack(ctx context.Context, entries []Entry, name string, result *transferResult, p *tasks.Progress) (err error) {
	root, err := os.OpenRoot(j.session.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	temp, err := root.OpenRoot("temp")
	if err != nil {
		return err
	}
	file := p.ID() + ".zip"
	out, err := temp.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		temp.Close()
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, temp.Remove(file), temp.Close())
		}
	}()
	archiveWriter := zip.NewWriter(out)
	for _, e := range entries {
		err = j.scheduler.Unit(ctx, func() error {
			source, err := j.original(context.WithoutCancel(ctx), e)
			if errors.Is(err, fs.ErrNotExist) {
				result.count(0, true)
				return nil
			}
			if err != nil {
				return err
			}
			defer source.Close()
			n, err := storeOriginal(archiveWriter, source, e.RelPath)
			if err == nil {
				result.count(n, false)
			}
			return err
		})
		if err != nil {
			break
		}
		p.Report("packing", result.Files+result.Skipped, int64(len(entries)))
	}
	err = errors.Join(err, archiveWriter.Close(), out.Close(), ctx.Err())
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	a := &archive{dir: temp, file: file, name: name, expires: time.Now().Add(time.Hour)}
	a.timer = time.AfterFunc(time.Hour, func() { j.expire(p.ID()) })
	j.archives[p.ID()] = a
	result.URL = "/api/downloads/" + p.ID()
	result.Name = name
	return nil
}

func storeOriginal(w *zip.Writer, original *os.File, name string) (int64, error) {
	info, err := original.Stat()
	if err != nil {
		return 0, err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return 0, err
	}
	header.Name = name
	header.Method = zip.Store
	entry, err := w.CreateHeader(header)
	if err != nil {
		return 0, err
	}
	return io.Copy(entry, original)
}
