package exporting

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"time"

	"prism/internal/exporting/naming"
	"prism/internal/library"
	"prism/internal/settings"
)

type inputError struct{ code, field string }

func (e inputError) Error() string { return e.code + ": " + e.field }
func (e inputError) Code() string  { return e.code }
func (e inputError) Field() string { return e.field }
func invalid(field string) error   { return inputError{"invalid", field} }

func (c Config) validate(requireDir bool) error {
	if err := naming.Validate(c.Template, false, "template"); err != nil {
		return err
	}
	if (requireDir || c.OutputDir != "") && (!filepath.IsAbs(c.OutputDir) || strings.ContainsRune(c.OutputDir, 0)) {
		return invalid("outputDir")
	}
	if c.MaxPerDir != nil && *c.MaxPerDir < 0 {
		return invalid("maxPerDir")
	}
	switch c.Dates.Mode {
	case "all":
	case "range":
		from, e1 := time.ParseInLocation(time.DateOnly, c.Dates.From, time.Local)
		to, e2 := time.ParseInLocation(time.DateOnly, c.Dates.To, time.Local)
		if e1 != nil || e2 != nil || from.After(to) {
			return invalid("dates")
		}
	default:
		return invalid("dates")
	}
	return nil
}
func jsonIDs(ids []string) string {
	data, _ := json.Marshal(ids)
	return string(data)
}
func (c Config) filter() (string, []any) {
	where := " WHERE f.group_id IN (SELECT value FROM json_each(?)) AND lower(f.ext) IN (SELECT lower(value) FROM json_each(?))"
	args := []any{jsonIDs(c.GroupIDs), jsonIDs(c.FileTypes)}
	if c.Dates.Mode == "range" {
		from, _ := time.ParseInLocation(time.DateOnly, c.Dates.From, time.Local)
		to, _ := time.ParseInLocation(time.DateOnly, c.Dates.To, time.Local)
		// Compare with whole-second prefixes (no trailing Z). Both an unpadded
		// whole second and its fractional forms sort after this boundary.
		const boundary = "2006-01-02T15:04:05"
		where += " AND f.imported_at>=? AND f.imported_at<?"
		args = append(args, from.UTC().Format(boundary), to.AddDate(0, 0, 1).UTC().Format(boundary))
	}
	return where, args
}

func Count(ctx context.Context, s *library.Session, cfg Config) (int, error) {
	if err := cfg.validate(true); err != nil {
		return 0, err
	}
	where, args := cfg.filter()
	var n int
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM files f"+where, args...).Scan(&n)
	})
	return n, err
}

const columns = `SELECT f.id,f.kind,f.name,f.ext,f.width,f.height,f.duration,f.content_hash,
 f.size,f.stored_name,f.imported_at,g.id,g.name,g.position,coalesce(c.id,''),coalesce(c.name,'')
 FROM files f JOIN groups g ON g.id=f.group_id
 LEFT JOIN file_colors fc ON fc.file_seq=f.seq AND fc.config_id=g.active_config_id
 LEFT JOIN color_groups c ON c.id=fc.color_group_id `

func records(ctx context.Context, tx *sql.Tx, suffix string, args ...any) ([]record, error) {
	rows, err := tx.QueryContext(ctx, columns+suffix, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []record
	for rows.Next() {
		var r record
		var timestamp string
		if err := rows.Scan(&r.ID, &r.Kind, &r.Name, &r.Ext, &r.Width, &r.Height, &r.Duration, &r.hash, &r.size, &r.storedName, &timestamp, &r.groupID, &r.groupName, &r.groupPosition, &r.colorID, &r.colorName); err != nil {
			return nil, err
		}
		r.V = r.hash[:min(12, len(r.hash))]
		t, err := time.Parse(time.RFC3339Nano, timestamp)
		if err != nil {
			return nil, err
		}
		r.imported = t.Local()
		result = append(result, r)
	}
	return result, rows.Err()
}

func selected(ctx context.Context, s *library.Session, cfg Config) ([]record, error) {
	where, args := cfg.filter()
	var data []record
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		data, err = records(ctx, tx, where, args...)
		return err
	})
	if err == nil {
		order(data)
	}
	return data, err
}

func Plan(ctx context.Context, s *library.Session, cfg Config, lang string, now time.Time) ([]Entry, error) {
	if err := cfg.validate(true); err != nil {
		return nil, err
	}
	data, err := selected(ctx, s, cfg)
	if err != nil {
		return nil, err
	}
	_, entries, err := layout(ctx, data, cfg.Template, lang, now.Local(), cfg.OutputDir, 0, true)
	return entries, err
}
func Preview(ctx context.Context, s *library.Session, cfg Config, lang string, maxPerDir int) (PreviewResult, error) {
	if err := cfg.validate(false); err != nil {
		return PreviewResult{}, err
	}
	if maxPerDir < 0 {
		return PreviewResult{}, invalid("maxPerDir")
	}
	data, err := selected(ctx, s, cfg)
	if err != nil {
		return PreviewResult{}, err
	}
	name := cfg.OutputDir
	if name == "" {
		name = "…"
	}
	result, _, err := layout(ctx, data, cfg.Template, lang, time.Now(), name, maxPerDir, false)
	return result, err
}
func DownloadPlan(ctx context.Context, s *library.Session, ids []string, template []settings.Segment, lang string, now time.Time) ([]Entry, error) {
	if err := naming.Validate(template, true, "downloadName"); err != nil {
		return nil, err
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			unique = append(unique, id)
			seen[id] = true
		}
	}
	if len(unique) == 0 {
		return nil, invalid("ids")
	}
	var data []record
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		data, err = records(ctx, tx, " JOIN json_each(?) requested ON requested.value=f.id ORDER BY requested.key", jsonIDs(unique))
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(data) != len(unique) {
		return nil, inputError{"notFound", "ids"}
	}
	_, entries, err := layout(ctx, data, template, lang, now.Local(), "", 0, true)
	return entries, err
}
