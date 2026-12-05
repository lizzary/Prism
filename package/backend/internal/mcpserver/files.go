package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"prism/internal/gallery"
	"prism/internal/media"
	"prism/internal/search"
)

type FileList struct {
	GroupList
	Order string `json:"order,omitempty" jsonschema:"browse (default) or imported (newest first)."`
	Color string `json:"colorGroupId,omitempty"`
}
type FileGet struct {
	File
	Workflow bool `json:"workflow,omitempty"`
}
type FileBatch struct {
	Group
	IDs []string `json:"fileIds"`
}
type Import struct {
	Group
	Paths []string `json:"paths"`
}
type Task struct {
	ID string `json:"taskId"`
}
type Domains struct {
	Tags        bool     `json:"tags,omitempty"`
	Positive    bool     `json:"positive,omitempty"`
	Negative    bool     `json:"negative,omitempty"`
	Semantic    bool     `json:"semantic,omitempty"`
	Similar     bool     `json:"similar,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	ColorGroups []string `json:"colorGroups,omitempty"`
}
type Search struct {
	Page
	Text    string  `json:"text,omitempty"`
	Domains Domains `json:"domains,omitempty"`
	Image   string  `json:"image,omitempty" jsonschema:"Accessible reference file ID for similar-image search."`
}

func (c *call) memberFiles(ctx context.Context, group string, ids []string) error {
	if err := c.group(group); err != nil {
		return err
	}
	if len(ids) == 0 {
		return invalid("fileIds")
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	var valid bool
	err = c.Session.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM json_each(?) i LEFT JOIN files f ON f.id=i.value AND f.group_id=? WHERE f.seq IS NULL)`, string(raw), group).Scan(&valid)
	})
	if err == nil && !valid {
		return forbidden
	}
	return err
}
func (c *call) files(s *mcp.Server) {
	register(c, s, "list_files", "List files in page order or import order, optionally filtering by a color.", func(ctx context.Context, in FileList) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		if in.Color != "" {
			if err := c.requireColor(ctx, in.Color, in.GroupID); err != nil {
				return nil, err
			}
		}
		if in.Order != "" && in.Order != "browse" && in.Order != "imported" {
			return nil, invalid("order")
		}
		offset, limit, err := in.bounds()
		if err != nil {
			return nil, err
		}
		files, total, err := c.Gallery.BrowseFiles(ctx, in.GroupID, in.Color, in.Order == "imported", offset, limit)
		return map[string]any{"files": files, "total": total, "offset": offset}, err
	})
	register(c, s, "get_file", "Read details, tags, indexing states and optionally the embedded PNG workflow and prompt. Non-standard JSON is returned as text.", c.getFile)
	register(c, s, "view_file", "View a low-quality image preview of an image or video.", func(ctx context.Context, in File) (any, error) {
		if _, err := c.fileGroup(ctx, in.FileID); err != nil {
			return nil, err
		}
		release, err := c.Gallery.MediaReadLock(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		asset, err := c.Media.Resolve(ctx, c.Session.Store, c.Session.Path, in.FileID, "", "low", true)
		if err != nil {
			return nil, err
		}
		defer asset.File.Close()
		// The generator caps this tier at 400 pixels per edge. Bound memory
		// even if a cached preview has been replaced on disk.
		const maxLowBytes = 2 << 20
		data, err := io.ReadAll(io.LimitReader(asset.File, maxLowBytes+1))
		if err != nil {
			return nil, err
		}
		mime := http.DetectContentType(data)
		if len(data) > maxLowBytes || (mime != "image/png" && mime != "image/jpeg") {
			return nil, problem{"unreadable", "Invalid low-quality preview."}
		}
		return &mcp.ImageContent{Data: data, MIMEType: mime}, nil
	})
	register(c, s, "search", "Search names of groups and colors, tags, prompts and configured vector domains within this key's scope.", c.search)
	register(c, s, "add_files", "Import local files or the supported media directly inside local directories. Returns one task ID.", func(ctx context.Context, in Import) (any, error) {
		if err := c.group(in.GroupID); err != nil {
			return nil, err
		}
		for i, path := range in.Paths {
			path, err := c.importSource(path)
			if err != nil {
				return nil, err
			}
			in.Paths[i] = path
		}
		id, err := c.Ingest.ImportPaths(ctx, in.GroupID, in.Paths, c.key.ID)
		return map[string]string{"taskId": id}, err
	})
	register(c, s, "get_task", "Read the progress and result of an import submitted with this key.", func(_ context.Context, in Task) (any, error) {
		task, ok := c.Tasks.Owned(in.ID, c.Session.Path, c.key.ID)
		if !ok || task.Group == nil || !c.key.Contains(task.Group.ID) {
			return nil, forbidden
		}
		return task, nil
	})
	register(c, s, "update_files", "Apply a batch operation to files from one source group. Choose one operation: move, tags, note, color, custom position, or metadata.", c.updateFiles)
	register(c, s, "delete_files", "Recycle files belonging to the specified group.", func(ctx context.Context, in FileBatch) (any, error) {
		if err := c.memberFiles(ctx, in.GroupID, in.IDs); err != nil {
			return nil, err
		}
		n, err := c.Gallery.DeleteFiles(ctx, in.IDs)
		return map[string]int{"removed": n}, err
	})
}

func (c *call) importSource(source string) (string, error) {
	if !filepath.IsAbs(source) {
		return "", invalid("paths")
	}
	path, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", invalid("paths")
	}
	root, err := filepath.EvalSymlinks(c.Session.Path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(relative) {
		return path, nil
	}
	// A gallery contains private previews, backups, trash, and other groups'
	// originals. Only current, authorized original directories are importable.
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if len(parts) >= 4 && strings.EqualFold(parts[0], "library") && strings.EqualFold(parts[1], "groups") && c.key.Contains(parts[2]) && strings.EqualFold(parts[3], "files") {
		return path, nil
	}
	return "", forbidden
}

func (c *call) getFile(ctx context.Context, in FileGet) (any, error) {
	if _, err := c.fileGroup(ctx, in.FileID); err != nil {
		return nil, err
	}
	release, err := c.Gallery.MediaReadLock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	file, err := c.Gallery.File(ctx, in.FileID)
	if err != nil {
		return nil, err
	}
	if err := c.Index.Refresh(ctx, file.Group.ID); err != nil {
		return nil, err
	}
	result := map[string]any{"file": file, "index": c.Index.FileStates(file.ID)}
	if in.Workflow && file.Ext == "png" {
		asset, err := c.Media.Resolve(ctx, c.Session.Store, c.Session.Path, file.ID, "", "original", false)
		if err != nil {
			return nil, err
		}
		defer asset.File.Close()
		stat, err := asset.File.Stat()
		if err != nil {
			return nil, err
		}
		result["embedded"] = media.Workflow(asset.File, stat.Size())
	}
	return result, nil
}

func (c *call) search(ctx context.Context, in Search) (any, error) {
	offset, limit, err := in.bounds()
	if err != nil {
		return nil, err
	}
	if in.Image != "" {
		if _, err := c.fileGroup(ctx, in.Image); err != nil {
			return nil, err
		}
	}
	for _, id := range in.Domains.Groups {
		if err := c.group(id); err != nil {
			return nil, err
		}
	}
	for _, id := range in.Domains.ColorGroups {
		var owner string
		err := c.Session.Store.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "SELECT k.group_id FROM color_groups c JOIN color_configs k ON k.id=c.config_id WHERE c.id=?", id).Scan(&owner)
		})
		if err != nil || !c.key.Contains(owner) {
			return nil, forbidden
		}
	}
	d := in.Domains
	result, err := c.Search.QueryScoped(ctx, search.Input{Text: in.Text, Image: in.Image, Domains: search.Domains{Tags: d.Tags, Positive: d.Positive, Negative: d.Negative, Semantic: d.Semantic, Similar: d.Similar, Groups: d.Groups, ColorGroups: d.ColorGroups}}, c.key.Scope.GroupIDs, offset, limit)
	if err != nil {
		return nil, err
	}
	result.Groups = result.Groups[min(offset, len(result.Groups)):min(offset+limit, len(result.Groups))]
	result.ColorGroups = result.ColorGroups[min(offset, len(result.ColorGroups)):min(offset+limit, len(result.ColorGroups))]
	return result, nil
}

type Comfy struct {
	Model     *string  `json:"model,omitempty"`
	Seed      *string  `json:"seed,omitempty"`
	Positive  *string  `json:"positive,omitempty"`
	Negative  *string  `json:"negative,omitempty"`
	Sampler   *string  `json:"sampler,omitempty"`
	Scheduler *string  `json:"scheduler,omitempty"`
	Steps     *int     `json:"steps,omitempty"`
	CFG       *float64 `json:"cfg,omitempty"`
	Denoise   *float64 `json:"denoise,omitempty"`
}
type FileUpdate struct {
	FileBatch
	Target   string   `json:"targetGroupId,omitempty"`
	Add      []string `json:"addTags,omitempty"`
	Remove   []string `json:"removeTags,omitempty"`
	Note     *string  `json:"note,omitempty"`
	Color    *string  `json:"colorGroupId,omitempty" jsonschema:"Color ID within the active configuration. Empty string removes assignment."`
	Position *int     `json:"position,omitempty" jsonschema:"Insert the selected files together in the group's custom order."`
	Created  *string  `json:"createdAt,omitempty" jsonschema:"RFC 3339 creation time."`
	Comfy    *Comfy   `json:"comfy,omitempty" jsonschema:"Replacement set of ComfyUI parameters."`
}

func (c *call) updateFiles(ctx context.Context, in FileUpdate) (any, error) {
	if err := c.memberFiles(ctx, in.GroupID, in.IDs); err != nil {
		return nil, err
	}
	kinds := 0
	for _, used := range []bool{in.Target != "", len(in.Add)+len(in.Remove) > 0, in.Note != nil, in.Color != nil, in.Position != nil, in.Created != nil || in.Comfy != nil} {
		if used {
			kinds++
		}
	}
	if kinds != 1 {
		return nil, invalid("operation (choose one)")
	}
	switch {
	case in.Target != "":
		if err := c.group(in.Target); err != nil {
			return nil, err
		}
		return nil, c.Gallery.MoveFiles(ctx, in.GroupID, in.Target, in.IDs)
	case len(in.Add)+len(in.Remove) > 0:
		_, err := c.Gallery.BatchTags(ctx, in.IDs, in.Add, in.Remove)
		return nil, err
	case in.Note != nil:
		notes := map[string]string{}
		for _, id := range in.IDs {
			notes[id] = *in.Note
		}
		_, err := c.Gallery.BatchNotes(ctx, notes)
		return nil, err
	case in.Color != nil:
		if *in.Color != "" {
			if err := c.requireColor(ctx, *in.Color, in.GroupID); err != nil {
				return nil, err
			}
		}
		colors := map[string]*string{}
		for _, id := range in.IDs {
			if *in.Color == "" {
				colors[id] = nil
			} else {
				colors[id] = in.Color
			}
		}
		return nil, c.Gallery.Arrange(ctx, in.GroupID, nil, colors)
	case in.Position != nil:
		return nil, c.Gallery.PositionFiles(ctx, in.GroupID, in.IDs, *in.Position)
	default:
		var created *time.Time
		if in.Created != nil {
			t, err := time.Parse(time.RFC3339Nano, *in.Created)
			if err != nil {
				return nil, invalid("createdAt")
			}
			created = &t
		}
		return nil, c.Gallery.SetFileMetadata(ctx, in.GroupID, in.IDs, created, (*gallery.ComfyDetail)(in.Comfy))
	}
}
