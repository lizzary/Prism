package gallery

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"
)

type ConfigList struct {
	Configs   []ColorConfig     `json:"configs"`
	Active    *string           `json:"activeConfigId"`
	FileCount int               `json:"fileCount"`
	IDs       map[string]string `json:"idMap,omitzero"`
}

func (g *Service) ColorConfigs(ctx context.Context, id string) (ConfigList, error) {
	var out ConfigList
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		var e error
		out.Configs, out.Active, e = configs(ctx, tx, id)
		if e != nil {
			return e
		}
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM files WHERE group_id=?", id).Scan(&out.FileCount)
	})
	return out, err
}

func resolveID(id, prefix string, owned map[string]bool, ids map[string]string, seen map[string]bool) (string, error) {
	if id == "" || seen[id] {
		return "", invalid("id")
	}
	seen[id] = true
	if owned[id] {
		return id, nil
	}
	if (strings.HasPrefix(id, "cc_") || strings.HasPrefix(id, "cg_")) && len(id) == 29 {
		if _, err := ulid.ParseStrict(id[3:]); err == nil {
			return "", invalid("id")
		}
	}
	allocated := newID(prefix)
	ids[id] = allocated
	return allocated, nil
}

func (g *Service) SaveConfigs(ctx context.Context, id string, items []ColorConfig, active *string) (ConfigList, error) {
	if items == nil {
		return ConfigList{}, invalid("configs")
	}
	ids := map[string]string{}
	seen := map[string]bool{}
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		old, _, err := configs(ctx, tx, id)
		if err != nil {
			return err
		}
		owned := map[string]bool{}
		colors := map[string]map[string]bool{}
		for _, c := range old {
			owned[c.ID] = true
			colors[c.ID] = map[string]bool{}
			for _, color := range c.ColorGroups {
				colors[c.ID][color.ID] = true
			}
		}
		for i, c := range items {
			if c.ColorGroups == nil {
				return invalid("colorGroups")
			}
			cid, err := resolveID(c.ID, "cc_", owned, ids, seen)
			if err != nil {
				return err
			}
			if !validName(c.Name, 40) {
				return invalid("name")
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO color_configs(id,group_id,name,position) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,position=excluded.position", cid, id, strings.TrimSpace(c.Name), i); err != nil {
				return err
			}
			for j, color := range c.ColorGroups {
				gid, err := resolveID(color.ID, "cg_", colors[cid], ids, seen)
				if err != nil {
					return err
				}
				if !validName(color.Name, 40) {
					return invalid("name")
				}
				if !colorPattern.MatchString(color.Color) {
					return invalid("color")
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO color_groups(id,config_id,name,color,position) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,color=excluded.color,position=excluded.position", gid, cid, strings.TrimSpace(color.Name), strings.ToLower(color.Color), j); err != nil {
					return err
				}
			}
		}
		for _, c := range old {
			if !seen[c.ID] {
				if _, err := tx.ExecContext(ctx, "DELETE FROM color_configs WHERE id=?", c.ID); err != nil {
					return err
				}
				continue
			}
			for _, color := range c.ColorGroups {
				if !seen[color.ID] {
					if _, err := tx.ExecContext(ctx, "DELETE FROM color_groups WHERE id=?", color.ID); err != nil {
						return err
					}
				}
			}
		}
		if active != nil {
			if mapped, ok := ids[*active]; ok {
				active = &mapped
			}
		}
		return setActive(ctx, tx, id, active)
	})
	if err != nil {
		return ConfigList{}, err
	}
	g.changed(id)
	out, err := g.ColorConfigs(ctx, id)
	out.IDs = ids
	return out, err
}

func setActive(ctx context.Context, tx *sql.Tx, group string, active *string) error {
	if err := requireGroup(ctx, tx, group); err != nil {
		return err
	}
	if active != nil {
		var valid bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM color_configs WHERE group_id=? AND id=?)", group, *active).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return invalid("configId")
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE groups SET active_config_id=? WHERE id=?", active, group)
	return err
}

func (g *Service) SetActive(ctx context.Context, group string, active *string) error {
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error { return setActive(ctx, tx, group, active) })
	if err == nil {
		g.changed(group)
	}
	return err
}

func setFileColor(ctx context.Context, tx *sql.Tx, group, fileID string, colorID *string) error {
	var seq int64
	var active *string
	err := tx.QueryRowContext(ctx, "SELECT f.seq,g.active_config_id FROM files f JOIN groups g ON g.id=f.group_id WHERE f.id=? AND g.id=?", fileID, group).Scan(&seq, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if colorID == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM file_colors WHERE file_seq=? AND config_id=?", seq, active)
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO file_colors(file_seq,config_id,color_group_id) SELECT ?,config_id,id FROM color_groups WHERE id=? AND config_id=? ON CONFLICT(file_seq,config_id) DO UPDATE SET color_group_id=excluded.color_group_id`, seq, *colorID, active)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return invalid("colorGroupId")
	}
	return nil
}

func (g *Service) Arrange(ctx context.Context, group string, order []string, colors map[string]*string) error {
	if order == nil && colors == nil {
		return invalid("arrangement")
	}
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, group); err != nil {
			return err
		}
		if order != nil {
			data, err := json.Marshal(order)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE files SET position=NULL WHERE group_id=? AND position IS NOT NULL", group); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE files SET position=r.pos FROM
 (SELECT value,min(key) AS pos FROM json_each(?) GROUP BY value) AS r
 WHERE files.id=r.value AND files.group_id=?`, string(data), group)
			if err != nil {
				return err
			}
		}
		for file, color := range colors {
			if err := setFileColor(ctx, tx, group, file, color); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		g.changed(group)
	}
	return err
}

func colorOrder(ctx context.Context, tx *sql.Tx, config string) (string, []string, error) {
	var group string
	if err := tx.QueryRowContext(ctx, "SELECT group_id FROM color_configs WHERE id=?", config).Scan(&group); err != nil {
		return "", nil, dbError(err)
	}
	ids := []string{}
	err := eachRow(ctx, tx, "SELECT id FROM color_groups WHERE config_id=? ORDER BY position,id", []any{config}, func(r *sql.Rows) error {
		var id string
		if err := r.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	})
	return group, ids, err
}

func writeColorOrder(ctx context.Context, tx *sql.Tx, ids []string) error {
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE color_groups SET position=? WHERE id=?", i, id); err != nil {
			return err
		}
	}
	return nil
}

func (g *Service) OrderColors(ctx context.Context, config string, ids []string) error {
	var group string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		owner, old, err := colorOrder(ctx, tx, config)
		if err != nil {
			return err
		}
		group = owner
		a, b := slices.Clone(old), slices.Clone(ids)
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			return invalid("colorGroupIds")
		}
		return writeColorOrder(ctx, tx, ids)
	})
	if err == nil {
		g.changed(group)
	}
	return err
}

type NewColor struct {
	Name    string   `json:"name"`
	Color   string   `json:"color"`
	Index   *int     `json:"index"`
	FileIDs []string `json:"fileIds"`
}

func (g *Service) CreateColor(ctx context.Context, config string, in NewColor) (ColorGroup, error) {
	return g.CreateGroupColor(ctx, "", config, "", in)
}

// CreateGroupColor creates the first configuration atomically with its first
// color; existing configurations always require an explicit, owned ID.
func (g *Service) CreateGroupColor(ctx context.Context, groupID, config, firstName string, in NewColor) (ColorGroup, error) {
	out := ColorGroup{ID: newID("cg_"), Name: strings.TrimSpace(in.Name), Color: strings.ToLower(in.Color)}
	if !validName(out.Name, 40) {
		return out, invalid("name")
	}
	if !colorPattern.MatchString(out.Color) {
		return out, invalid("color")
	}
	var group string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if config == "" {
			if groupID == "" || !validName(firstName, 40) {
				return invalid("configName")
			}
			config = newID("cc_")
			result, err := tx.ExecContext(ctx, "INSERT INTO color_configs(id,group_id,name,position) SELECT ?,?,?,0 WHERE NOT EXISTS(SELECT 1 FROM color_configs WHERE group_id=?)", config, groupID, strings.TrimSpace(firstName), groupID)
			if err != nil {
				return err
			}
			if count, _ := result.RowsAffected(); count != 1 {
				return invalid("configId")
			}
			if err := setActive(ctx, tx, groupID, &config); err != nil {
				return err
			}
		}
		owner, order, err := colorOrder(ctx, tx, config)
		if err != nil {
			return err
		}
		group = owner
		if groupID != "" && groupID != owner {
			return invalid("configId")
		}
		idx := len(order)
		if in.Index != nil {
			idx = *in.Index
			if idx < 0 || idx > len(order) {
				return invalid("index")
			}
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO color_groups(id,config_id,name,color,position) VALUES(?,?,?,?,?)", out.ID, config, out.Name, out.Color, idx); err != nil {
			return err
		}
		if err := writeColorOrder(ctx, tx, slices.Insert(order, idx, out.ID)); err != nil {
			return err
		}
		if len(in.FileIDs) > 0 {
			var active *string
			if err := tx.QueryRowContext(ctx, "SELECT active_config_id FROM groups WHERE id=?", group).Scan(&active); err != nil {
				return err
			}
			if active == nil || *active != config {
				return invalid("fileIds")
			}
			for _, id := range in.FileIDs {
				if err := setFileColor(ctx, tx, group, id, &out.ID); err != nil {
					return err
				}
			}
		}
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM file_colors WHERE color_group_id=?", out.ID).Scan(&out.FileCount)
	})
	if err == nil {
		g.changed(group)
	}
	return out, err
}

func (g *Service) EditColor(ctx context.Context, id string, name, color *string) error {
	return g.UpdateColor(ctx, id, name, color, nil)
}

func (g *Service) UpdateColor(ctx context.Context, id string, name, color *string, position *int) error {
	if name != nil {
		n := strings.TrimSpace(*name)
		if !validName(n, 40) {
			return invalid("name")
		}
		name = &n
	}
	if color != nil {
		c := strings.ToLower(*color)
		if !colorPattern.MatchString(c) {
			return invalid("color")
		}
		color = &c
	}
	var group string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT c.group_id FROM color_groups g JOIN color_configs c ON c.id=g.config_id WHERE g.id=?", id).Scan(&group); err != nil {
			return dbError(err)
		}
		if position != nil {
			var config string
			if err := tx.QueryRowContext(ctx, "SELECT config_id FROM color_groups WHERE id=?", id).Scan(&config); err != nil {
				return dbError(err)
			}
			_, order, err := colorOrder(ctx, tx, config)
			if err != nil {
				return err
			}
			if *position < 0 || *position >= len(order) {
				return invalid("position")
			}
			idx := slices.Index(order, id)
			order = slices.Delete(order, idx, idx+1)
			if err := writeColorOrder(ctx, tx, slices.Insert(order, *position, id)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE color_groups SET name=coalesce(?,name),color=coalesce(?,color) WHERE id=?", name, color, id)
		return err
	})
	if err == nil {
		g.changed(group)
	}
	return err
}

func (g *Service) DeleteColor(ctx context.Context, id string) (NewColor, error) {
	var group string
	out := NewColor{FileIDs: []string{}}
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT c.group_id,g.name,g.color,(SELECT count(*) FROM color_groups p WHERE p.config_id=c.id AND (p.position,p.id)<(g.position,g.id)) FROM color_groups g JOIN color_configs c ON c.id=g.config_id WHERE g.id=?`, id).Scan(&group, &out.Name, &out.Color, &out.Index); err != nil {
			return dbError(err)
		}
		if err := eachRow(ctx, tx, "SELECT f.id FROM file_colors c JOIN files f ON f.seq=c.file_seq WHERE c.color_group_id=? ORDER BY f.seq", []any{id}, func(r *sql.Rows) error {
			var fid string
			if err := r.Scan(&fid); err != nil {
				return err
			}
			out.FileIDs = append(out.FileIDs, fid)
			return nil
		}); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM color_groups WHERE id=?", id)
		return err
	})
	if err == nil {
		g.changed(group)
	}
	return out, err
}

func (g *Service) AllColors(ctx context.Context) (any, error) {
	out := []map[string]any{}
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return eachRow(ctx, tx, `SELECT c.id,c.name,c.color,k.id,k.name,g.id,g.name,count(fc.file_seq) FROM color_groups c JOIN color_configs k ON k.id=c.config_id JOIN groups g ON g.id=k.group_id LEFT JOIN file_colors fc ON fc.color_group_id=c.id GROUP BY c.id ORDER BY g.position,k.position,c.position,c.id`, nil, func(r *sql.Rows) error {
			var c ColorGroup
			var kid, kname, gid, gname string
			if err := r.Scan(&c.ID, &c.Name, &c.Color, &kid, &kname, &gid, &gname, &c.FileCount); err != nil {
				return err
			}
			out = append(out, map[string]any{"id": c.ID, "name": c.Name, "color": c.Color, "fileCount": c.FileCount, "config": map[string]string{"id": kid, "name": kname}, "group": map[string]string{"id": gid, "name": gname}})
			return nil
		})
	})
	return out, err
}
