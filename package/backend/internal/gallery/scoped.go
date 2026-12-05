package gallery

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"slices"
	"strings"
)

type ScopedCard struct {
	Card
	ConfigCount int `json:"configCount"`
	Position    int `json:"position"`
}

// ScopedCards returns cards in the same order as Home without reading other groups.
func (g *Service) ScopedCards(ctx context.Context, scope []string, offset, limit int) ([]ScopedCard, int, error) {
	data, err := json.Marshal(scope)
	if err != nil {
		return nil, 0, err
	}
	cards := []ScopedCard{}
	var total int
	base := g.session.Version()
	err = g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		ids := []string{}
		err := eachRow(ctx, tx, "SELECT id FROM groups WHERE id IN (SELECT value FROM json_each(?)) ORDER BY position,id", []any{string(data)}, func(r *sql.Rows) error {
			var id string
			if err := r.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		})
		if err != nil {
			return err
		}
		total = len(ids)
		for i, id := range ids[min(offset, total):min(offset+limit, total)] {
			configs, active, err := configs(ctx, tx, id)
			if err != nil {
				return err
			}
			c, err := g.cardWithConfigs(ctx, tx, id, min(base, g.session.GroupVersion(id)), configs, active)
			if err != nil {
				return err
			}
			cards = append(cards, ScopedCard{Card: c, ConfigCount: len(configs), Position: offset + i})
		}
		return nil
	})
	return cards, total, err
}

// UpdateScopedGroup changes the order of the visible cards within their
// existing slots. Groups outside the scope retain their place.
func (g *Service) UpdateScopedGroup(ctx context.Context, id string, scope []string, name *string, position *int) error {
	if !slices.Contains(scope, id) {
		return invalid("groupId")
	}
	if name != nil && !validName(*name, 80) {
		return invalid("name")
	}
	data, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, id); err != nil {
			return err
		}
		if position != nil {
			var ids []string
			var positions []int
			err := eachRow(ctx, tx, "SELECT id,position FROM groups WHERE id IN (SELECT value FROM json_each(?)) ORDER BY position,id", []any{string(data)}, func(r *sql.Rows) error {
				var group string
				var p int
				if err := r.Scan(&group, &p); err != nil {
					return err
				}
				ids = append(ids, group)
				positions = append(positions, p)
				return nil
			})
			if err != nil {
				return err
			}
			if *position < 0 || *position >= len(ids) {
				return invalid("position")
			}
			previous := slices.Index(ids, id)
			ids = slices.Delete(ids, previous, previous+1)
			ids = slices.Insert(ids, *position, id)
			for i, v := range ids {
				if _, err := tx.ExecContext(ctx, "UPDATE groups SET position=? WHERE id=?", positions[i], v); err != nil {
					return err
				}
			}
		}
		if name != nil {
			_, err := tx.ExecContext(ctx, "UPDATE groups SET name=? WHERE id=?", strings.TrimSpace(*name), id)
			return err
		}
		return nil
	})
	if err == nil {
		g.changed(id)
	}
	return err
}

func (g *Service) BrowseFiles(ctx context.Context, group, color string, imported bool, offset, limit int) ([]FileRef, int, error) {
	out := []FileRef{}
	total := 0
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		cs, active, err := configs(ctx, tx, group)
		if err != nil {
			return err
		}
		var palette *ColorConfig
		colorConfig := ""
		for i, c := range cs {
			if active != nil && *active == c.ID {
				palette = &cs[i]
			}
			if slices.ContainsFunc(c.ColorGroups, func(v ColorGroup) bool { return v.ID == color }) {
				colorConfig = c.ID
			}
		}
		if color != "" && colorConfig == "" {
			return invalid("colorGroupId")
		}
		rows, err := fileRows(ctx, tx, group)
		if err != nil {
			return err
		}
		if color != "" {
			rows = slices.DeleteFunc(rows, func(r FileRow) bool { return r.Colors[colorConfig] != color })
		}
		if imported {
			slices.SortFunc(rows, func(a, b FileRow) int {
				return cmp.Or(timestampCmp(b.ImportedAt, a.ImportedAt), strings.Compare(b.ID, a.ID))
			})
		} else {
			view, _, err := preferences(ctx, tx, group)
			if err != nil {
				return err
			}
			slices.SortFunc(rows, browseComparison(view, palette))
		}
		total = len(rows)
		for _, r := range rows[min(offset, total):min(offset+limit, total)] {
			out = append(out, r.FileRef)
		}
		return nil
	})
	return out, total, err
}

func (g *Service) PositionFiles(ctx context.Context, group string, ids []string, position int) error {
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		rows, err := fileRows(ctx, tx, group)
		if err != nil {
			return err
		}
		slices.SortFunc(rows, browseComparison([]byte(`{"sort":"custom","dir":"asc"}`), nil))
		selected := map[string]bool{}
		for _, id := range ids {
			selected[id] = true
		}
		var rest []string
		for _, row := range rows {
			if !selected[row.ID] {
				rest = append(rest, row.ID)
			}
		}
		if len(selected) != len(rows)-len(rest) || position < 0 || position > len(rest) {
			return invalid("position")
		}
		order := slices.Insert(rest, position, uniqueIDs(ids)...)
		raw, err := json.Marshal(order)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE files SET position=j.key FROM json_each(?) j WHERE files.id=j.value AND files.group_id=?", string(raw), group)
		return err
	})
	if err == nil {
		g.changed(group)
	}
	return err
}
