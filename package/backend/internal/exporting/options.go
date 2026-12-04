package exporting

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"time"

	"prism/internal/exporting/naming"
	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/settings"
)

type FileType struct {
	Ext   string `json:"ext"`
	Count int    `json:"count"`
	Kind  string `json:"kind"`
}
type OptionsResult struct {
	DefaultTemplate []settings.Segment `json:"defaultTemplate"`
	Groups          any                `json:"groups"`
	FileTypes       []FileType         `json:"fileTypes"`
	Keys            naming.Catalog     `json:"keys"`
	Calendar        map[string]int     `json:"calendar"`
}

func Options(ctx context.Context, s *library.Session, g *gallery.Service, scope string, groups []string, lang string) (OptionsResult, error) {
	if scope != "home" && scope != "group" {
		return OptionsResult{}, invalid("scope")
	}
	summaries, err := g.Home(ctx, true)
	if err != nil {
		return OptionsResult{}, err
	}
	out := OptionsResult{Groups: summaries, Keys: Keys(lang), DefaultTemplate: DefaultTemplate(), FileTypes: []FileType{}, Calendar: map[string]int{}}
	err = s.Store.Read(ctx, func(tx *sql.Tx) error {
		const groupFilter = " WHERE group_id IN (SELECT value FROM json_each(?))"
		var args []any
		filter := ""
		if scope == "group" {
			filter = groupFilter
			args = []any{jsonIDs(groups)}
		}
		rows, err := tx.QueryContext(ctx, `SELECT lower(ext),count(*),kind FROM files`+filter+" GROUP BY lower(ext),kind ORDER BY count(*) DESC,lower(ext)", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t FileType
			if err := rows.Scan(&t.Ext, &t.Count, &t.Kind); err != nil {
				return err
			}
			out.FileTypes = append(out.FileTypes, t)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		filter = ""
		args = nil
		if len(groups) > 0 {
			filter = groupFilter
			args = []any{jsonIDs(groups)}
		}
		// Parse in Go so the calendar and the inclusive range filter always use
		// the same time.Local (including DST and half-hour offsets).
		days, err := tx.QueryContext(ctx, "SELECT substr(imported_at,1,19),count(*) FROM files"+filter+" GROUP BY substr(imported_at,1,19)", args...)
		if err != nil {
			return err
		}
		defer days.Close()
		for days.Next() {
			var utc string
			var n int
			if err := days.Scan(&utc, &n); err != nil {
				return err
			}
			t, err := time.Parse("2006-01-02T15:04:05", utc)
			if err != nil {
				return err
			}
			out.Calendar[t.Local().Format(time.DateOnly)] += n
		}
		return days.Err()
	})
	return out, err
}
func Last(ctx context.Context, s *library.Session, scope string) (jsontext.Value, error) {
	return gallery.ExportPreference(ctx, s, scope)
}
func SaveLast(ctx context.Context, s *library.Session, scope string, doc jsontext.Value) error {
	if doc.Kind() != '{' || !doc.IsValid() {
		return invalid("config")
	}
	compact, err := json.Marshal(doc)
	if err != nil || len(compact) > 64<<10 {
		return invalid("config")
	}
	var cfg struct {
		Template jsontext.Value `json:"template"`
	}
	if err := json.Unmarshal(compact, &cfg); err != nil {
		return invalid("config")
	}
	if cfg.Template != nil {
		var parts []settings.Segment
		if err := json.Unmarshal(cfg.Template, &parts, json.RejectUnknownMembers(true)); err != nil {
			return invalid("template")
		}
		if err := naming.Validate(parts, false, "template"); err != nil {
			return err
		}
	}
	return gallery.SaveExportPreference(ctx, s, scope, compact)
}

type NameSample struct {
	File     gallery.FileRef `json:"file"`
	Original string          `json:"original"`
	Name     string          `json:"name"`
}

func NamePreview(ctx context.Context, s *library.Session, template []settings.Segment, lang string) ([]NameSample, error) {
	if err := naming.Validate(template, true, "template"); err != nil {
		return nil, err
	}
	var data []record
	err := s.Store.Read(ctx, func(tx *sql.Tx) error {
		for _, clause := range []string{"f.kind='image' AND EXISTS(SELECT 1 FROM file_comfy m WHERE m.file_seq=f.seq)", "f.kind='image' AND NOT EXISTS(SELECT 1 FROM file_comfy m WHERE m.file_seq=f.seq)", "f.kind='video'"} {
			pick, err := records(ctx, tx, " WHERE "+clause+" ORDER BY f.seq LIMIT 1")
			if err != nil {
				return err
			}
			if len(pick) == 0 {
				data, err = records(ctx, tx, " ORDER BY f.seq LIMIT 3")
				return err
			}
			data = append(data, pick[0])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	_, entries, err := layout(ctx, data, template, lang, time.Now(), "", 0, true)
	if err != nil {
		return nil, err
	}
	samples := make([]NameSample, len(entries))
	for i, e := range entries {
		r := &data[i]
		samples[i] = NameSample{r.FileRef, r.Name + "." + r.Ext, e.RelPath}
	}
	return samples, nil
}
