package stats

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"prism/internal/models"
)

func (s *Service) Storage(ctx context.Context) (any, error) {
	path := s.session.Path
	var files, videos, groups int
	var bytes, index int64
	var then DayRecord
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		const totals = `SELECT count(*),coalesce(sum(size),0),coalesce(sum(kind='video'),0),
			(SELECT count(*) FROM groups) FROM files`
		if err := tx.QueryRowContext(ctx, totals).Scan(&files, &bytes, &videos, &groups); err != nil {
			return err
		}
		const rowOverhead = 96
		if err := each(ctx, tx, "SELECT model_id,count(*) FROM embeddings GROUP BY model_id", nil, func(r *sql.Rows) error {
			var model string
			var count int64
			if err := r.Scan(&model, &count); err != nil {
				return err
			}
			if spec, ok := (models.Spec{ID: model}).Embedding(); ok {
				index += count * int64(spec.Dimension*4+rowOverhead)
			}
			return nil
		}); err != nil {
			return err
		}
		var err error
		then, err = recordAt(ctx, tx, s.now().Local().AddDate(0, 0, -30).Format(time.DateOnly))
		return err
	})
	if err != nil {
		return nil, err
	}
	var db int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		st, err := os.Stat(filepath.Join(path, "prism.db"+suffix))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		db += st.Size()
	}
	history, err := s.historySize()
	if err != nil {
		return nil, err
	}
	name, total, free, err := diskSpace(path)
	if err != nil {
		return nil, err
	}
	index = min(index, db)
	previews := s.media.PreviewBytes()
	parts := []object{
		{"id": "files", "bytes": bytes},
		{"id": "previews", "bytes": previews},
		{"id": "database", "bytes": db - index},
		{"id": "index", "bytes": index},
		{"id": "snapshots", "bytes": history},
	}
	return object{
		"path": path, "parts": parts, "total": bytes + previews + db + history,
		"drive": object{"name": name, "total": total, "free": free},
		"files": files, "videos": videos, "groups": groups,
		"growth": object{"days": 30, "files": files - then.Files, "bytes": bytes - then.Bytes},
	}, nil
}
