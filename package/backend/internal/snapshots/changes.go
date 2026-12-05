package snapshots

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
)

type entry struct{ kind, id, group, digest, hash, path string }
type entries map[string]entry

func entryKey(kind, id string) string { return kind + "/" + id }
func manifestEntries(m *Manifest) (entries, error) {
	return collectEntries(m, nil)
}

// New entries are already known to differ; avoid serializing their entire
// metadata solely to answer a working-diff query.
func collectEntries(m *Manifest, compareTo entries) (entries, error) {
	if m == nil {
		return entries{}, nil
	}
	all := make(entries, len(m.Groups)+len(m.Files)+1)
	add := func(kind, id, group, hash, path string, v any) error {
		key := entryKey(kind, id)
		if compareTo != nil && compareTo[key].id == "" {
			all[key] = entry{kind, id, group, "", hash, path}
			return nil
		}
		b, err := canonical(v)
		if err != nil {
			return err
		}
		d := sha256.Sum256(b)
		all[key] = entry{kind, id, group, hex.EncodeToString(d[:]), hash, path}
		return nil
	}
	for _, g := range m.Groups {
		if err := add("group", g.ID, g.ID, "", groupDir(g.ID)+"group.json", g); err != nil {
			return nil, err
		}
	}
	for _, f := range m.Files {
		if err := add("file", f.ID, f.GroupID, f.ContentHash, mediaPath(f), f); err != nil {
			return nil, err
		}
	}
	return all, add("gallery", "gallery", "", "", "gallery.json", m.Gallery)
}
func baselineEntries(ctx context.Context, tx *sql.Tx) (entries, error) {
	all := entries{}
	err := eachRow(ctx, tx, "SELECT kind,entity_id,coalesce(group_id,''),digest,coalesce(content_hash,''),coalesce(stored_path,'') FROM snapshot_baseline", func(r *sql.Rows) error {
		var e entry
		if err := r.Scan(&e.kind, &e.id, &e.group, &e.digest, &e.hash, &e.path); err != nil {
			return err
		}
		all[entryKey(e.kind, e.id)] = e
		return nil
	})
	return all, err
}
func writeBaseline(ctx context.Context, tx *sql.Tx, m *Manifest) error {
	all, err := manifestEntries(m)
	if err != nil {
		return err
	}
	return replaceBaseline(ctx, tx, all, nil)
}
func replaceBaseline(ctx context.Context, tx *sql.Tx, all entries, selected map[string]bool) error {
	if selected == nil {
		if _, err := tx.ExecContext(ctx, "DELETE FROM snapshot_baseline"); err != nil {
			return err
		}
	} else {
		for id := range selected {
			if _, err := tx.ExecContext(ctx, "DELETE FROM snapshot_baseline WHERE group_id=?", id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM snapshot_baseline WHERE kind='gallery'"); err != nil {
			return err
		}
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO snapshot_baseline(kind,entity_id,group_id,digest,content_hash,stored_path) VALUES(?,?,nullif(?,''),?,nullif(?,''),?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range all {
		if selected != nil && e.kind != "gallery" && !selected[e.group] {
			continue
		}
		if _, err = stmt.ExecContext(ctx, e.kind, e.id, e.group, e.digest, e.hash, e.path); err != nil {
			return err
		}
	}
	return nil
}
func headID(ctx context.Context, tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT value FROM library_state WHERE key='snapshot.head'").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
func commitHash(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	var hash string
	err := tx.QueryRowContext(ctx, "SELECT commit_hash FROM snapshots WHERE id=?", id).Scan(&hash)
	return hash, err
}

type obj = map[string]any

func fileRef(f *FileDocument) any {
	if f == nil {
		return nil
	}
	return obj{"id": f.ID, "kind": f.Kind, "name": f.Name, "ext": f.Ext, "width": f.Width, "height": f.Height, "duration": f.Duration, "contentHash": f.ContentHash, "hash": f.ContentHash, "v": f.ContentHash[:min(len(f.ContentHash), 12)]}
}

// Build the automatic covers once per manifest, only when an item without
// an explicit cover is displayed. Deleted groups use the old manifest.
type coverIndex map[*Manifest]map[string]*FileDocument

func preferredCover(f, current *FileDocument) bool {
	if current == nil {
		return true
	}
	if f.Kind != current.Kind {
		return f.Kind == "image"
	}
	a, b := strings.TrimSuffix(f.ImportedAt, "Z"), strings.TrimSuffix(current.ImportedAt, "Z")
	if a != b {
		return a > b
	}
	return f.ID > current.ID
}
func (covers coverIndex) groupItem(m *Manifest, id string, live *Manifest) obj {
	g := m.Groups[id]
	item := obj{"id": id, "name": id, "cover": nil, "inLibrary": live.Groups[id] != nil}
	if g != nil {
		item["name"] = g.Name
		if len(g.Covers) > 0 {
			item["cover"] = fileRef(m.Files[g.Covers[0]])
		} else {
			best, ok := covers[m]
			if !ok {
				best = make(map[string]*FileDocument)
				for _, f := range m.Files {
					if preferredCover(f, best[f.GroupID]) {
						best[f.GroupID] = f
					}
				}
				covers[m] = best
			}
			item["cover"] = fileRef(best[id])
		}
	}
	return item
}

type delta struct {
	summary, details, pending obj
	total                     int
}

func compare(before, after entries, old, cur *Manifest) delta {
	if old == nil {
		old = emptyManifest()
	}
	kinds := []string{"group", "file"}
	changes := []string{"added", "modified", "deleted"}
	totals := map[string]int{}
	counts := map[string]map[string]int{}
	items := map[string][]obj{}
	covers := coverIndex{}
	paths := map[string]string{}
	// A replaced file can have a different ID at the same path. Compare path
	// occupancy independently of the order in which file IDs are visited.
	type occupancy struct{ before, after string }
	mediaChanges := map[string]occupancy{}
	groupCounts := map[string]int{}
	shared := 0
	for _, kind := range kinds {
		counts[kind] = map[string]int{"added": 0, "modified": 0, "deleted": 0}
	}
	keys := make([]string, 0)
	for key, b := range after {
		if a, exists := before[key]; !exists || a.digest != b.digest {
			keys = append(keys, key)
		}
	}
	for key := range before {
		if _, exists := after[key]; !exists {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		a, had := before[key]
		b, has := after[key]
		e, m, op := b, cur, "added"
		if !has {
			e, m, op = a, old, "deleted"
		} else if had {
			op = "modified"
		}
		if e.kind == "gallery" {
			if !had && len(cur.Gallery.Home)+len(cur.Gallery.Groups) == 0 {
				continue
			}
			op = "modified"
			totals[op]++
			shared = 1
			paths["gallery.json"] = op
			continue
		}
		totals[op]++
		counts[e.kind][op]++
		groupCounts[e.group]++
		if e.kind == "group" {
			paths[e.path] = op
		} else {
			listPath := groupDir(e.group) + "files.jsonl"
			paths[listPath] = "modified"
			if had {
				v := mediaChanges[a.path]
				v.before = a.hash
				mediaChanges[a.path] = v
			}
			if has {
				v := mediaChanges[b.path]
				v.after = b.hash
				mediaChanges[b.path] = v
			}
			if op == "modified" && a.path != b.path {
				paths[groupDir(a.group)+"files.jsonl"] = "modified"
			}
		}
		bucket := e.kind + "/" + op
		if len(items[bucket]) >= 48 {
			continue
		}
		if e.kind == "group" {
			items[bucket] = append(items[bucket], covers.groupItem(m, e.id, cur))
		} else {
			var name string
			if g := m.Groups[e.group]; g != nil {
				name = g.Name
			}
			items[bucket] = append(items[bucket], obj{"id": e.id, "file": fileRef(m.Files[e.id]), "group": obj{"id": e.group, "name": name}, "inLibrary": cur.Files[e.id] != nil})
		}
	}
	for p, v := range mediaChanges {
		switch {
		case v.before == "":
			paths[p] = "added"
		case v.after == "":
			paths[p] = "deleted"
		case v.before != v.after:
			paths[p] = "modified"
		}
	}
	blocks := []obj{}
	for _, kind := range kinds {
		for _, op := range changes {
			if n := counts[kind][op]; n != 0 {
				blocks = append(blocks, obj{"kind": kind, "change": op, "count": n, "items": items[kind+"/"+op]})
			}
		}
	}
	if shared != 0 {
		blocks = append(blocks, obj{"kind": "settings", "change": "modified", "count": 1, "items": []any{}})
	}
	for _, id := range sortedKeys(groupCounts) {
		_, had := before[entryKey("group", id)]
		if had != (cur.Groups[id] != nil) {
			op := "added"
			if cur.Groups[id] == nil {
				op = "deleted"
			}
			paths[groupDir(id)+"files.jsonl"] = op
		}
	}
	total := totals["added"] + totals["modified"] + totals["deleted"]
	summary := obj{"total": total, "added": totals["added"], "modified": totals["modified"], "deleted": totals["deleted"], "files": counts["file"], "groups": counts["group"]}
	groups := []obj{}
	for _, id := range sortedKeys(groupCounts) {
		m := cur
		if cur.Groups[id] == nil {
			m = old
		}
		g := covers.groupItem(m, id, cur)
		g["changes"] = groupCounts[id]
		g["removed"] = cur.Groups[id] == nil
		groups = append(groups, g)
	}
	pending := maps.Clone(summary)
	pending["groups"] = groups
	pending["shared"] = shared
	return delta{summary, obj{"summary": summary, "groups": blocks, "files": pathRows(paths)}, pending, total}
}
func pathRows(changes map[string]string) obj {
	items := []obj{}
	for _, p := range sortedKeys(changes) {
		if len(items) == 400 {
			break
		}
		items = append(items, obj{"path": p, "change": changes[p]})
	}
	return obj{"total": len(changes), "items": items}
}
func changedTreePaths(before, after map[string]string) obj {
	changes := map[string]string{}
	for p, hash := range after {
		if prev, ok := before[p]; !ok {
			changes[p] = "added"
		} else if hash != prev {
			changes[p] = "modified"
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			changes[p] = "deleted"
		}
	}
	return pathRows(changes)
}
func previews(m *Manifest, before *Manifest) []any {
	list := []*FileDocument{}
	for _, f := range m.Files {
		if f.Kind == "image" {
			list = append(list, f)
		}
	}
	slices.SortFunc(list, func(a, b *FileDocument) int {
		if before != nil {
			an, bn := before.Files[a.ID] == nil, before.Files[b.ID] == nil
			if an != bn {
				if an {
					return -1
				}
				return 1
			}
		}
		if a.ImportedAt > b.ImportedAt {
			return -1
		}
		if a.ImportedAt < b.ImportedAt {
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	refs := []any{}
	for _, f := range list[:min(4, len(list))] {
		refs = append(refs, fileRef(f))
	}
	return refs
}
func snapshotBase(ctx context.Context, tx *sql.Tx, id string) (any, error) {
	if id == "" {
		return nil, nil
	}
	var name *string
	var at string
	err := tx.QueryRowContext(ctx, "SELECT name,created_at FROM snapshots WHERE id=?", id).Scan(&name, &at)
	return obj{"id": id, "name": name, "createdAt": at}, err
}
func recordSnapshot(ctx context.Context, tx *sql.Tx, meta Metadata, commit, parentID string, before, after *Manifest, files ...obj) error {
	a, err := manifestEntries(before)
	if err != nil {
		return err
	}
	b, err := manifestEntries(after)
	if err != nil {
		return err
	}
	d := compare(a, b, before, after)
	if len(files) > 0 {
		d.details["files"] = files[0]
	}
	baseID := parentID
	if meta.Source == "imported" {
		parentID = ""
	}
	return saveRecord(ctx, tx, meta, commit, parentID, baseID, d, after, previews(after, before))
}
func saveRecord(ctx context.Context, tx *sql.Tx, meta Metadata, commit, parentID, baseID string, d delta, after *Manifest, pics []any) error {
	var err error
	d.details["base"], err = snapshotBase(ctx, tx, baseID)
	if err != nil {
		return err
	}
	vals := []any{meta.ID, commit, parentID, meta.Name, meta.CreatedAt, meta.Source}
	for _, v := range []any{obj{"groups": len(after.Groups), "files": len(after.Files)}, d.summary, d.details, pics} {
		raw, err := canonical(v)
		if err != nil {
			return err
		}
		vals = append(vals, string(raw))
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO snapshots(id,commit_hash,parent_id,name,created_at,source,totals,summary,details,previews) VALUES(?,?,nullif(?,''),nullif(?,''),?,?,?,?,?,?)", vals...)
	return err
}
