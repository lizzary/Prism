package gallery

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"prism/internal/events"
	"prism/internal/media"
)

type fileState struct {
	// Serialize changes of stored names while allowing media reads during staging.
	placementMu      sync.Mutex
	filesMu          sync.RWMutex
	trash            map[string]*deletedFile
	trashTimer       *time.Timer
	tagVersion       atomic.Int64
	pendingPlacement bool
	pendingMoves     []fileMove
}

// ResetAfterSnapshot invalidates file references retained from the previous
// timeline. Called while the library gate is exclusive.
func (g *Service) ResetAfterSnapshot() error {
	g.tagVersion.Add(1)
	return g.CloseFiles()
}

// MediaReadLock protects the lookup and opening of the bytes for a file revision.
func (g *Service) MediaReadLock(ctx context.Context) (func(), error) {
	for {
		g.filesMu.RLock()
		if !g.pendingPlacement {
			return g.filesMu.RUnlock, nil
		}
		g.filesMu.RUnlock()
		g.filesMu.Lock()
		err := g.retryPlacement(ctx)
		g.filesMu.Unlock()
		if err != nil {
			return nil, err
		}
	}
}

func (g *Service) retryPlacement(ctx context.Context) error {
	if !g.pendingPlacement {
		return nil
	}
	if len(g.pendingMoves) > 0 {
		if err := g.finishMoves(); err != nil {
			return err
		}
	}
	if err := media.Recover(ctx, g.session.Path, g.session.Store); err != nil {
		return err
	}
	g.pendingPlacement = false
	return nil
}

func (g *Service) fileEvent(kind string, groups []string, count int, bytes int64) {
	if g.bus != nil && count != 0 {
		g.bus.Emit(events.DomainEvent{Kind: kind, Groups: uniqueIDs(groups), Count: count, Bytes: bytes})
	}
}

type GroupLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type CoverPosition struct {
	Index int  `json:"index"`
	Total int  `json:"total"`
	Auto  bool `json:"auto"`
}
type ComfyDetail struct {
	Model     *string  `json:"model"`
	Seed      *string  `json:"seed"`
	Positive  *string  `json:"positive"`
	Negative  *string  `json:"negative"`
	Sampler   *string  `json:"sampler"`
	Scheduler *string  `json:"scheduler"`
	Steps     *int     `json:"steps"`
	CFG       *float64 `json:"cfg"`
	Denoise   *float64 `json:"denoise"`
}
type FileDetail struct {
	FileRef
	Group        GroupLabel     `json:"group"`
	ActiveConfig *ColorConfig   `json:"activeConfig"`
	ColorGroup   *ColorGroup    `json:"colorGroup"`
	Size         int64          `json:"size"`
	CreatedAt    string         `json:"createdAt"`
	ImportedAt   string         `json:"importedAt"`
	Tags         []Tag          `json:"tags"`
	Note         string         `json:"note"`
	Comfy        *ComfyDetail   `json:"comfy"`
	Cover        *CoverPosition `json:"cover"`
}

func (g *Service) File(ctx context.Context, id string) (FileDetail, error) {
	base := g.session.Version()
	var f FileDetail
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var seq int64
		const q = `SELECT f.seq,f.id,f.kind,f.name,f.ext,f.width,f.height,f.duration,substr(f.content_hash,1,12),g.id,g.name,f.size,f.created_at,f.imported_at,f.note FROM files f JOIN groups g ON g.id=f.group_id WHERE f.id=?`
		err := tx.QueryRowContext(ctx, q, id).Scan(&seq, &f.ID, &f.Kind, &f.Name, &f.Ext, &f.Width, &f.Height, &f.Duration, &f.V, &f.Group.ID, &f.Group.Name, &f.Size, &f.CreatedAt, &f.ImportedAt, &f.Note)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		f.CreatedAt = localTime(f.CreatedAt)
		f.ImportedAt = localTime(f.ImportedAt)
		list, active, err := configs(ctx, tx, f.Group.ID)
		if err != nil {
			return err
		}
		if active != nil {
			for _, c := range list {
				if c.ID == *active {
					f.ActiveConfig = &c
					break
				}
			}
			var color string
			err = tx.QueryRowContext(ctx, "SELECT color_group_id FROM file_colors WHERE file_seq=? AND config_id=?", seq, *active).Scan(&color)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if f.ActiveConfig != nil {
				for _, c := range f.ActiveConfig.ColorGroups {
					if c.ID == color {
						f.ColorGroup = &c
						break
					}
				}
			}
		}
		if f.Tags, err = visibleTags(ctx, tx, seq); err != nil {
			return err
		}
		var c ComfyDetail
		err = tx.QueryRowContext(ctx, "SELECT model,seed,positive,negative,sampler,scheduler,steps,cfg,denoise FROM file_comfy WHERE file_seq=?", seq).Scan(&c.Model, &c.Seed, &c.Positive, &c.Negative, &c.Sampler, &c.Scheduler, &c.Steps, &c.CFG, &c.Denoise)
		if err == nil {
			f.Comfy = &c
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		covers, err := g.groupCovers(ctx, tx, f.Group.ID, min(base, g.session.GroupVersion(f.Group.ID)))
		if err != nil {
			return err
		}
		for i, cover := range covers.refs {
			if cover.ID == id {
				f.Cover = &CoverPosition{Index: i, Total: len(covers.refs), Auto: covers.auto}
				break
			}
		}
		return nil
	})
	return f, err
}

type FilePatch struct {
	UserTags     *[]string
	Note         *string
	SetColor     bool
	ColorGroupID *string
}

func (g *Service) EditFile(ctx context.Context, id string, p FilePatch) (FileDetail, error) {
	var group string
	var tagsChanged, noteChanged bool
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		k, err := lookupFile(ctx, tx, id)
		if err != nil {
			return err
		}
		group = k.group
		if p.UserTags != nil {
			before, err := visibleTags(ctx, tx, k.seq)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM file_user_tags WHERE file_seq=?", k.seq); err != nil {
				return err
			}
			for _, tag := range labels(*p.UserTags) {
				if _, err = addUserTag(ctx, tx, k.seq, tag); err != nil {
					return err
				}
			}
			after, err := visibleTags(ctx, tx, k.seq)
			if err != nil {
				return err
			}
			tagsChanged = !sameTags(before, after)
		}
		if p.Note != nil {
			note, err := cleanNote(*p.Note)
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, "UPDATE files SET note=? WHERE seq=? AND note<>?", note, k.seq, note)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			noteChanged = n != 0
		}
		if p.SetColor {
			return setFileColor(ctx, tx, group, id, p.ColorGroupID)
		}
		return nil
	})
	if err != nil {
		return FileDetail{}, err
	}
	if p.SetColor {
		if tagsChanged {
			g.tagVersion.Add(1)
		}
		g.changed(group)
	} else if tagsChanged || noteChanged {
		g.edited([]string{group}, tagsChanged)
	}
	return g.File(ctx, id)
}
