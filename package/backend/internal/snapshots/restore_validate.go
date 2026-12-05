package snapshots

import (
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"prism/internal/media"
	"prism/internal/store"
)

func safeComponent(s string) bool {
	return pathPart(s) && strings.TrimRight(s, ". ") == s && !strings.ContainsAny(s, "<>|\"?*") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validLabel(v string, limit int) bool {
	n := utf8.RuneCountInString(strings.Trim(v, " "))
	return strings.TrimSpace(v) != "" && n <= limit
}

func validDate(v string) bool {
	stamp, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return false
	}
	_, offset := stamp.Zone()
	return offset == 0
}
func hexValue(v string, n int) bool {
	if len(v) != n || strings.ToLower(v) != v {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

func validateManifest(m *Manifest, paths map[string]string) error {
	configs, colors := map[string]string{}, map[string]string{}
	seenGroups := map[string]bool{}
	for id, g := range m.Groups {
		fold := store.FoldName(id)
		if g == nil || g.ID != id || !safeComponent(id) || seenGroups[fold] || !validLabel(g.Name, 80) || !validDate(g.CreatedAt) || len(g.Covers) > 8 {
			return fmt.Errorf("invalid group %q", id)
		}
		seenGroups[fold] = true
		seenCover := map[string]bool{}
		for _, fid := range g.Covers {
			f := m.Files[fid]
			if f == nil || f.GroupID != id || f.Kind != "image" || seenCover[fid] {
				return fmt.Errorf("invalid cover for %s", id)
			}
			seenCover[fid] = true
		}
		for _, c := range g.Configs {
			if !safeComponent(c.ID) || configs[c.ID] != "" || !validLabel(c.Name, 40) {
				return fmt.Errorf("invalid config %q", c.ID)
			}
			configs[c.ID] = id
			for _, v := range c.Colors {
				if !safeComponent(v.ID) || colors[v.ID] != "" || !validLabel(v.Name, 40) || !strings.HasPrefix(v.Color, "#") || !hexValue(v.Color[1:], 6) {
					return fmt.Errorf("invalid color %q", v.ID)
				}
				colors[v.ID] = c.ID
			}
		}
		if g.ActiveConfigID != nil && configs[*g.ActiveConfigID] != id {
			return fmt.Errorf("unknown active config for %s", id)
		}
	}
	mediaNames := map[string]bool{}
	for id, f := range m.Files {
		if f == nil || id != f.ID || !safeComponent(id) || m.Groups[f.GroupID] == nil || !safeComponent(f.StoredName) || strings.HasSuffix(strings.ToLower(f.StoredName), media.PartialSuffix) || f.Size < 0 || !hexValue(f.ContentHash, 64) || f.Kind != "image" && f.Kind != "video" || utf8.RuneCountInString(f.Note) > 4000 || !validDate(f.ImportedAt) || !validDate(f.CreatedAt) {
			return fmt.Errorf("invalid file %q", id)
		}
		p := mediaPath(f)
		key := store.FoldName(p)
		if paths[p] == "" || mediaNames[key] {
			return fmt.Errorf("missing or duplicate media path %q", p)
		}
		mediaNames[key] = true
		if err := validateRelations(f, configs, colors); err != nil {
			return err
		}
	}
	for id, p := range m.Gallery.Groups {
		if m.Groups[id] == nil {
			return fmt.Errorf("unknown page group %s", id)
		}
		for _, v := range []*string{p.View, p.Board, p.Export} {
			if v != nil && !jsontext.Value(*v).IsValid() {
				return fmt.Errorf("invalid preferences for %s", id)
			}
		}
	}
	for k, v := range m.Gallery.Home {
		if !jsontext.Value(v).IsValid() {
			return fmt.Errorf("invalid gallery preference %q", k)
		}
	}
	return nil
}

// Relation schemas use s for text, n for real, i for integer. Upper-case
// columns are nullable, as in file_comfy.
var relationShapes = map[string]string{
	"file_colors": "ss", "index_records": "ssssi", "file_model_tags": "ssn",
	"file_user_tags": "ssi", "file_hidden_tags": "s", "file_comfy": "SSSSSSINN",
}

func validCell(v any, kind rune) bool {
	if unicode.IsUpper(kind) && v == nil {
		return true
	}
	switch unicode.ToLower(kind) {
	case 's':
		_, ok := v.(string)
		return ok
	case 'i', 'n':
		switch n := v.(type) {
		case int, int64:
			return true
		case float64:
			return unicode.ToLower(kind) == 'n' || n == math.Trunc(n) && n >= math.MinInt64 && n < math.MaxInt64
		}
	}
	return false
}

func validateRelations(f *FileDocument, configs, colors map[string]string) error {
	for name, rows := range f.Relations {
		shape, ok := relationShapes[name]
		if !ok || name == "file_comfy" && len(rows) > 1 {
			return fmt.Errorf("invalid %s relation in %s", name, f.ID)
		}
		keys := map[string]bool{}
		for _, row := range rows {
			if len(row) != len(shape) {
				return fmt.Errorf("wrong column count in %s", name)
			}
			for i, k := range shape {
				if !validCell(row[i], k) {
					return fmt.Errorf("invalid column %d of %s", i, name)
				}
			}
			if name == "file_comfy" {
				continue
			}
			key := row[0].(string)
			if keys[key] {
				return fmt.Errorf("duplicate %s key %q", name, key)
			}
			keys[key] = true
			if name == "file_colors" && (configs[key] != f.GroupID || colors[row[1].(string)] != key) {
				return fmt.Errorf("invalid color assignment on %s", f.ID)
			}
			if name == "index_records" {
				flag := fmt.Sprint(row[4])
				if key != "embedding" && key != "tagging" && key != "metadata" || flag != "0" && flag != "1" {
					return fmt.Errorf("invalid %s index record", key)
				}
			}
		}
	}
	return nil
}
