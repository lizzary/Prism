package stats

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"strconv"
	"strings"

	"prism/internal/gallery"
)

type fileRow struct {
	gallery.FileRef
	Size       int64  `json:"size"`
	GroupID    string `json:"groupId"`
	Group      string `json:"group"`
	Color      any    `json:"color"`
	ImportedAt string `json:"importedAt"`
}

func selectFiles(ctx context.Context, tx *sql.Tx, from string, args []any, limit int) ([]fileRow, error) {
	out := []fileRow{}
	q := "SELECT " + gallery.FileRefColumns + ",f.size,g.id,g.name,c.id,c.name,c.color,f.imported_at" + from + " ORDER BY f.size DESC,rtrim(f.imported_at,'Z') DESC,f.id DESC LIMIT ?"
	err := each(ctx, tx, q, append(args, limit), func(rows *sql.Rows) error {
		var f fileRow
		var id, name, color *string
		if err := rows.Scan(append(f.ScanArgs(), &f.Size, &f.GroupID, &f.Group, &id, &name, &color, &f.ImportedAt)...); err != nil {
			return err
		}
		if id != nil {
			f.Color = object{"id": *id, "name": name, "color": color}
		}
		f.ImportedAt = localTimestamp(f.ImportedAt)
		out = append(out, f)
		return nil
	})
	return out, err
}
func (s *Service) Files(ctx context.Context, q FileQuery) (any, error) {
	return s.cached(ctx, cacheKey{query: q, list: true}, func(tx *sql.Tx) (any, error) {
		a, err := resolve(ctx, tx, q.ScopeQuery)
		if err != nil {
			return nil, err
		}
		from, args := a.source()
		if q.Bucket != "" {
			index, err := strconv.Atoi(strings.TrimPrefix(q.Bucket, "b"))
			if err != nil || index < 0 || index >= len(bucketBounds) {
				return nil, fmt.Errorf("unknown size bucket %q", q.Bucket)
			}
			from += " AND f.size >= ?"
			args = append(args, bucketBounds[index])
			if index+1 < len(bucketBounds) {
				from += " AND f.size < ?"
				args = append(args, bucketBounds[index+1])
			}
		}
		if q.Type != "" {
			from += " AND (" + fileTypeSQL + ")=?"
			args = append(args, q.Type)
		}
		if words := strings.Fields(gallery.Normalize(q.Text)); len(words) > 0 {
			data, err := json.Marshal(words)
			if err != nil {
				return nil, err
			}
			from += " AND NOT EXISTS(SELECT 1 FROM json_each(?) w WHERE instr(f.search_name,w.value)=0)"
			args = append(args, string(data))
		}
		var count int
		var bytes int64
		if err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(f.size),0)"+from, args...).Scan(&count, &bytes); err != nil {
			return nil, err
		}
		rows, err := selectFiles(ctx, tx, from, args, q.Limit)
		return object{"total": count, "bytes": bytes, "rows": rows}, err
	})
}
