package indexing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"prism/internal/gallery"
	"prism/internal/indexing/vector"
	"prism/internal/media"
	"prism/internal/models"
)

type result struct {
	id, hash, builder    string
	rev                  int64
	seq                  int64
	failed, skip, reused bool
	rowChanged           bool
	model                models.Result
	meta                 media.Metadata
}

func (s *Service) imageResult(ctx context.Context, model *models.Session, f *os.File, hash, kind string) (models.Result, error) {
	if kind == "video" {
		poster, err := s.media.OpenPreview(hash, "original")
		if errors.Is(err, os.ErrNotExist) {
			if _, err = s.media.GenerateMissing(ctx, f, hash); err == nil {
				poster, err = s.media.OpenPreview(hash, "original")
			}
		}
		if err != nil {
			return models.Result{}, err
		}
		defer poster.Close()
		f = poster
	}
	st, err := f.Stat()
	if err != nil {
		return models.Result{}, err
	}
	pic, err := media.DecodeStill(f, st.Size())
	if err != nil {
		return models.Result{}, err
	}
	input, err := model.Prepare(pic)
	if err != nil {
		return models.Result{}, err
	}
	out, err := model.Images(ctx, [][]float32{input})
	if err != nil {
		return models.Result{}, err
	}
	if len(out) != 1 {
		return models.Result{}, fmt.Errorf("model returned %d results for one file", len(out))
	}
	return out[0], nil
}
func (s *Service) PrepareUpload(ctx context.Context, path string, m media.Metadata, requested []string) (func(context.Context, *sql.Tx, int64) error, error) {
	selected := s.selected()
	var results [3]*result
	for i, k := range kinds {
		builder := selected[i].ID
		if builder == "" || !slices.Contains(requested, k) {
			continue
		}
		r := &result{hash: m.Hash, builder: builder}
		results[i] = r
		if i == 2 {
			continue
		}
		err := s.models.WithModel(ctx, builder, s.gpu != nil && s.gpu(), func(model *models.Session) error {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			r.model, err = s.imageResult(ctx, model, f, m.Hash, m.Kind)
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			r.failed = true
		}
	}
	return func(ctx context.Context, tx *sql.Tx, seq int64) error {
		at := time.Now().UTC().Format(time.RFC3339Nano)
		for i, r := range results {
			if r != nil {
				r.seq = seq
				if err := r.write(ctx, tx, i, at, false); err != nil {
					return err
				}
			}
		}
		return nil
	}, nil
}

type target struct{ id, previous string }

// Read the version and open its bytes together. Model preprocessing and inference
// run only after releasing both the media lock and the session gate.
func (s *Service) build(ctx context.Context, t target, i int, builder string, model *models.Session, force bool) (result, error) {
	r := result{id: t.id, builder: builder}
	var group, name, kind, created string
	var f *os.File
	var openErr error
	release, err := s.session.Shared(ctx)
	if err != nil {
		return r, err
	}
	unlock, err := s.gallery.MediaReadLock(ctx)
	if err != nil {
		release()
		return r, err
	}
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		const q = `SELECT f.seq,f.group_id,f.stored_name,f.kind,f.created_at,f.content_hash,f.meta_rev,coalesce(r.built_at,''),
 coalesce(r.built_by=? AND r.failed=0 AND r.content_hash=f.content_hash,0)
 FROM files f LEFT JOIN index_records r ON r.file_seq=f.seq AND r.kind=? WHERE f.id=?`
		var built string
		var fresh bool
		err := tx.QueryRowContext(ctx, q, builder, kinds[i], t.id).Scan(&r.seq, &group, &name, &kind, &created, &r.hash, &r.rev, &built, &fresh)
		if errors.Is(err, sql.ErrNoRows) {
			r.skip = true
			return nil
		}
		if err != nil {
			return err
		}
		if i == 1 && (!force || built != t.previous) {
			r.reused, err = vector.Exists(ctx, tx, builder, r.hash)
			if err != nil {
				return err
			}
			fresh = fresh && r.reused
		}
		if fresh && (!force || built != t.previous) {
			r.skip = true
			return nil
		}
		if r.reused {
			return nil
		}
		f, openErr = media.OpenOriginal(s.session.Path, group, name)
		return nil
	})
	unlock()
	release()
	if f != nil {
		defer f.Close()
	}
	if err != nil || r.skip || r.reused {
		return r, err
	}
	if openErr != nil {
		r.failed = true
		return r, nil
	}
	if i == 2 {
		fallback, err := time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return r, err
		}
		r.meta, err = s.media.PrepareOpened(ctx, f, fallback, true)
		r.failed = err != nil
	} else {
		r.model, err = s.imageResult(ctx, model, f, r.hash, kind)
		r.failed = err != nil
	}
	return r, ctx.Err()
}

func (r *result) write(ctx context.Context, tx *sql.Tx, i int, at string, existing bool) error {
	hash := r.hash
	if !r.failed {
		switch i {
		case 0:
			tags := make([]gallery.Tag, len(r.model.Tags))
			for j, t := range r.model.Tags {
				score := float64(t.Confidence)
				tags[j] = gallery.Tag{Name: t.Name, Score: &score}
			}
			if err := gallery.WriteModelTags(ctx, tx, r.seq, tags); err != nil {
				return err
			}
		case 1:
			if !r.reused {
				if err := vector.Put(ctx, tx, r.builder, hash, at, r.model.Vector); err != nil {
					return err
				}
			}
		case 2:
			if existing {
				if err := gallery.WriteMetadata(ctx, tx, r.seq, r.meta); err != nil {
					return err
				}
				hash = r.meta.Hash
			}
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO index_records(file_seq,kind,built_by,built_at,content_hash,failed) VALUES(?,?,?,?,?,?)
 ON CONFLICT(file_seq,kind) DO UPDATE SET built_by=excluded.built_by,built_at=excluded.built_at,content_hash=excluded.content_hash,failed=excluded.failed`, r.seq, kinds[i], r.builder, at, hash, r.failed)
	return err
}

// Compare in the write transaction. A move keeps the result valid. Reused
// SQLite rowids after a delete never match the previous external file ID.
func (r *result) commit(ctx context.Context, tx *sql.Tx, i int, at string) (string, error) {
	if r.skip {
		return "", nil
	}
	var group string
	err := tx.QueryRowContext(ctx, `SELECT group_id FROM files WHERE seq=? AND id=? AND content_hash=? AND (?<>2 OR meta_rev=?)`, r.seq, r.id, r.hash, i, r.rev).Scan(&group)
	if errors.Is(err, sql.ErrNoRows) {
		r.skip = true
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if i == 2 && !r.failed {
		m := r.meta
		const query = `SELECT NOT(width=? AND height=? AND duration IS ? AND size=? AND
			content_hash=? AND created_at=? AND coalesce(tone,'')=?) FROM files WHERE seq=?`
		err = tx.QueryRowContext(ctx, query, m.Width, m.Height, m.Duration, m.Size, m.Hash, m.CreatedAt.UTC().Format(time.RFC3339Nano), m.Tone, r.seq).Scan(&r.rowChanged)
		if err != nil {
			return "", err
		}
	}
	return group, r.write(ctx, tx, i, at, true)
}
