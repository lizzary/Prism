package search

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"prism/internal/gallery"
)

type GroupHit struct {
	Group
	FileCount int              `json:"fileCount"`
	Cover     *gallery.FileRef `json:"cover"`
	Ranges    []interval       `json:"ranges"`
}
type ColorHit struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Color     string     `json:"color"`
	Config    string     `json:"config"`
	ConfigID  string     `json:"configId"`
	Group     Group      `json:"group"`
	FileCount int        `json:"fileCount"`
	Ranges    []interval `json:"ranges"`
}

type place[T any] struct {
	item             T
	position, length int
	id               string
}

func nameRank[T any](list []place[T], item T, id, name, q string) []place[T] {
	folded := gallery.Normalize(name)
	pos := strings.Index(folded, q)
	if pos < 0 {
		return list
	}
	return append(list, place[T]{item, utf8.RuneCountInString(folded[:pos]), utf8.RuneCountInString(name), id})
}
func top[T any](list []place[T], limit int) []place[T] {
	slices.SortFunc(list, func(a, b place[T]) int {
		return cmp.Or(cmp.Compare(a.position, b.position), cmp.Compare(a.length, b.length), strings.Compare(a.id, b.id))
	})
	return list[:min(len(list), limit)]
}

func firstRange(name, term string) []interval {
	ranges := excerpt(name, []string{term}, false).Ranges
	return ranges[:min(1, len(ranges))]
}

func places(ctx context.Context, tx *sql.Tx, text string, out *Result, scope []string) error {
	q := gallery.Normalize(text)
	if q == "" {
		return nil
	}
	allowed := make(map[string]bool, len(scope))
	for _, id := range scope {
		allowed[id] = true
	}
	var groups []place[GroupHit]
	err := each(ctx, tx, "SELECT id,name FROM groups", nil, func(rows *sql.Rows) error {
		var g GroupHit
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			return err
		}
		if scope != nil && !allowed[g.ID] {
			return nil
		}
		groups = nameRank(groups, g, g.ID, g.Name, q)
		return nil
	})
	if err != nil {
		return err
	}
	maxGroups, maxColors := 6, 8
	if scope != nil {
		maxGroups, maxColors = len(groups), int(^uint(0)>>1)
	}
	for _, p := range top(groups, maxGroups) {
		g := p.item
		g.Ranges = firstRange(g.Name, q)
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM files WHERE group_id=?", g.ID).Scan(&g.FileCount); err != nil {
			return err
		}
		g.Cover, err = gallery.FirstCover(ctx, tx, g.ID)
		if err != nil {
			return err
		}
		out.Groups = append(out.Groups, g)
	}
	var colors []place[ColorHit]
	err = each(ctx, tx, `SELECT c.id,c.name,c.color,k.id,k.name,g.id,g.name FROM color_groups c
 JOIN color_configs k ON k.id=c.config_id JOIN groups g ON g.id=k.group_id`, nil, func(rows *sql.Rows) error {
		var c ColorHit
		if err := rows.Scan(&c.ID, &c.Name, &c.Color, &c.ConfigID, &c.Config, &c.Group.ID, &c.Group.Name); err != nil {
			return err
		}
		if scope != nil && !allowed[c.Group.ID] {
			return nil
		}
		colors = nameRank(colors, c, c.ID, c.Name, q)
		return nil
	})
	if err != nil {
		return err
	}
	var ids []string
	for _, p := range top(colors, maxColors) {
		c := p.item
		c.Ranges = firstRange(c.Name, q)
		out.ColorGroups = append(out.ColorGroups, c)
		ids = append(ids, c.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return each(ctx, tx, `SELECT color_group_id,count(*) FROM file_colors
 WHERE color_group_id IN (SELECT value FROM json_each(?)) GROUP BY color_group_id`, []any{jsonArg(ids)}, func(rows *sql.Rows) error {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		out.ColorGroups[slices.Index(ids, id)].FileCount = n
		return nil
	})
}

type BoardFile struct {
	ID      string   `json:"id"`
	Matched []string `json:"matched"`
}
type Board struct {
	Files       []BoardFile `json:"files"`
	ColorGroups []string    `json:"colorGroups"`
}

type groupMissing struct{}

func (groupMissing) Error() string { return "Group not found" }
func (groupMissing) Code() string  { return "notFound" }

func (s *Service) Find(ctx context.Context, id, text string) (Board, error) {
	out := Board{Files: []BoardFile{}, ColorGroups: []string{}}
	terms := split(text)
	version := s.gallery.TagVersion()
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var active *string
		if err := tx.QueryRowContext(ctx, "SELECT active_config_id FROM groups WHERE id=?", id).Scan(&active); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return groupMissing{}
			}
			return err
		}
		if len(terms) == 0 {
			return nil
		}
		if active != nil {
			err := each(ctx, tx, "SELECT id,name FROM color_groups WHERE config_id=? ORDER BY position,id", []any{*active}, func(rows *sql.Rows) error {
				var color, name string
				if err := rows.Scan(&color, &name); err != nil {
					return err
				}
				name = gallery.Normalize(name)
				for _, t := range terms {
					if !strings.Contains(name, t) {
						return nil
					}
				}
				out.ColorGroups = append(out.ColorGroups, color)
				return nil
			})
			if err != nil {
				return err
			}
		}
		q, err := s.candidates(ctx, tx, version, terms, Domains{Tags: true, Positive: true, Negative: true}, id)
		if err != nil {
			return err
		}
		q.combine()
		query := "WITH " + strings.Join(q.ctes, ",") + ` SELECT f.id,sum(field) FROM matches m JOIN files f USING(seq) GROUP BY f.seq`
		return each(ctx, tx, query, q.args, func(rows *sql.Rows) error {
			var file BoardFile
			var fields int
			if err := rows.Scan(&file.ID, &fields); err != nil {
				return err
			}
			file.Matched = matched(fields)
			out.Files = append(out.Files, file)
			return nil
		})
	})
	return out, err
}
