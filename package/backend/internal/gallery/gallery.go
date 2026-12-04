// Package gallery manages the contents and page settings of one open library.
package gallery

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"prism/internal/events"
	"prism/internal/library"
)

type Service struct {
	session *library.Session
	bus     *events.Bus
	fileState
	// A cached cover list also records that this group existed at this version.
	covers sync.Map // group ID -> coverCache
}

func New(session *library.Session, bus *events.Bus) *Service {
	return &Service{session: session, bus: bus}
}

type problem struct{ code, field string }

func (p problem) Error() string {
	if p.field != "" {
		return p.code + ": " + p.field
	}
	return p.code
}

func (p problem) Code() string { return p.code }

func (p problem) Field() string { return p.field }

func invalid(field string) error { return problem{"invalid", field} }

func notFound() error { return problem{"notFound", ""} }

func dbError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	return err
}

func newID(prefix string) string { return prefix + strings.ToLower(ulid.Make().String()) }

func localTime(value string) string {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return t.Local().Format(time.RFC3339Nano)
}

func (g *Service) changed(ids ...string) {
	g.session.Changed(ids...)
	for _, id := range ids {
		g.covers.Delete(id)
	}
	if g.bus != nil {
		g.bus.InvalidateLibrary(ids...)
		g.bus.Emit(events.DomainEvent{Kind: "libraryChanged", Groups: ids})
	}
}

func (g *Service) Exists(ctx context.Context, id string) error {
	return g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return requireGroup(ctx, tx, id)
	})
}

func requireGroup(ctx context.Context, tx *sql.Tx, id string) error {
	var ok int
	return dbError(tx.QueryRowContext(ctx, "SELECT 1 FROM groups WHERE id=?", id).Scan(&ok))
}

func validName(name string, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(name))
	return n > 0 && n <= max
}

var colorPattern = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

type FileRef struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Ext      string   `json:"ext"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	Duration *float64 `json:"duration"`
	V        string   `json:"v"`
}

const refCols = "f.id,f.kind,f.name,f.ext,f.width,f.height,f.duration,substr(f.content_hash,1,12)"

func (f *FileRef) scanArgs() []any {
	return []any{&f.ID, &f.Kind, &f.Name, &f.Ext, &f.Width, &f.Height, &f.Duration, &f.V}
}

type ColorGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	FileCount int    `json:"fileCount"`
}
type ColorConfig struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	ColorGroups []ColorGroup `json:"colorGroups"`
}
type Card struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	CreatedAt  string       `json:"createdAt"`
	UpdatedAt  string       `json:"updatedAt"`
	FileCount  int          `json:"fileCount"`
	VideoCount int          `json:"videoCount"`
	Bytes      int64        `json:"bytes"`
	Cover      *FileRef     `json:"cover"`
	Covers     []FileRef    `json:"covers"`
	CoverAuto  bool         `json:"coverAuto"`
	Palette    *ColorConfig `json:"palette"`
}

func eachRow(ctx context.Context, tx *sql.Tx, query string, args []any, visit func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func configs(ctx context.Context, tx *sql.Tx, group string) ([]ColorConfig, *string, error) {
	var active *string
	err := tx.QueryRowContext(ctx, "SELECT active_config_id FROM groups WHERE id=?", group).Scan(&active)
	if err != nil {
		return nil, nil, dbError(err)
	}
	list := []ColorConfig{}
	err = eachRow(ctx, tx, `WITH counts AS (
     SELECT fc.color_group_id,count(*) AS n FROM files f
     JOIN file_colors fc ON f.seq=fc.file_seq WHERE f.group_id=?
     GROUP BY fc.color_group_id
 )
 SELECT c.id,c.name,g.id,g.name,g.color,coalesce(counts.n,0)
 FROM color_configs c LEFT JOIN color_groups g ON c.id=g.config_id
 LEFT JOIN counts ON counts.color_group_id=g.id
 WHERE c.group_id=? ORDER BY c.position,c.id,g.position,g.id`, []any{group, group}, func(r *sql.Rows) error {
		var id, name string
		var gid, gn, color *string
		var count int
		if err := r.Scan(&id, &name, &gid, &gn, &color, &count); err != nil {
			return err
		}
		if len(list) == 0 || list[len(list)-1].ID != id {
			list = append(list, ColorConfig{id, name, []ColorGroup{}})
		}
		if gid != nil {
			c := &list[len(list)-1]
			c.ColorGroups = append(c.ColorGroups, ColorGroup{*gid, *gn, *color, count})
		}
		return nil
	})
	return list, active, err
}

type coverCache struct {
	version int64
	auto    bool
	refs    []FileRef
}

// For large groups only the IDs at selected offsets are materialized as file references.
func coverOffsets(total int) []int {
	n := min(6, total)
	result := make([]int, n)
	for i := 1; i < n; i++ {
		result[i] = 1 + (2*i-1)*(total-1)/(2*(n-1))
	}
	return result
}

func autoCovers(ctx context.Context, tx *sql.Tx, id string) ([]FileRef, error) {
	refs := []FileRef{}
	var images, total int
	if err := tx.QueryRowContext(ctx, "SELECT count(CASE WHEN kind='image' THEN 1 END),count(*) FROM files WHERE group_id=?", id).Scan(&images, &total); err != nil {
		return nil, err
	}
	kind := "image"
	if images == 0 {
		kind = "video"
	} else {
		total = images
	}
	offsets, err := json.Marshal(coverOffsets(total))
	if err != nil {
		return nil, err
	}
	err = eachRow(ctx, tx, `WITH candidates AS (SELECT seq,row_number() OVER (ORDER BY rtrim(imported_at,'Z') DESC,id DESC)-1 AS idx FROM files WHERE group_id=? AND kind=?)
 SELECT `+refCols+` FROM candidates JOIN files f ON f.seq=candidates.seq WHERE idx IN (SELECT value FROM json_each(?)) ORDER BY idx`, []any{id, kind, string(offsets)}, func(r *sql.Rows) error {
		var f FileRef
		if err := r.Scan(f.scanArgs()...); err != nil {
			return err
		}
		refs = append(refs, f)
		return nil
	})
	return refs, err
}

func (g *Service) groupCovers(ctx context.Context, tx *sql.Tx, id string, v int64) (coverCache, error) {
	if cached, ok := g.covers.Load(id); ok && cached.(coverCache).version == v {
		return cached.(coverCache), nil
	}
	refs := []FileRef{}
	err := eachRow(ctx, tx, "SELECT "+refCols+" FROM group_covers c JOIN files f ON f.seq=c.file_seq WHERE c.group_id=? ORDER BY c.ord", []any{id}, func(r *sql.Rows) error {
		var f FileRef
		if err := r.Scan(f.scanArgs()...); err != nil {
			return err
		}
		refs = append(refs, f)
		return nil
	})
	if err != nil {
		return coverCache{}, err
	}
	auto := len(refs) == 0
	if auto {
		refs, err = autoCovers(ctx, tx, id)
		if err != nil {
			return coverCache{}, err
		}
	}
	cached := coverCache{v, auto, refs}
	g.covers.Store(id, cached)
	return cached, nil
}

func (g *Service) card(ctx context.Context, tx *sql.Tx, id string, version int64) (Card, error) {
	configs, active, err := configs(ctx, tx, id)
	if err != nil {
		return Card{}, err
	}
	return g.cardWithConfigs(ctx, tx, id, version, configs, active)
}

func (g *Service) cardWithConfigs(ctx context.Context, tx *sql.Tx, id string, version int64, list []ColorConfig, active *string) (Card, error) {
	var c Card
	err := tx.QueryRowContext(ctx, `SELECT g.id,g.name,g.created_at,coalesce(max(rtrim(f.imported_at,'Z'))||'Z',g.created_at),
 count(f.seq),coalesce(sum(f.kind='video'),0),coalesce(sum(f.size),0)
 FROM groups g LEFT JOIN files f ON f.group_id=g.id
 WHERE g.id=? GROUP BY g.id`, id).Scan(&c.ID, &c.Name, &c.CreatedAt, &c.UpdatedAt, &c.FileCount, &c.VideoCount, &c.Bytes)
	if err != nil {
		return c, dbError(err)
	}
	c.CreatedAt = localTime(c.CreatedAt)
	c.UpdatedAt = localTime(c.UpdatedAt)
	cache, err := g.groupCovers(ctx, tx, id, version)
	if err != nil {
		return c, err
	}
	c.CoverAuto, c.Covers = cache.auto, cache.refs
	if len(c.Covers) > 0 {
		c.Cover = &c.Covers[0]
	}
	if active != nil {
		for i := range list {
			if list[i].ID == *active {
				c.Palette = &list[i]
				break
			}
		}
	}
	return c, err
}

func (g *Service) Card(ctx context.Context, id string) (Card, error) {
	var c Card
	version := g.session.GroupVersion(id)
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var e error
		c, e = g.card(ctx, tx, id, version)
		return e
	})
	return c, err
}

func (g *Service) CreateGroup(ctx context.Context, name string) (Card, error) {
	name = strings.TrimSpace(name)
	if !validName(name, 80) {
		return Card{}, invalid("name")
	}
	id := newID("g_")
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, "INSERT INTO groups(id,name,created_at,position) SELECT ?,?,?,coalesce(min(position),1)-1 FROM groups", id, name, time.Now().UTC().Format(time.RFC3339Nano))
		return e
	})
	if err != nil {
		return Card{}, err
	}
	g.changed(id)
	return g.Card(ctx, id)
}

func (g *Service) PatchGroup(ctx context.Context, id string, name *string, covers *[]string) (Card, error) {
	if name != nil && !validName(*name, 80) {
		return Card{}, invalid("name")
	}
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, id); err != nil {
			return err
		}
		if name != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE groups SET name=? WHERE id=?", strings.TrimSpace(*name), id); err != nil {
				return err
			}
		}
		if covers != nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM group_covers WHERE group_id=?", id); err != nil {
				return err
			}
			ord := 0
			for _, fid := range *covers {
				res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO group_covers(group_id,file_seq,ord) SELECT ?,seq,? FROM files WHERE id=? AND group_id=? AND kind='image'", id, ord, fid, id)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				ord += int(n)
				if ord == 8 {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return Card{}, err
	}
	g.changed(id)
	return g.Card(ctx, id)
}

func (g *Service) OrderGroups(ctx context.Context, ids []string) error {
	if ids == nil {
		return invalid("ids")
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `WITH submitted AS (
     SELECT value,min(key) AS rank FROM json_each(?) GROUP BY value
 ), ordered AS MATERIALIZED (
     SELECT id,row_number() OVER (ORDER BY rank IS NULL,rank,position,id) AS pos
     FROM groups LEFT JOIN submitted ON id=value
 )
 UPDATE groups SET position=ordered.pos FROM ordered WHERE ordered.id=groups.id`, string(data))
		return e
	})
	if err == nil {
		g.changed()
	}
	return err
}

func (g *Service) SavePreference(ctx context.Context, group, kind string, doc jsontext.Value) error {
	if doc.Kind() != '{' || !doc.IsValid() {
		return invalid("document")
	}
	compacted, err := json.Marshal(doc)
	if err != nil || len(compacted) > 64<<10 {
		return invalid("document")
	}
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if group == "" && kind == "home" {
			_, e := tx.ExecContext(ctx, "INSERT INTO gallery_prefs(key,value) VALUES('home.view',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(compacted))
			return e
		}
		if kind != "view" && kind != "board" {
			return invalid("document")
		}
		if err := requireGroup(ctx, tx, group); err != nil {
			return err
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO group_prefs(group_id,"+kind+") VALUES(?,?) ON CONFLICT(group_id) DO UPDATE SET "+kind+"=excluded."+kind, group, string(compacted))
		return e
	})
	if err == nil {
		if group == "" {
			g.changed()
		} else {
			g.changed(group)
		}
	}
	return err
}
