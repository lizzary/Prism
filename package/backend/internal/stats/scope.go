package stats

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"

	"prism/internal/gallery"
)

const unassigned = "~none"
const fileTypeSQL = `CASE lower(f.ext) WHEN 'jpeg' THEN 'jpg' WHEN 'jpg' THEN 'jpg' WHEN 'gif' THEN 'gif'
 WHEN 'png' THEN 'png' WHEN 'webp' THEN 'webp' WHEN 'mp4' THEN 'mp4' WHEN 'webm' THEN 'webm' ELSE 'other' END`
const bucketSQL = `CASE WHEN f.size<262144 THEN 0 WHEN f.size<1048576 THEN 1 WHEN f.size<4194304 THEN 2
 WHEN f.size<16777216 THEN 3 WHEN f.size<67108864 THEN 4 ELSE 5 END`

var bucketBounds = []int64{0, 256 << 10, 1 << 20, 4 << 20, 16 << 20, 64 << 20}
var fileTypes = []string{"png", "jpg", "webp", "gif", "mp4", "webm", "other"}

type resolved struct {
	group, config, color          string
	groupRef, configRef, colorRef object
	configs                       []object
}

func resolve(ctx context.Context, tx *sql.Tx, q ScopeQuery) (resolved, error) {
	a := resolved{configs: []object{}}
	if q.Group == "" {
		return a, nil
	}
	var name, active string
	err := tx.QueryRowContext(ctx, "SELECT name,coalesce(active_config_id,'') FROM groups WHERE id=?", q.Group).Scan(&name, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	cover, err := gallery.FirstCover(ctx, tx, q.Group)
	if err != nil {
		return a, err
	}
	a.group = q.Group
	a.groupRef = object{"id": a.group, "name": name, "cover": cover}
	err = each(ctx, tx, `SELECT c.id,c.name,count(k.id) FROM color_configs c LEFT JOIN color_groups k ON k.config_id=c.id
 WHERE c.group_id=? GROUP BY c.id ORDER BY c.position,c.id`, []any{a.group}, func(r *sql.Rows) error {
		var id, label string
		var count int
		if err := r.Scan(&id, &label, &count); err != nil {
			return err
		}
		if id == q.Config || (a.config == "" && id == active) {
			a.config = id
			a.configRef = object{"id": id, "name": label}
		}
		a.configs = append(a.configs, object{"id": id, "name": label, "colorGroups": count, "active": id == active})
		return nil
	})
	if err != nil || a.config == "" || q.Color == "" {
		return a, err
	}
	if q.Color == unassigned {
		a.color = q.Color
		a.colorRef = object{"id": q.Color, "name": nil, "color": nil}
		return a, nil
	}
	var color string
	err = tx.QueryRowContext(ctx, "SELECT name,color FROM color_groups WHERE id=? AND config_id=?", q.Color, a.config).Scan(&name, &color)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	a.color = q.Color
	a.colorRef = object{"id": a.color, "name": name, "color": color}
	return a, err
}

// The same joins resolve each list row's colour in the selected configuration,
// falling back to its group's active configuration for a whole-library list.
func (a resolved) source() (string, []any) {
	q := ` FROM files f JOIN groups g ON g.id=f.group_id
 LEFT JOIN file_colors fc ON fc.file_seq=f.seq AND fc.config_id=coalesce(nullif(?,''),g.active_config_id)
 LEFT JOIN color_groups c ON c.id=fc.color_group_id WHERE 1=1`
	args := []any{a.config}
	if a.group != "" {
		q += " AND f.group_id=?"
		args = append(args, a.group)
	}
	if a.color == unassigned {
		q += " AND fc.file_seq IS NULL"
	} else if a.color != "" {
		q += " AND fc.color_group_id=?"
		args = append(args, a.color)
	}
	return q, args
}

type counts struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}
type tally struct {
	counts
	videos int
}

func (t *tally) add(v tally) { t.Files += v.Files; t.Bytes += v.Bytes; t.videos += v.videos }
func typeRows(byType map[string]tally) []object {
	out := []object{}
	for _, typ := range fileTypes {
		v, ok := byType[typ]
		if !ok {
			continue
		}
		var kind any
		switch {
		case v.videos == v.Files:
			kind = "video"
		case v.videos == 0:
			kind = "image"
		}
		out = append(out, object{"type": typ, "kind": kind, "files": v.Files, "bytes": v.Bytes})
	}
	return out
}
func distributions(ctx context.Context, tx *sql.Tx, from string, args []any) (tally, []object, []object, error) {
	var total tally
	byType := map[string]tally{}
	buckets := make([]object, len(bucketBounds))
	for i, min := range bucketBounds {
		var max any
		if i+1 < len(bucketBounds) {
			max = bucketBounds[i+1]
		}
		buckets[i] = object{"id": "b" + strconv.Itoa(i), "min": min, "max": max, "files": 0, "bytes": int64(0), "types": map[string]counts{}}
	}
	err := each(ctx, tx, "SELECT "+bucketSQL+","+fileTypeSQL+",count(*),sum(f.size),sum(f.kind='video')"+from+" GROUP BY 1,2", args, func(r *sql.Rows) error {
		var b int
		var typ string
		var v tally
		if err := r.Scan(&b, &typ, &v.Files, &v.Bytes, &v.videos); err != nil {
			return err
		}
		total.add(v)
		t := byType[typ]
		t.add(v)
		byType[typ] = t
		bucket := buckets[b]
		bucket["files"] = bucket["files"].(int) + v.Files
		bucket["bytes"] = bucket["bytes"].(int64) + v.Bytes
		bucket["types"].(map[string]counts)[typ] = v.counts
		return nil
	})
	return total, buckets, typeRows(byType), err
}

type colorPart struct {
	id    string
	row   object
	total tally
	types map[string]tally
}

func colorParts(ctx context.Context, tx *sql.Tx, group, config string) ([]object, error) {
	parts := []colorPart{}
	err := each(ctx, tx, "SELECT id,name,color FROM color_groups WHERE config_id=? ORDER BY position,id", []any{config}, func(r *sql.Rows) error {
		var id, name, color string
		if err := r.Scan(&id, &name, &color); err != nil {
			return err
		}
		parts = append(parts, colorPart{id: id, row: object{"id": id, "kind": "color", "name": name, "color": color}, types: map[string]tally{}})
		return nil
	})
	if err != nil {
		return nil, err
	}
	parts = append(parts, colorPart{id: unassigned, row: object{"id": unassigned, "kind": "none", "name": nil, "color": nil}, types: map[string]tally{}})
	byID := map[string]*colorPart{}
	for i := range parts {
		byID[parts[i].id] = &parts[i]
	}
	err = each(ctx, tx, "SELECT coalesce(fc.color_group_id,?),"+fileTypeSQL+`,count(*),sum(f.size),sum(f.kind='video') FROM files f
 LEFT JOIN file_colors fc ON fc.file_seq=f.seq AND fc.config_id=? WHERE f.group_id=? GROUP BY 1,2`, []any{unassigned, config, group}, func(r *sql.Rows) error {
		var id, typ string
		var v tally
		if err := r.Scan(&id, &typ, &v.Files, &v.Bytes, &v.videos); err != nil {
			return err
		}
		p := byID[id]
		if p == nil {
			return errors.New("file has an unknown color assignment")
		}
		p.total.add(v)
		p.types[typ] = v
		return nil
	})
	out := []object{}
	for _, p := range parts {
		if p.id == unassigned && p.total.Files == 0 {
			continue
		}
		p.row["bytes"] = p.total.Bytes
		p.row["files"] = p.total.Files
		p.row["videos"] = p.total.videos
		p.row["types"] = typeRows(p.types)
		out = append(out, p.row)
	}
	return out, err
}

func groupRows(ctx context.Context, tx *sql.Tx) ([]object, error) {
	out := []object{}
	err := each(ctx, tx, `SELECT g.id,g.name,c.id,c.name,
 (SELECT count(*) FROM color_configs WHERE group_id=g.id),(SELECT count(*) FROM color_groups WHERE config_id=c.id),
 coalesce(sum(f.size),0),count(f.id),coalesce(sum(f.kind='video'),0)
 FROM groups g LEFT JOIN files f ON f.group_id=g.id LEFT JOIN color_configs c ON c.id=g.active_config_id GROUP BY g.id ORDER BY g.position,g.id`, nil, func(r *sql.Rows) error {
		var id, name string
		var cfg, label *string
		var n, m, files, videos int
		var bytes int64
		if err := r.Scan(&id, &name, &cfg, &label, &n, &m, &bytes, &files, &videos); err != nil {
			return err
		}
		cover, err := gallery.FirstCover(ctx, tx, id)
		if err != nil {
			return err
		}
		parts := []object{}
		var config any
		if cfg != nil {
			config = object{"id": *cfg, "name": label}
			parts, err = colorParts(ctx, tx, id, *cfg)
			if err != nil {
				return err
			}
		}
		out = append(out, object{
			"id": id, "name": name, "cover": cover, "kind": "group",
			"bytes": bytes, "files": files, "videos": videos,
			"config": config, "configs": n, "colorGroups": m, "parts": parts,
		})
		return nil
	})
	return out, err
}

func (s *Service) Scope(ctx context.Context, q ScopeQuery) (any, error) {
	return s.cached(ctx, cacheKey{query: FileQuery{ScopeQuery: q}}, func(tx *sql.Tx) (any, error) {
		a, err := resolve(ctx, tx, q)
		if err != nil {
			return nil, err
		}
		from, args := a.source()
		sum, buckets, types, err := distributions(ctx, tx, from, args)
		if err != nil {
			return nil, err
		}
		var median, mean int64
		if sum.Files > 0 {
			var mid float64
			err = tx.QueryRowContext(ctx, "SELECT avg(size) FROM (SELECT f.size"+from+" ORDER BY f.size LIMIT ? OFFSET ?)", append(args, 2-sum.Files%2, (sum.Files-1)/2)...).Scan(&mid)
			if err != nil {
				return nil, err
			}
			median = int64(math.Round(mid))
			mean = int64(math.Round(float64(sum.Bytes) / float64(sum.Files)))
		}
		kind := "all"
		children := []object{}
		var share any
		if a.group == "" {
			children, err = groupRows(ctx, tx)
		} else {
			kind = "group"
			parent := "SELECT coalesce(sum(size),0) FROM files"
			var parentArgs []any
			if a.color != "" {
				kind = "color"
				parent += " WHERE group_id=?"
				parentArgs = []any{a.group}
			} else if a.config != "" {
				children, err = colorParts(ctx, tx, a.group, a.config)
			}
			if err != nil {
				return nil, err
			}
			var whole int64
			if err := tx.QueryRowContext(ctx, parent, parentArgs...).Scan(&whole); err != nil {
				return nil, err
			}
			var ratio float64
			if whole > 0 {
				ratio = float64(sum.Bytes) / float64(whole)
			}
			share = object{"bytes": whole, "ratio": ratio}
		}
		if err != nil {
			return nil, err
		}
		tiles := []fileRow{}
		var rest counts
		if kind == "color" || (kind == "group" && a.config == "") {
			tiles, err = selectFiles(ctx, tx, from, args, 120)
			if err != nil {
				return nil, err
			}
			rest = sum.counts
			for _, tile := range tiles {
				rest.Files--
				rest.Bytes -= tile.Size
			}
		}
		return object{
			"scope": object{"kind": kind, "group": nullableObject(a.groupRef), "config": nullableObject(a.configRef), "color": nullableObject(a.colorRef)},
			"bytes": sum.Bytes, "files": sum.Files, "videos": sum.videos, "images": sum.Files - sum.videos,
			"median": median, "mean": mean, "share": share,
			"configs": a.configs, "children": children, "types": types, "buckets": buckets,
			"tiles": tiles, "rest": rest,
		}, nil
	})
}

func nullableObject(o object) any {
	if o == nil {
		return nil
	}
	return o
}
