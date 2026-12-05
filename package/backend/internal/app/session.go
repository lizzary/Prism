package app

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"prism/internal/config"
	"prism/internal/library"
	"prism/internal/settings"
	"prism/internal/tui"
)

func counts(ctx context.Context, s *library.Session, files, groups *int) error {
	return s.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM files), (SELECT count(*) FROM groups)").Scan(files, groups)
	})
}
func (a *application) refreshCounts() {
	res, release, err := a.Resources(a.ctx)
	if err != nil {
		return
	}
	defer release()
	unlock, err := res.Session.Shared(res.Lifetime)
	if err != nil {
		return
	}
	defer unlock()
	var files, groups int
	if err := counts(res.Lifetime, res.Session, &files, &groups); err == nil {
		a.update(func(s *tui.Snapshot) { s.Library.Files = files; s.Library.Groups = groups })
	}
}

func directorySize(ctx context.Context, path string) (int64, error) {
	var size int64
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // A completed upload or snapshot may have moved a temporary file.
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	return size, err
}
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (a *application) PatchSettings(ctx context.Context, raw []byte) (any, error) {
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, &failure{"invalid", "", errors.New("expected a JSON object")}
	}
	if err := a.lock(ctx); err != nil {
		return nil, err
	}
	defer a.op.Release(1)
	target := ""
	if field, ok := obj["dbPath"]; ok {
		if err := json.Unmarshal(field, &target); err != nil || !filepath.IsAbs(target) {
			return nil, &failure{"invalid", "dbPath", errors.New("dbPath must be absolute")}
		}
		var err error
		target, err = library.ValidatePath(target)
		if err != nil {
			return nil, &failure{"invalid", "dbPath", err}
		}
		delete(obj, "dbPath")
	}
	patch, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	if target != "" && (a.session == nil || !samePath(target, a.session.Path)) {
		return a.switchGallery(ctx, target, patch, len(obj) > 0)
	}
	if a.session == nil {
		return nil, &failure{"libraryUnavailable", "dbPath", errors.New("gallery unavailable")}
	}
	if len(obj) > 0 {
		if err := a.apply(ctx, patch); err != nil {
			return nil, err
		}
		a.publish()
	}
	return a.merged(), nil
}

func (a *application) apply(ctx context.Context, patch []byte) error {
	release, err := a.session.Shared(ctx)
	if err != nil {
		return err
	}
	defer release()
	values, err := settings.Patch(ctx, a.session, patch)
	if errors.Is(err, settings.ErrInvalid) {
		return &failure{"invalid", "", err}
	}
	if err != nil {
		return err
	}
	oldLanguage := a.values.Language
	if a.models != nil && values.GPU != a.values.GPU {
		a.models.Unload()
	}
	a.values = values
	a.gpu.Store(values.GPU)
	a.resources.Reminders.Changed()
	if oldLanguage != values.Language {
		a.bus.Publish("language", nil)
	}
	return nil
}
func (a *application) closeGallery(ctx context.Context) error {
	if a.stopCount != nil {
		a.stopCount()
		<-a.countDone
		a.stopCount = nil
	}
	if a.session == nil {
		return nil
	}
	a.endResources()
	a.indexWorkers.Wait()
	<-a.maintenanceDone
	a.requests.Wait()
	if err := a.scheduler.CancelSession(ctx, a.session.Path); err != nil {
		return err
	}
	a.resources.Ingest.Wait()
	a.resources.Index.Close()
	if a.models != nil {
		a.models.Unload()
		a.models.SetSelection("", "")
	}
	err := errors.Join(a.resources.Jobs.Close(), a.resources.Gallery.CloseFiles(), a.session.Close(ctx))
	a.resources = nil
	a.session = nil
	return err
}

func (a *application) switchGallery(ctx context.Context, target string, patch []byte, hasPatch bool) (any, error) {
	if hasPatch {
		if _, err := settings.Apply(settings.Defaults(), patch); err != nil {
			return nil, &failure{"invalid", "", err}
		}
	}
	a.switching.Store(true)
	defer a.switching.Store(false)
	oldPath := a.cfg.Library.Path
	var inherit *settings.Values
	if a.session != nil {
		old := a.values
		inherit = &old
	}
	if err := a.closeGallery(context.WithoutCancel(ctx)); err != nil {
		return nil, a.restore(oldPath, err)
	}
	if err := a.attach(ctx, target, inherit); err != nil {
		return nil, a.restore(oldPath, &failure{"libraryUnavailable", "dbPath", err})
	}
	c := a.cfg
	c.Library.Path = a.session.Path
	if err := config.Save(a.home, c); err != nil {
		return nil, a.restore(oldPath, err)
	}
	if hasPatch {
		if err := a.apply(ctx, patch); err != nil {
			return nil, a.restore(oldPath, errors.Join(err, config.Save(a.home, a.cfg)))
		}
	}
	a.cfg = c
	a.publish()
	a.describe(a.ctx)
	a.bus.Publish("reset", nil)
	return a.merged(), nil
}

// A disconnected caller must never prevent restoring the previous gallery.
func (a *application) restore(path string, cause error) error {
	ctx := context.WithoutCancel(a.ctx)
	if err := a.closeGallery(ctx); err != nil {
		cause = errors.Join(cause, err)
	}
	if err := a.attach(ctx, path, nil); err != nil {
		a.problem(path, err)
		return errors.Join(cause, fmt.Errorf("reopen previous gallery: %w", err))
	}
	a.publish()
	a.describe(a.ctx)
	return cause
}
