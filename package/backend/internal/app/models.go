package app

import (
	"context"
	"errors"
	"path/filepath"

	"prism/internal/engine"
	"prism/internal/gpuinference"
	"prism/internal/models"
	"prism/internal/settings"
	"prism/internal/tasks"
)

func (a *application) initModels() {
	service := models.New(models.Options{
		Directory: filepath.Join(a.home, "model"), Dependence: filepath.Join(a.home, "dependence"),
		Sources: a.cfg.Models.Sources.ByID(), Parallelism: tasks.Parallelism(a.cfg.Performance.Parallelism),
		Scheduler: a.scheduler, Bus: a.bus, Downloaded: a.modelDownloaded, Logger: a.logger,
	})
	a.mu.Lock()
	a.models = service
	a.gpuInference = gpuinference.New(filepath.Join(a.home, "dependence"), a.scheduler, service.WithGPUChange, engine.VerifyGPUAt,
		func(status gpuinference.Status) { a.bus.Publish("gpuInference", status) })
	a.mu.Unlock()
}

func selectedID(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

func (a *application) syncModelSelection() {
	m := a.values.Models
	a.models.SetSelection(selectedID(m.Tagging), selectedID(m.Embedding))
}

func (a *application) ModelList() models.List { return a.models.List() }

func (a *application) GPUInference() gpuinference.Status { return a.gpuInference.Status() }

func (a *application) StartGPUInference(ctx context.Context, action, deviceID string) (string, error) {
	if err := a.lock(ctx); err != nil {
		return "", err
	}
	defer a.op.Release(1)
	return a.gpuInference.Start(action, deviceID)
}

func (a *application) DownloadModel(ctx context.Context, id string, again bool) (string, error) {
	if err := a.lock(ctx); err != nil {
		return "", err
	}
	defer a.op.Release(1)
	task, err := a.models.Download(id, again)
	if errors.Is(err, models.ErrUnknown) {
		return "", &failure{"notFound", "id", err}
	}
	if errors.Is(err, models.ErrConflict) {
		return "", &failure{"conflict", "id", err}
	}
	return task, err
}

// Downloads survive a gallery switch. Select against the gallery open at
// completion, after any in-flight switch or explicit selection has finished.
func (a *application) modelDownloaded(id, kind string) error {
	if err := a.op.Acquire(a.ctx, 1); err != nil {
		return err
	}
	defer a.op.Release(1)
	if a.session == nil || a.stopping.Load() {
		return nil
	}
	if current := a.values.Models.Selected(kind); current != nil && a.models.Ready(*current) {
		return nil
	}
	return a.selectModel(a.ctx, kind, id)
}

func (a *application) UseModel(ctx context.Context, id string) (*string, error) {
	if err := a.lock(ctx); err != nil {
		return nil, err
	}
	defer a.op.Release(1)
	kind, ok := a.models.Kind(id)
	if !ok {
		return nil, &failure{"notFound", "id", errors.New("unknown model")}
	}
	if a.session == nil {
		return nil, &failure{"libraryUnavailable", "", errors.New("gallery unavailable")}
	}
	if !a.models.Ready(id) {
		return nil, &failure{"conflict", "id", errors.New("model is not downloaded")}
	}
	previous := a.values.Models.Selected(kind)
	if previous != nil && *previous == id {
		return previous, nil
	}
	return previous, a.selectModel(ctx, kind, id)
}

func (a *application) selectModel(ctx context.Context, kind, id string) error {
	release, err := a.session.Shared(ctx)
	if err != nil {
		return err
	}
	defer release()
	v, err := settings.SelectModel(ctx, a.session, kind, id)
	if err != nil {
		return err
	}
	a.values = v
	a.syncModelSelection()
	a.publish()
	a.bus.InvalidateLibrary()
	a.resources.Reminders.Changed()
	return a.resources.Index.Sync(ctx)
}
