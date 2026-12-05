package gallery

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"

	"prism/internal/events"
	"prism/internal/stats/activity"
)

func (g *Service) GroupName(ctx context.Context, id string) (string, error) {
	var name string
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return dbError(tx.QueryRowContext(ctx, "SELECT name FROM groups WHERE id=?", id).Scan(&name))
	})
	return name, err
}

type FileRow struct {
	FileRef
	Size                  int64
	CreatedAt, ImportedAt string
	Colors                map[string]string
	Tone                  *string
	Position              *int
}
type Table struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

func fileRows(ctx context.Context, tx *sql.Tx, id string) ([]FileRow, error) {
	colors := map[string]map[string]string{}
	err := eachRow(ctx, tx, `SELECT f.id,c.config_id,c.color_group_id FROM file_colors c JOIN files f ON c.file_seq=f.seq WHERE f.group_id=?`, []any{id}, func(r *sql.Rows) error {
		var file, cfg, color string
		if err := r.Scan(&file, &cfg, &color); err != nil {
			return err
		}
		if colors[file] == nil {
			colors[file] = map[string]string{}
		}
		colors[file][cfg] = color
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := []FileRow{}
	empty := map[string]string{}
	err = eachRow(ctx, tx, "SELECT "+refCols+",f.size,f.created_at,f.imported_at,f.tone,f.position FROM files f WHERE group_id=? ORDER BY seq", []any{id}, func(r *sql.Rows) error {
		var f FileRow
		err := r.Scan(&f.ID, &f.Kind, &f.Name, &f.Ext, &f.Width, &f.Height, &f.Duration, &f.V, &f.Size, &f.CreatedAt, &f.ImportedAt, &f.Tone, &f.Position)
		if err != nil {
			return err
		}
		f.Colors = colors[f.ID]
		if f.Colors == nil {
			f.Colors = empty
		}
		result = append(result, f)
		return nil
	})
	return result, err
}

func compactRows(rows []FileRow) Table {
	t := Table{[]string{"id", "kind", "name", "ext", "width", "height", "duration", "v", "size", "createdAt", "importedAt", "colors", "tone", "position"}, make([][]any, len(rows))}
	for i, f := range rows {
		t.Rows[i] = []any{f.ID, f.Kind, f.Name, f.Ext, f.Width, f.Height, f.Duration, f.V, f.Size, localTime(f.CreatedAt), localTime(f.ImportedAt), f.Colors, f.Tone, f.Position}
	}
	return t
}

func preferences(ctx context.Context, tx *sql.Tx, id string) (jsontext.Value, jsontext.Value, error) {
	var view, board string
	err := tx.QueryRowContext(ctx, "SELECT coalesce(view,'{}'),coalesce(board,'{}') FROM group_prefs WHERE group_id=?", id).Scan(&view, &board)
	if errors.Is(err, sql.ErrNoRows) {
		return jsontext.Value("{}"), jsontext.Value("{}"), nil
	}
	return jsontext.Value(view), jsontext.Value(board), err
}

func (g *Service) Page(ctx context.Context, id string, since int64) (any, error) {
	version := g.session.GroupVersion(id)
	if version == since {
		if entry, ok := g.covers.Load(id); ok && entry.(coverCache).version == version {
			return map[string]any{"version": version, "unchanged": true}, nil
		}
	}
	var result any
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		cs, active, err := configs(ctx, tx, id)
		if err != nil {
			return err
		}
		card, err := g.cardWithConfigs(ctx, tx, id, version, cs, active)
		if err != nil {
			return err
		}
		view, board, err := preferences(ctx, tx, id)
		if err != nil {
			return err
		}
		rows, err := fileRows(ctx, tx, id)
		if err != nil {
			return err
		}
		result = map[string]any{"version": version, "group": card, "configs": cs, "activeConfigId": active, "view": view, "board": board, "files": compactRows(rows)}
		return nil
	})
	return result, err
}

// CompareNames orders gallery names case-insensitively, comparing digit runs numerically.
func CompareNames(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			i, j := 0, 0
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if n := cmp.Compare(len(x), len(y)); n != 0 {
				return n
			}
			if n := strings.Compare(x, y); n != 0 {
				return n
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digit(ch byte) bool { return ch >= '0' && ch <= '9' }

// BrowseOrder orders a private copy so page rows and cached card data are immutable.
func BrowseOrder(files []FileRow, view jsontext.Value, active *ColorConfig) []FileRow {
	ordered := slices.Clone(files)
	slices.SortFunc(ordered, browseComparison(view, active))
	return ordered
}

func browseComparison(view jsontext.Value, active *ColorConfig) func(a, b FileRow) int {
	var pref struct {
		Sort string `json:"sort"`
		Dir  string `json:"dir"`
	}
	_ = json.Unmarshal(view, &pref)
	if !slices.Contains([]string{"created", "size", "custom", "resolution"}, pref.Sort) || !slices.Contains([]string{"asc", "desc"}, pref.Dir) {
		pref.Sort, pref.Dir = "created", "desc"
	}
	rank := map[string]int{}
	if active != nil {
		for i, c := range active.ColorGroups {
			rank[c.ID] = i + 1
		}
	}
	bucket := func(f FileRow) int {
		if active == nil {
			return 0
		}
		r := rank[f.Colors[active.ID]]
		if r == 0 {
			return len(rank) + 1
		}
		return r
	}
	return func(a, b FileRow) int {
		if n := cmp.Compare(bucket(a), bucket(b)); n != 0 {
			return n
		}
		var n int
		if pref.Sort == "custom" {
			switch {
			case a.Position == nil && b.Position != nil:
				return -1
			case b.Position == nil && a.Position != nil:
				return 1
			case a.Position != nil:
				n = cmp.Compare(*a.Position, *b.Position)
			default:
				n = timestampCmp(b.ImportedAt, a.ImportedAt)
			}
		} else {
			switch pref.Sort {
			case "size":
				n = cmp.Compare(a.Size, b.Size)
			case "resolution":
				n = cmp.Compare(int64(a.Width)*int64(a.Height), int64(b.Width)*int64(b.Height))
			}
			if n == 0 {
				n = timestampCmp(a.CreatedAt, b.CreatedAt)
			}
			if pref.Dir == "desc" {
				n = -n
			}
		}
		if n != 0 {
			return n
		}
		if n = CompareNames(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	}
}

// Stored timestamps are UTC. Omitting trailing fractional zeros must not put
// a whole second after the following fractional second.
func timestampCmp(a, b string) int {
	return strings.Compare(strings.TrimSuffix(a, "Z"), strings.TrimSuffix(b, "Z"))
}

type viewedRecord struct {
	FileID string    `json:"fileId"`
	At     time.Time `json:"at"`
}

func lastRecord(ctx context.Context, tx *sql.Tx) (viewedRecord, error) {
	var rec viewedRecord
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT value FROM library_state WHERE key='viewed.last'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &rec)
	}
	return rec, err
}

func (g *Service) Viewed(ctx context.Context, id string) error {
	now := time.Now().UTC()
	changed := false
	var group string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT group_id FROM files WHERE id=?", id).Scan(&group); err != nil {
			return dbError(err)
		}
		old, err := lastRecord(ctx, tx)
		if err != nil {
			return err
		}
		if old.FileID == id && now.Sub(old.At) < 5*time.Second {
			return nil
		}
		rec, err := json.Marshal(viewedRecord{id, now})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO library_state(key,value) VALUES('viewed.last',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(rec))
		changed = err == nil
		if err != nil {
			return err
		}
		return activity.Delta(ctx, tx, now, activity.Change{Opened: 1}, 0, 0)
	})
	if err == nil && changed && g.bus != nil {
		g.bus.Emit(events.DomainEvent{Kind: "fileViewed", Groups: []string{group}, Count: 1})
		g.bus.Publish("viewed", map[string]string{"fileId": id})
		g.bus.Publish("activity", nil)
	}
	return err
}

func lastViewed(ctx context.Context, tx *sql.Tx, cards []Card) (any, error) {
	rec, err := lastRecord(ctx, tx)
	if err != nil || rec.FileID == "" {
		return nil, err
	}
	var group string
	err = tx.QueryRowContext(ctx, "SELECT group_id FROM files WHERE id=?", rec.FileID).Scan(&group)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		if c.ID != group {
			continue
		}
		files, err := fileRows(ctx, tx, group)
		if err != nil {
			return nil, err
		}
		view, _, err := preferences(ctx, tx, group)
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(files, func(f FileRow) bool { return f.ID == rec.FileID })
		if index < 0 {
			return nil, nil
		}
		selected := files[index]
		compare := browseComparison(view, c.Palette)
		position := 1
		for _, file := range files {
			if compare(file, selected) < 0 {
				position++
			}
		}
		return map[string]any{"file": selected.FileRef, "group": GroupLabel{ID: c.ID, Name: c.Name}, "position": position, "total": len(files), "viewedAt": rec.At.Local()}, nil
	}
	return nil, nil
}

func (g *Service) Home(ctx context.Context, brief bool) (any, error) {
	var output any
	// Only cache data under a version observed before the read transaction.
	base := g.session.Version()
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		ids := []string{}
		if err := eachRow(ctx, tx, "SELECT id FROM groups ORDER BY position,id", nil, func(r *sql.Rows) error {
			var id string
			if err := r.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		}); err != nil {
			return err
		}
		cards := make([]Card, 0, len(ids))
		summaries := make([]map[string]any, 0, len(ids))
		var bytes int64
		var count int
		for _, id := range ids {
			v := g.session.GroupVersion(id)
			if v > base {
				v = base
			}
			c, err := g.card(ctx, tx, id, v)
			if err != nil {
				return err
			}
			cards = append(cards, c)
			count += c.FileCount
			bytes += c.Bytes
			if brief {
				summaries = append(summaries, map[string]any{"id": id, "name": c.Name, "fileCount": c.FileCount, "cover": c.Cover})
			}
		}
		if brief {
			output = summaries
			return nil
		}
		var view string
		err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM gallery_prefs WHERE key='home.view'),'{}')").Scan(&view)
		if err != nil {
			return err
		}
		var recent int
		err = tx.QueryRowContext(ctx, "SELECT count(*) FROM files WHERE imported_at>=?", time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339Nano)).Scan(&recent)
		if err != nil {
			return err
		}
		viewed, err := lastViewed(ctx, tx, cards)
		if err != nil {
			return err
		}
		output = map[string]any{"groups": cards, "view": jsontext.Value(view), "stats": map[string]any{"groupCount": len(ids), "fileCount": count, "bytes": bytes, "recentCount": recent}, "lastViewed": viewed}
		return nil
	})
	return output, err
}

func (g *Service) Pictures(ctx context.Context, id string, cursor, limit int) (any, error) {
	if cursor < 0 {
		return nil, invalid("cursor")
	}
	if limit < 1 || limit > 500 {
		return nil, invalid("limit")
	}
	var result any
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, id); err != nil {
			return err
		}
		pics := []FileRef{}
		err := eachRow(ctx, tx, "SELECT "+refCols+" FROM files f WHERE group_id=? AND kind='image' ORDER BY rtrim(imported_at,'Z') DESC,id DESC LIMIT ? OFFSET ?", []any{id, limit + 1, cursor}, func(r *sql.Rows) error {
			var f FileRef
			if err := r.Scan(f.scanArgs()...); err != nil {
				return err
			}
			pics = append(pics, f)
			return nil
		})
		if err != nil {
			return err
		}
		var next *int
		if len(pics) > limit {
			n := cursor + limit
			next = &n
			pics = pics[:limit]
		}
		covers, err := autoCovers(ctx, tx, id)
		result = map[string]any{"files": pics, "nextCursor": next, "autoCovers": covers}
		return err
	})
	return result, err
}

func (g *Service) Random(ctx context.Context, exclude string, n int, sample bool) (any, error) {
	if n < 1 || n > 1000 {
		return nil, invalid("n")
	}
	list := []map[string]any{}
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return eachRow(ctx, tx, "SELECT "+refCols+",g.id,g.name FROM files f JOIN groups g ON g.id=f.group_id WHERE f.kind='image' AND f.id<>? ORDER BY random() LIMIT ?", []any{exclude, n}, func(r *sql.Rows) error {
			var f FileRef
			var id, name string
			if err := r.Scan(append(f.scanArgs(), &id, &name)...); err != nil {
				return err
			}
			list = append(list, map[string]any{"file": f, "group": map[string]string{"id": id, "name": name}})
			return nil
		})
	})
	if sample {
		return list, err
	}
	if len(list) == 0 {
		return jsontext.Value("null"), err
	}
	return list[0], err
}
