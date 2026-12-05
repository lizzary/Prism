package mcpserver

import (
	"context"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"prism/internal/gallery"
)

type GroupList struct {
	Group
	Page
}
type GroupUpdate struct {
	Group
	Name     *string `json:"name,omitempty"`
	Position *int    `json:"position,omitempty" jsonschema:"Index in the key's visible home group order."`
}
type Color struct {
	Group
	ColorID string `json:"colorGroupId"`
}
type ColorCreate struct {
	Group
	ConfigID   string   `json:"configId,omitempty"`
	ConfigName string   `json:"configName,omitempty" jsonschema:"Name for the first configuration when this group has none."`
	Name       string   `json:"name"`
	Hex        string   `json:"color"`
	Index      *int     `json:"index,omitempty"`
	FileIDs    []string `json:"fileIds,omitempty"`
}
type ColorUpdate struct {
	Color
	Name     *string `json:"name,omitempty"`
	Hex      *string `json:"color,omitempty"`
	Position *int    `json:"position,omitempty"`
}

func (c *call) requireColor(ctx context.Context, id, group string) error {
	if err := c.group(group); err != nil {
		return err
	}
	cfg, err := c.Gallery.ColorConfigs(ctx, group)
	if err != nil {
		return err
	}
	for _, config := range cfg.Configs {
		if slices.ContainsFunc(config.ColorGroups, func(v gallery.ColorGroup) bool { return v.ID == id }) {
			return nil
		}
	}
	return forbidden
}

func (c *call) groups(s *mcp.Server) {
	register(c, s, "list_groups", "List accessible group cards in home order.", func(ctx context.Context, in Page) (any, error) {
		offset, limit, err := in.bounds()
		if err != nil {
			return nil, err
		}
		rows, total, err := c.Gallery.ScopedCards(ctx, c.key.Scope.GroupIDs, offset, limit)
		return map[string]any{"groups": rows, "total": total, "offset": offset}, err
	})
	register(c, s, "get_group", "Read a group's covers, configurations and colors.", func(ctx context.Context, in Group) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		card, err := c.Gallery.Card(ctx, in.GroupID)
		if err != nil {
			return nil, err
		}
		cfg, err := c.Gallery.ColorConfigs(ctx, in.GroupID)
		return map[string]any{"group": card, "configurations": cfg}, err
	})
	register(c, s, "update_group", "Rename a group or change its position in the visible home order.", func(ctx context.Context, in GroupUpdate) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		if in.Position == nil && in.Name == nil {
			return nil, invalid("update")
		}
		return nil, c.Gallery.UpdateScopedGroup(ctx, in.GroupID, c.key.Scope.GroupIDs, in.Name, in.Position)
	})
	register(c, s, "delete_group", "Delete the group and recycle its files.", func(ctx context.Context, in Group) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		n, err := c.Gallery.DeleteGroup(ctx, in.GroupID)
		return map[string]int{"removedFiles": n}, err
	})
	register(c, s, "list_color_groups", "List colors and file counts in configuration order. Empty configurations also appear.", func(ctx context.Context, in GroupList) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		offset, limit, err := in.bounds()
		if err != nil {
			return nil, err
		}
		cfg, err := c.Gallery.ColorConfigs(ctx, in.GroupID)
		if err != nil {
			return nil, err
		}
		type row struct {
			ConfigID   string              `json:"configId"`
			ConfigName string              `json:"configName"`
			Color      *gallery.ColorGroup `json:"colorGroup"`
		}
		all := []row{}
		for _, config := range cfg.Configs {
			if len(config.ColorGroups) == 0 {
				all = append(all, row{config.ID, config.Name, nil})
			}
			for _, color := range config.ColorGroups {
				all = append(all, row{config.ID, config.Name, &color})
			}
		}
		return map[string]any{"items": all[min(len(all), offset):min(len(all), offset+limit)], "total": len(all), "activeConfigId": cfg.Active}, nil
	})
	register(c, s, "create_color_group", "Create a color. Optionally create the group's first configuration and assign files (also requires file.edit).", func(ctx context.Context, in ColorCreate) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		if in.ConfigID != "" {
			configs, err := c.Gallery.ColorConfigs(ctx, in.GroupID)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(configs.Configs, func(config gallery.ColorConfig) bool { return config.ID == in.ConfigID }) {
				return nil, forbidden
			}
		}
		if len(in.FileIDs) > 0 {
			if !c.key.Allows("file.edit") {
				return nil, forbidden
			}
			if err := c.memberFiles(ctx, in.GroupID, in.FileIDs); err != nil {
				return nil, err
			}
		}
		return c.Gallery.CreateGroupColor(ctx, in.GroupID, in.ConfigID, in.ConfigName, gallery.NewColor{Name: in.Name, Color: in.Hex, Index: in.Index, FileIDs: in.FileIDs})
	})
	register(c, s, "update_color_group", "Rename, recolor or reposition a color within its configuration.", func(ctx context.Context, in ColorUpdate) (any, error) {
		if err := c.requireColor(ctx, in.ColorID, in.GroupID); err != nil {
			return nil, err
		}
		return nil, c.Gallery.UpdateColor(ctx, in.ColorID, in.Name, in.Hex, in.Position)
	})
	register(c, s, "delete_color_group", "Remove a color and its assignments.", func(ctx context.Context, in Color) (any, error) {
		if err := c.requireColor(ctx, in.ColorID, in.GroupID); err != nil {
			return nil, err
		}
		_, err := c.Gallery.DeleteColor(ctx, in.ColorID)
		return nil, err
	})
}
