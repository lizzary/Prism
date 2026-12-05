// Package search queries one open gallery and caches its visible tag vocabulary.
package search

import (
	"context"
	"database/sql"
	"sync"

	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/models"
	"prism/internal/tasks"
)

type Service struct {
	session    *library.Session
	gallery    *gallery.Service
	mu         sync.Mutex
	version    int64
	vocabulary []TagCount
	models     *models.Service
	scheduler  *tasks.Scheduler
	pictures   queryImages
}

func New(session *library.Session, g *gallery.Service, modelService *models.Service, scheduler *tasks.Scheduler) *Service {
	return &Service{session: session, gallery: g, models: modelService, scheduler: scheduler, pictures: queryImages{entries: make(map[string]*queryImage)}}
}

type TagCount struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
	User   int    `json:"user"`
	Source string `json:"source"`
}
type Index struct {
	Tags  []TagCount `json:"tags"`
	Files int        `json:"files"`
}
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Sample struct {
	File  gallery.FileRef `json:"file"`
	Group Group           `json:"group"`
}

const modelVisible = `NOT EXISTS(SELECT 1 FROM file_hidden_tags h WHERE h.file_seq=m.file_seq AND h.key=m.key)`
const userVisible = `NOT EXISTS(SELECT 1 FROM file_model_tags m WHERE m.file_seq=u.file_seq AND m.key=u.key AND ` + modelVisible + `)`

func each(ctx context.Context, tx *sql.Tx, query string, args []any, visit func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Service) tags(ctx context.Context, tx *sql.Tx, version int64) ([]TagCount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vocabulary != nil && s.version == version {
		return s.vocabulary, nil
	}
	const query = `WITH visible AS (
 SELECT key, replace(name,'_',' ') label, 0 user FROM file_model_tags m WHERE ` + modelVisible + `
 UNION ALL
 SELECT key, label, 1 user FROM file_user_tags u WHERE ` + userVisible + `)
 SELECT key,coalesce(min(label) FILTER(WHERE user=0),min(label)),count(*),sum(user)
 FROM visible GROUP BY key ORDER BY count(*) DESC,2,key`
	tags := []TagCount{}
	err := each(ctx, tx, query, nil, func(rows *sql.Rows) error {
		var t TagCount
		if err := rows.Scan(&t.Key, &t.Label, &t.Count, &t.User); err != nil {
			return err
		}
		t.Source = "model"
		if t.User == t.Count {
			t.Source = "user"
		}
		tags = append(tags, t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.version, s.vocabulary = version, tags
	return tags, nil
}

func (s *Service) TagIndex(ctx context.Context) (Index, error) {
	var out Index
	version := s.gallery.TagVersion()
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out.Tags, err = s.tags(ctx, tx, version)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM files").Scan(&out.Files)
	})
	return out, err
}

func (s *Service) Samples(ctx context.Context, key string, n int) ([]Sample, error) {
	out := []Sample{}
	const query = `WITH tagged(seq) AS (
 SELECT file_seq FROM file_model_tags m WHERE key=?1 AND ` + modelVisible + `
 UNION SELECT file_seq FROM file_user_tags WHERE key=?1)
 SELECT ` + gallery.FileRefColumns + `,g.id,g.name FROM tagged JOIN files f USING(seq)
 JOIN groups g ON f.group_id=g.id ORDER BY rtrim(f.imported_at,'Z') DESC,f.id DESC LIMIT ?2`
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return each(ctx, tx, query, []any{gallery.Normalize(key), n}, func(rows *sql.Rows) error {
			var v Sample
			if err := rows.Scan(append(v.File.ScanArgs(), &v.Group.ID, &v.Group.Name)...); err != nil {
				return err
			}
			out = append(out, v)
			return nil
		})
	})
	return out, err
}
