// Package stats measures gallery contents and reads the daily activity journal.
package stats

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"prism/internal/library"
	"prism/internal/media"
)

type object = map[string]any
type Service struct {
	session     *library.Session
	media       *media.Service
	historySize func() (int64, error)
	now         func() time.Time
	mu          sync.Mutex
	version     int64
	cache       map[cacheKey]any
}

func New(session *library.Session, mediaService *media.Service, historySize func() (int64, error)) *Service {
	return &Service{session: session, media: mediaService, historySize: historySize, now: time.Now}
}

type ScopeQuery struct{ Group, Config, Color string }
type FileQuery struct {
	ScopeQuery
	Bucket, Type, Text string
	Limit              int
}
type cacheKey struct {
	query FileQuery
	list  bool
}

// Results are immutable. A slow read cannot populate a newer content version.
func (s *Service) cached(ctx context.Context, key cacheKey, read func(*sql.Tx) (any, error)) (any, error) {
	version := s.session.Version()
	s.mu.Lock()
	if result, ok := s.cache[key]; ok && version == s.version {
		s.mu.Unlock()
		return result, nil
	}
	s.mu.Unlock()
	var result any
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = read(tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session.Version() == version && key.query.Limit <= 400 {
		if s.version != version || len(s.cache) >= 64 || s.cache == nil {
			s.cache = make(map[cacheKey]any)
			s.version = version
		}
		s.cache[key] = result
	}
	return result, nil
}

func each(ctx context.Context, tx *sql.Tx, query string, args []any, scan func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
