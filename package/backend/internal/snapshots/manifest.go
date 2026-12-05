package snapshots

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	git "github.com/go-git/go-git/v5"
	"prism/internal/gallery"
)

type GroupDocument struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	CreatedAt      string           `json:"createdAt"`
	Position       int              `json:"position"`
	ActiveConfigID *string          `json:"activeConfigId"`
	Covers         []string         `json:"covers"`
	Configs        []ConfigDocument `json:"configs"`
}
type ConfigDocument struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Position int             `json:"position"`
	Colors   []ColorDocument `json:"colors"`
}
type ColorDocument struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Position int    `json:"position"`
}
type PageDocument struct {
	View   *string `json:"view"`
	Board  *string `json:"board"`
	Export *string `json:"export"`
}
type GalleryDocument struct {
	Home   map[string]string       `json:"home"`
	Groups map[string]PageDocument `json:"groups"`
}
type FileDocument = gallery.FileDocument
type Manifest struct {
	Groups  map[string]*GroupDocument
	Files   map[string]*FileDocument
	Gallery GalleryDocument
}

func emptyManifest() *Manifest {
	return &Manifest{map[string]*GroupDocument{}, map[string]*FileDocument{}, GalleryDocument{map[string]string{}, map[string]PageDocument{}}}
}
func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
func groupDir(id string) string                 { return "groups/" + id + "/" }
func mediaPath(f *FileDocument) string          { return groupDir(f.GroupID) + "files/" + f.StoredName }
func pathPart(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\:\x00") && filepath.IsLocal(s)
}

func eachRow(ctx context.Context, tx *sql.Tx, q string, fn func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
func capture(ctx context.Context, tx *sql.Tx) (*Manifest, error) {
	m := emptyManifest()
	err := eachRow(ctx, tx, "SELECT id,name,created_at,position,active_config_id FROM groups", func(r *sql.Rows) error {
		var g GroupDocument
		if err := r.Scan(&g.ID, &g.Name, &g.CreatedAt, &g.Position, &g.ActiveConfigID); err != nil {
			return err
		}
		m.Groups[g.ID] = &g
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Attach nested lists by stable keys, in their display order.
	colors := map[string][]ColorDocument{}
	err = eachRow(ctx, tx, "SELECT config_id,id,name,color,position FROM color_groups ORDER BY config_id,position,id", func(r *sql.Rows) error {
		var id string
		var c ColorDocument
		if err := r.Scan(&id, &c.ID, &c.Name, &c.Color, &c.Position); err != nil {
			return err
		}
		colors[id] = append(colors[id], c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = eachRow(ctx, tx, "SELECT group_id,id,name,position FROM color_configs ORDER BY group_id,position,id", func(r *sql.Rows) error {
		var id string
		var c ConfigDocument
		if err := r.Scan(&id, &c.ID, &c.Name, &c.Position); err != nil {
			return err
		}
		c.Colors = colors[c.ID]
		m.Groups[id].Configs = append(m.Groups[id].Configs, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = eachRow(ctx, tx, "SELECT c.group_id,f.id FROM group_covers c JOIN files f ON f.seq=c.file_seq ORDER BY c.group_id,c.ord", func(r *sql.Rows) error {
		var id, f string
		if err := r.Scan(&id, &f); err != nil {
			return err
		}
		m.Groups[id].Covers = append(m.Groups[id].Covers, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	bySeq := map[int64]*FileDocument{}
	err = eachRow(ctx, tx, "SELECT seq,id,group_id,stored_name,name,ext,kind,width,height,duration,size,content_hash,created_at,imported_at,position,note,tone,meta_rev FROM files", func(r *sql.Rows) error {
		var seq int64
		var d FileDocument
		err := r.Scan(&seq, &d.ID, &d.GroupID, &d.StoredName, &d.Name, &d.Ext, &d.Kind, &d.Width, &d.Height, &d.Duration, &d.Size, &d.ContentHash, &d.CreatedAt, &d.ImportedAt, &d.Position, &d.Note, &d.Tone, &d.MetaRev)
		if err == nil {
			bySeq[seq] = &d
			m.Files[d.ID] = &d
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, rel := range gallery.DocumentRelations() {
		err = eachRow(ctx, tx, "SELECT file_seq,"+rel.Columns+" FROM "+rel.Table+" ORDER BY file_seq,"+rel.Order, func(r *sql.Rows) error {
			var seq int64
			n := strings.Count(rel.Columns, ",") + 1
			v := make([]any, n)
			dst := make([]any, n+1)
			dst[0] = &seq
			for i := range v {
				dst[i+1] = &v[i]
			}
			if err := r.Scan(dst...); err != nil {
				return err
			}
			f := bySeq[seq]
			if f.Relations == nil {
				f.Relations = make(map[string][][]any)
			}
			f.Relations[rel.Table] = append(f.Relations[rel.Table], v)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	err = eachRow(ctx, tx, "SELECT key,value FROM gallery_prefs", func(r *sql.Rows) error {
		var k, v string
		if err := r.Scan(&k, &v); err != nil {
			return err
		}
		m.Gallery.Home[k] = v
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = eachRow(ctx, tx, "SELECT group_id,view,board,export FROM group_prefs", func(r *sql.Rows) error {
		var id string
		var p PageDocument
		if err := r.Scan(&id, &p.View, &p.Board, &p.Export); err != nil {
			return err
		}
		m.Gallery.Groups[id] = p
		return nil
	})
	return m, err
}
func canonical(v any) ([]byte, error) { return json.Marshal(v, json.Deterministic(true)) }
func readManifest(repo *git.Repository, paths map[string]string) (*Manifest, error) {
	m := emptyManifest()
	if _, ok := paths["gallery.json"]; !ok {
		return nil, errors.New("missing gallery.json")
	}
	seenLists := make(map[string]bool)
	seenPaths := map[string]bool{}
	for path, hash := range paths {
		parts := strings.Split(path, "/")
		if path != "gallery.json" && (len(parts) < 3 || parts[0] != "groups" || !pathPart(parts[1])) {
			return nil, fmt.Errorf("invalid snapshot path %q", path)
		}
		if len(parts) == 4 && parts[2] == "files" && pathPart(parts[3]) {
			continue
		}
		r, _, err := readBlob(repo, hash)
		if err != nil {
			return nil, err
		}
		switch {
		case path == "gallery.json":
			err = json.UnmarshalRead(r, &m.Gallery)
		case len(parts) == 3 && parts[2] == "group.json":
			var g GroupDocument
			err = json.UnmarshalRead(r, &g)
			if err == nil && g.ID != parts[1] {
				err = errors.New("group manifest ID mismatch")
			}
			m.Groups[g.ID] = &g
		case len(parts) == 3 && parts[2] == "files.jsonl":
			seenLists[parts[1]] = true
			br := bufio.NewReader(r)
			for {
				line, e := br.ReadBytes('\n')
				if len(bytes.TrimSpace(line)) != 0 {
					var f FileDocument
					if err = json.Unmarshal(line, &f); err != nil {
						break
					}
					if f.GroupID != parts[1] || !pathPart(f.StoredName) || !pathPart(f.ID) || m.Files[f.ID] != nil {
						err = fmt.Errorf("invalid or duplicate file %q", f.ID)
						break
					}
					mp := mediaPath(&f)
					if _, ok := paths[mp]; !ok || seenPaths[mp] {
						err = fmt.Errorf("missing or duplicate media %q", mp)
						break
					}
					seenPaths[mp] = true
					m.Files[f.ID] = &f
				}
				if e != nil {
					if !errors.Is(e, io.EOF) {
						err = e
					}
					break
				}
			}
		default:
			err = fmt.Errorf("invalid snapshot path %q", path)
		}
		if err = errors.Join(err, r.Close()); err != nil {
			return nil, err
		}
	}
	for id := range seenLists {
		if m.Groups[id] == nil {
			return nil, fmt.Errorf("missing group %s", id)
		}
	}
	for id := range m.Groups {
		if !seenLists[id] {
			return nil, fmt.Errorf("missing files.jsonl for %s", id)
		}
	}
	if len(paths) != 1+len(m.Groups)*2+len(seenPaths) {
		return nil, errors.New("unreferenced media in snapshot")
	}
	for id := range m.Gallery.Groups {
		if m.Groups[id] == nil {
			return nil, fmt.Errorf("preferences for absent group %s", id)
		}
	}
	return m, nil
}
