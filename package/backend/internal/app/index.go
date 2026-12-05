package app

import (
	"context"
	"database/sql"
	"errors"

	"prism/internal/httpapi"
	"prism/internal/indexing"
)

func (a *application) startIndexWorkers(res *httpapi.Resources) {
	sub := a.bus.Subscribe()
	a.indexWorkers.Go(func() {
		defer sub.Close()
		for {
			select {
			case <-res.Lifetime.Done():
				return
			case <-sub.Ready():
				for _, event := range sub.Drain() {
					if event.Topic != "library" {
						continue
					}
					a.bus.Publish("snapshots", nil)
					release, err := res.Session.Shared(res.Lifetime)
					if err == nil {
						err = res.Index.Sync(res.Lifetime)
						release()
					}
					if err != nil && res.Lifetime.Err() == nil {
						a.logger.Warn("Refreshing index status", "error", err)
					}
				}
			}
		}
	})
	a.indexWorkers.Go(func() { res.Reminders.Run(res.Lifetime) })
}

func (a *application) DismissReminder(ctx context.Context, id string, mute bool) (indexing.ReminderOptions, error) {
	if err := a.lock(ctx); err != nil {
		return indexing.ReminderOptions{}, err
	}
	defer a.op.Release(1)
	if a.resources == nil {
		return indexing.ReminderOptions{}, &failure{"libraryUnavailable", "", errors.New("gallery unavailable")}
	}
	previous, err := a.resources.Reminders.Dismiss(ctx, id, mute)
	if errors.Is(err, sql.ErrNoRows) {
		return previous, &failure{"notFound", "id", err}
	}
	if err == nil && mute {
		// Dismiss persisted these two preferences under the same application
		// lock used by PATCH /api/settings.
		a.values.Indexing.Auto.Backlog.Remind = false
		a.values.Indexing.Auto.Age.Remind = false
		a.publish()
	}
	return previous, err
}
