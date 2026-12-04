// Package settings validates and persists the per-gallery part of Prism's settings.
package settings

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"prism/internal/library"
)

var ErrInvalid = errors.New("invalid settings")

type Segment struct {
	Type string `json:"type"`
	Text string `json:"text,omitzero"`
	Kind string `json:"kind,omitzero"`
	ID   string `json:"id,omitzero"`
}

type Upload struct {
	On    bool     `json:"on"`
	Kinds []string `json:"kinds"`
}
type Backlog struct {
	On         bool `json:"on"`
	Count      int  `json:"count"`
	Remind     bool `json:"remind"`
	Background bool `json:"background"`
}
type Age struct {
	On         bool `json:"on"`
	Hours      int  `json:"hours"`
	Remind     bool `json:"remind"`
	Background bool `json:"background"`
}
type Automatic struct {
	On      bool    `json:"on"`
	Backlog Backlog `json:"backlog"`
	Age     Age     `json:"age"`
}
type Indexing struct {
	Upload Upload    `json:"upload"`
	Auto   Automatic `json:"auto"`
}
type Models struct {
	Tagging   *string `json:"tagging"`
	Embedding *string `json:"embedding"`
}
type Values struct {
	Language     string    `json:"language"`
	Theme        *string   `json:"theme"`
	Conflict     string    `json:"conflict"`
	DownloadName []Segment `json:"downloadName"`
	GPU          bool      `json:"gpu"`
	Whiteboard   string    `json:"whiteboard"`
	Indexing     Indexing  `json:"indexing"`
	Models       Models    `json:"models"`
}

var kinds = []string{"tagging", "embedding", "metadata"}

func Defaults() Values {
	return Values{
		Language: "en", Conflict: "keep", GPU: true, Whiteboard: "auto",
		DownloadName: []Segment{{Type: "key", Kind: "data", ID: "file.name"}},
		Indexing: Indexing{
			Upload: Upload{On: true, Kinds: slices.Clone(kinds)},
			Auto: Automatic{
				On:      true,
				Backlog: Backlog{On: true, Count: 10, Remind: true},
				Age:     Age{On: true, Hours: 168, Remind: true},
			},
		},
	}
}

var dataKeys = []string{
	"file.name", "file.ext", "file.size", "file.kind", "file.id", "file.width", "file.height",
	"group.name", "group.id", "color.name", "color.id",
	"imported.date", "imported.year", "imported.month", "imported.day",
	"export.date", "export.time", "index.export",
}

func validateName(parts []Segment) error {
	var name strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			if p.Kind != "" || p.ID != "" || strings.ContainsAny(p.Text, `<>:"|?*/\`) || strings.IndexFunc(p.Text, unicode.IsControl) >= 0 {
				return errors.New("downloadName contains invalid text")
			}
			name.WriteString(p.Text)
		case "key":
			if p.Text != "" || p.Kind != "data" || !slices.Contains(dataKeys, p.ID) {
				return errors.New("downloadName contains an invalid data key")
			}
			name.WriteByte('_') // A data key will expand to a filename component.
		default:
			return fmt.Errorf("unknown downloadName segment type %q", p.Type)
		}
	}
	value := name.String()
	if strings.TrimSpace(value) == "" {
		return errors.New("downloadName: empty")
	}
	if value == "." || value == ".." {
		return errors.New("downloadName: dotSegment")
	}
	stem, _, _ := strings.Cut(value, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "AUX", "CON", "NUL", "PRN", "CONIN$", "CONOUT$":
		return errors.New("downloadName: reserved")
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9' {
		return errors.New("downloadName: reserved")
	}
	return nil
}

func (v *Values) normalize() error {
	if !slices.Contains([]string{"en", "zh-CN"}, v.Language) {
		return errors.New("invalid language")
	}
	if v.Theme != nil && *v.Theme != "light" && *v.Theme != "dark" {
		return errors.New("invalid theme")
	}
	if !slices.Contains([]string{"keep", "skip", "overwrite"}, v.Conflict) {
		return errors.New("invalid conflict mode")
	}
	if !slices.Contains([]string{"auto", "webgl", "dom"}, v.Whiteboard) {
		return errors.New("invalid whiteboard renderer")
	}
	if err := validateName(v.DownloadName); err != nil {
		return err
	}
	v.Indexing.Auto.Backlog.Count = min(9999, max(1, v.Indexing.Auto.Backlog.Count))
	v.Indexing.Auto.Age.Hours = min(8760, max(1, v.Indexing.Auto.Age.Hours))
	seen := make(map[string]bool)
	for _, k := range v.Indexing.Upload.Kinds {
		if !slices.Contains(kinds, k) || seen[k] {
			return fmt.Errorf("invalid or duplicate index kind %q", k)
		}
		seen[k] = true
	}
	if v.Models.Tagging != nil && !slices.Contains([]string{"ram-plus", "ram-plus-int8", "pixai-tagger-v1", "animetimm-convformer-s36"}, *v.Models.Tagging) {
		return errors.New("invalid tagging model")
	}
	if v.Models.Embedding != nil && !slices.Contains([]string{"siglip2-base-16-224", "siglip2-base", "siglip2-large"}, *v.Models.Embedding) {
		return errors.New("invalid embedding model")
	}
	return nil
}

// Check nulls before decoding into Go booleans and structs: JSON null is valid
// only for the optional theme field in the writable settings.
func rejectNull(value any) error {
	switch x := value.(type) {
	case nil:
		return errors.New("unexpected null")
	case map[string]any:
		for k, v := range x {
			if err := rejectNull(v); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	case []any:
		for _, v := range x {
			if err := rejectNull(v); err != nil {
				return err
			}
		}
	}
	return nil
}

func Apply(current Values, raw []byte) (Values, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return Values{}, fmt.Errorf("%w: expected a JSON object", ErrInvalid)
	}
	if _, ok := obj["models"]; ok {
		return Values{}, fmt.Errorf("%w: use the model endpoint to select a model", ErrInvalid)
	}
	for k, v := range obj {
		if k == "theme" && v == nil {
			continue
		}
		if err := rejectNull(v); err != nil {
			return Values{}, fmt.Errorf("%w: %s: %w", ErrInvalid, k, err)
		}
	}
	// Copy reference fields before decoding, so an invalid patch or validation
	// preview cannot mutate the caller's settings.
	current.DownloadName = slices.Clone(current.DownloadName)
	current.Indexing.Upload.Kinds = slices.Clone(current.Indexing.Upload.Kinds)
	if current.Theme != nil {
		theme := *current.Theme
		current.Theme = &theme
	}
	if err := json.Unmarshal(raw, &current, json.RejectUnknownMembers(true)); err != nil {
		return Values{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := current.normalize(); err != nil {
		return Values{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return current, nil
}

// Each setting occupies one row. The two active models have independent keys.
func fields(v *Values) map[string]any {
	return map[string]any{"language": &v.Language, "theme": &v.Theme, "conflict": &v.Conflict,
		"downloadName": &v.DownloadName, "gpu": &v.GPU, "whiteboard": &v.Whiteboard, "indexing": &v.Indexing,
		"models.tagging": &v.Models.Tagging, "models.embedding": &v.Models.Embedding}
}

func load(ctx context.Context, tx *sql.Tx) (Values, error) {
	v := Defaults()
	f := fields(&v)
	rows, err := tx.QueryContext(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return Values{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return Values{}, err
		}
		dest, ok := f[key]
		if !ok {
			return Values{}, fmt.Errorf("unknown stored setting %q", key)
		}
		if err := json.Unmarshal(raw, dest, json.RejectUnknownMembers(true)); err != nil {
			return Values{}, fmt.Errorf("read setting %s: %w", key, err)
		}
	}
	if err := rows.Err(); err != nil {
		return Values{}, err
	}
	return v, v.normalize()
}

func save(ctx context.Context, tx *sql.Tx, v Values) error {
	for k, ptr := range fields(&v) {
		raw, err := json.Marshal(ptr)
		if err != nil {
			return err
		}
		const upsert = `INSERT INTO settings(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`
		if _, err := tx.ExecContext(ctx, upsert, k, string(raw)); err != nil {
			return fmt.Errorf("write setting %s: %w", k, err)
		}
	}
	return nil
}

// Initialize runs before the session is published to callers.
func Initialize(ctx context.Context, s *library.Session, inherit *Values) (Values, error) {
	// A process can stop between schema creation and the first settings
	// transaction. No rows means initialization can safely be retried.
	var v Values
	err := s.Store.Write(ctx, func(tx *sql.Tx) error {
		var initialized bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings)").Scan(&initialized); err != nil {
			return err
		}
		if initialized {
			var err error
			v, err = load(ctx, tx)
			return err
		}
		v = Defaults()
		if inherit != nil {
			v = *inherit
		}
		if err := v.normalize(); err != nil {
			return err
		}
		return save(ctx, tx, v)
	})
	return v, err
}

// Get and Patch run under the caller's shared session gate.
func Get(ctx context.Context, s *library.Session) (v Values, err error) {
	err = s.Store.Read(ctx, func(tx *sql.Tx) error {
		var err error
		v, err = load(ctx, tx)
		return err
	})
	return
}

func Patch(ctx context.Context, s *library.Session, raw []byte) (v Values, err error) {
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		current, err := load(ctx, tx)
		if err != nil {
			return err
		}
		v, err = Apply(current, raw)
		if err != nil {
			return err
		}
		return save(ctx, tx, v)
	})
	if err == nil {
		s.Changed()
	}
	return
}
