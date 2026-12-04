// Package exporting prepares gallery exports and browser downloads.
package exporting

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"prism/internal/exporting/naming"
	"prism/internal/gallery"
	"prism/internal/settings"
)

type Config struct {
	GroupIDs  []string           `json:"groupIds"`
	OutputDir string             `json:"outputDir"`
	Dates     DateRange          `json:"dates"`
	FileTypes []string           `json:"fileTypes"`
	Template  []settings.Segment `json:"template"`
	MaxPerDir *int               `json:"maxPerDir,omitzero"` // remembered by the export sheet
}
type DateRange struct {
	Mode string `json:"mode"`
	From string `json:"from,omitzero"`
	To   string `json:"to,omitzero"`
}

func Keys(lang string) naming.Catalog { return naming.Keys(lang) }
func DefaultTemplate() []settings.Segment {
	return []settings.Segment{{Type: "key", Kind: "agg", ID: "group.name"}, {Type: "text", Text: "/"}, {Type: "key", Kind: "agg", ID: "color.name"}, {Type: "text", Text: "/"}, {Type: "key", Kind: "data", ID: "file.name"}}
}

type Entry struct {
	ID, GroupID, GroupName, StoredName, Hash, RelPath string
	Size                                              int64
}
type record struct {
	gallery.FileRef
	size                                                     int64
	groupID, groupName, storedName, hash, colorID, colorName string
	imported                                                 time.Time
	groupPosition                                            int
}
type previewFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Kind string `json:"kind"`
}
type Directory struct {
	Name     string        `json:"name"`
	Path     string        `json:"path"`
	Count    int           `json:"count"`
	Bytes    int64         `json:"bytes"`
	Dirs     []*Directory  `json:"dirs"`
	Files    []previewFile `json:"files"`
	Hidden   int           `json:"hidden"`
	children map[string]*Directory
	taken    map[string]int
}
type PreviewResult struct {
	Root  *Directory `json:"root"`
	Files int        `json:"files"`
	Bytes int64      `json:"bytes"`
	Dirs  int        `json:"dirs"`
}

var importedLayouts = map[string]struct{ numeric, chinese string }{
	"imported.year":  {"2006", "2006年"},
	"imported.month": {"01", "1月"},
	"imported.day":   {"02", "2日"},
	"imported.ym":    {"2006-01", "2006年1月"},
	"imported.yd":    {"2006-02", "2006年2日"},
	"imported.md":    {"01-02", "1月2日"},
	"imported.date":  {time.DateOnly, "2006年1月2日"},
}

func (r *record) value(k settings.Segment, lang string, now time.Time, index, width int) string {
	switch k.ID {
	case "group.name":
		return r.groupName
	case "group.id":
		return r.groupID
	case "color.name":
		return r.colorName
	case "color.id":
		return r.colorID
	case "file.name":
		return r.Name
	case "file.ext":
		return r.Ext
	case "file.size":
		return strconv.FormatInt(r.size, 10)
	case "file.id":
		return r.ID
	case "file.width":
		return strconv.Itoa(r.Width)
	case "file.height":
		return strconv.Itoa(r.Height)
	case "file.kind":
		if lang == "zh-CN" {
			if r.Kind == "video" {
				return "视频"
			}
			return "图片"
		}
		return r.Kind
	case "export.date":
		return now.Format(time.DateOnly)
	case "export.time":
		return now.Format("2006-01-02_15-04-05")
	case "index.export":
		n := strconv.Itoa(index)
		return strings.Repeat("0", width-len(n)) + n
	}
	layout := importedLayouts[k.ID]
	if lang == "zh-CN" && k.Kind == "agg" {
		return r.imported.Format(layout.chinese)
	}
	return r.imported.Format(layout.numeric)
}

func expand(template []settings.Segment, r *record, lang string, now time.Time, index, width int) (dirs []string, base, extension string) {
	var b strings.Builder
	for _, part := range template {
		if part.Type == "text" {
			b.WriteString(strings.ReplaceAll(part.Text, `\`, "/"))
		} else {
			b.WriteString(naming.Clean(r.value(part, lang, now, index, width)))
		}
	}
	parts := strings.Split(b.String(), "/")
	for i := range parts {
		parts[i] = naming.Finish(parts[i])
	}
	name := parts[len(parts)-1]
	extension = strings.TrimRight(naming.Clean(r.Ext), ". ")
	ext := "." + extension
	if extension != "" && len(name) >= len(ext) && strings.EqualFold(name[len(name)-len(ext):], ext) {
		name = name[:len(name)-len(ext)]
	}
	if name == "" {
		name = naming.Clean(r.Name)
	}
	name = naming.Finish(name)
	if name == "" {
		name = "file"
	}
	return parts[:len(parts)-1], name, extension
}

func newDirectory(name, relative string) *Directory {
	return &Directory{Name: name, Path: relative, Dirs: []*Directory{}, Files: []previewFile{}, children: map[string]*Directory{}, taken: map[string]int{}}
}

// The counter belongs to the unsuffixed name, so a run of identical names is linear.
func (d *Directory) unique(base, ext string) string {
	suffix := ""
	if ext != "" {
		suffix = "." + ext
	}
	name := base + suffix
	key := strings.ToLower(name)
	next, occupied := d.taken[key]
	if !occupied {
		d.taken[key] = 1
		return name
	}
	for {
		name = base + "(" + strconv.Itoa(next) + ")" + suffix
		next++
		numbered := strings.ToLower(name)
		if _, used := d.taken[numbered]; !used {
			d.taken[key] = next
			d.taken[numbered] = 1
			return name
		}
	}
}
func layout(ctx context.Context, rows []record, template []settings.Segment, lang string, now time.Time, rootName string, limit int, withEntries bool) (PreviewResult, []Entry, error) {
	root := newDirectory(rootName, "")
	preview := PreviewResult{Root: root, Files: len(rows)}
	var entries []Entry
	if withEntries {
		entries = make([]Entry, 0, len(rows))
	}
	width := max(3, len(strconv.Itoa(len(rows))))
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return PreviewResult{}, nil, err
		}
		r := &rows[i]
		parts, base, ext := expand(template, r, lang, now, i+1, width)
		d := root
		d.Count++
		d.Bytes += r.size
		for _, part := range parts {
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			child := d.children[key]
			if child == nil {
				name := d.unique(part, "")
				child = newDirectory(name, path.Join(d.Path, name))
				d.children[key] = child
				d.Dirs = append(d.Dirs, child)
				preview.Dirs++
			}
			d = child
			d.Count++
			d.Bytes += r.size
		}
		name := d.unique(base, ext)
		if len(d.Files) < limit {
			d.Files = append(d.Files, previewFile{name, r.size, r.Kind})
		} else {
			d.Hidden++
		}
		if withEntries {
			entries = append(entries, Entry{ID: r.ID, GroupID: r.groupID, GroupName: r.groupName, StoredName: r.storedName, Hash: r.hash, RelPath: path.Join(d.Path, name), Size: r.size})
		}
	}
	preview.Bytes = root.Bytes
	var finish func(*Directory)
	finish = func(d *Directory) {
		d.children = nil
		d.taken = nil
		slices.SortFunc(d.Dirs, func(a, b *Directory) int { return gallery.CompareNames(a.Name, b.Name) })
		for _, child := range d.Dirs {
			finish(child)
		}
	}
	finish(root)
	return preview, entries, nil
}

func order(rows []record) {
	slices.SortFunc(rows, func(a, b record) int {
		if c := cmp.Compare(a.groupPosition, b.groupPosition); c != 0 {
			return c
		}
		if c := strings.Compare(a.groupID, b.groupID); c != 0 {
			return c
		}
		if c := a.imported.Compare(b.imported); c != 0 {
			return c
		}
		if c := gallery.CompareNames(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}
