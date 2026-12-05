// Package mcpserver exposes scoped gallery tools over stateless Streamable HTTP.
package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"prism/internal/access"
	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/ingest"
	"prism/internal/library"
	"prism/internal/media"
	"prism/internal/search"
	"prism/internal/tasks"
)

type Services struct {
	Session *library.Session
	Gallery *gallery.Service
	Ingest  *ingest.Service
	Index   *indexing.Service
	Media   *media.Service
	Search  *search.Service
	Tasks   *tasks.Scheduler
}

// Endpoint shares schemas and synchronizes group membership checks with moves
// across concurrent MCP requests. HTTP gallery operations cannot move files.
type Endpoint struct {
	schemas *mcp.SchemaCache
	moves   sync.RWMutex
	log     *slog.Logger
}

func New(log *slog.Logger) *Endpoint { return &Endpoint{schemas: mcp.NewSchemaCache(), log: log} }

type call struct {
	Services
	key      access.Key
	endpoint *Endpoint
	secret   string
	enabled  func() bool
}

// Serve pins the gallery through the request. Slow transport I/O stays outside the database gate.
func (e *Endpoint) Serve(w http.ResponseWriter, r *http.Request, services Services, key access.Key, secret, version string, enabled func() bool) {
	c := call{services, key, e, secret, enabled}
	allowed := []string{}
	for _, t := range toolPermissions {
		if key.Allows(t.perm) {
			allowed = append(allowed, t.name)
		}
	}
	// The instructions are part of Initialize, and describe this request's key.
	instructions := "Prism is a local gallery of images and videos. Files belong to groups. Color configurations organize each group's files into color groups. Accessible group IDs: " + strings.Join(key.Scope.GroupIDs, ", ") + ". Permitted tools: " + strings.Join(allowed, ", ") + ". Positions and offsets start at zero."
	options := &mcp.ServerOptions{SchemaCache: e.schemas, Instructions: instructions}
	server := mcp.NewServer(&mcp.Implementation{Name: "Prism", Version: version}, options)
	c.groups(server)
	c.files(server)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)

			if list, ok := result.(*mcp.ListToolsResult); ok {
				visible := make([]*mcp.Tool, 0, len(list.Tools))
				for _, tool := range list.Tools {
					if key.Allows(permission(tool.Name)) {
						visible = append(visible, tool)
					}
				}
				list.Tools = visible
			}
			return result, err
		}
	})
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true}).ServeHTTP(w, r)
}

var toolPermissions = []struct{ name, perm string }{
	{"list_groups", "group.query"}, {"get_group", "group.query"}, {"update_group", "group.edit"}, {"delete_group", "group.delete"},
	{"list_color_groups", "colorGroup.query"}, {"create_color_group", "colorGroup.create"}, {"update_color_group", "colorGroup.edit"}, {"delete_color_group", "colorGroup.delete"},
	{"list_files", "file.query"}, {"get_file", "file.query"}, {"view_file", "file.query"}, {"search", "file.query"}, {"add_files", "file.create"}, {"get_task", "file.create"}, {"update_files", "file.edit"}, {"delete_files", "file.delete"},
}

func permission(name string) string {
	for _, t := range toolPermissions {
		if t.name == name {
			return t.perm
		}
	}
	panic("unregistered MCP permission: " + name)
}

type problem struct{ code, detail string }

func (p problem) Error() string { return p.code + ": " + p.detail }
func (p problem) Code() string  { return p.code }

var forbidden = problem{"forbidden", "This key does not grant access to that operation or resource."}

func invalid(field string) error { return problem{"invalid", "Invalid " + field + "."} }

func register[I any](c *call, s *mcp.Server, name, description string, fn func(context.Context, I) (any, error)) {
	perm := permission(name)
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		if !c.key.Allows(perm) {
			return nil, nil, forbidden
		}
		if name == "update_files" {
			c.endpoint.moves.Lock()
			defer c.endpoint.moves.Unlock()
		} else {
			c.endpoint.moves.RLock()
			defer c.endpoint.moves.RUnlock()
		}
		unlock, err := c.Session.Shared(ctx)
		if err != nil {
			return nil, nil, problem{"busy", "Gallery is unavailable."}
		}
		defer unlock()
		if !c.enabled() {
			return nil, nil, forbidden
		}
		// Repeat authentication after parsing the request body. Snapshot restore,
		// key rotation or a grant edit may have occurred in the interim.
		current, err := access.Authenticate(ctx, c.Session.Store, c.secret)
		if err != nil || current.ID != c.key.ID || !slices.Equal(current.Scope.GroupIDs, c.key.Scope.GroupIDs) || !reflect.DeepEqual(current.Permissions, c.key.Permissions) {
			return nil, nil, forbidden
		}
		value, err := fn(ctx, in)
		if err != nil {
			var coded interface{ Code() string }
			switch {
			case errors.As(err, &coded):
				return nil, nil, fmt.Errorf("%s (%s)", err, coded.Code())
			case errors.Is(err, fs.ErrNotExist), errors.Is(err, sql.ErrNoRows):
				return nil, nil, problem{"notFound", "Resource not found."}
			default:
				c.endpoint.log.Error("MCP tool failed", "tool", name, "error", err)
				return nil, nil, problem{"internal", "Internal server error."}
			}
		}
		if image, ok := value.(*mcp.ImageContent); ok {
			return &mcp.CallToolResult{Content: []mcp.Content{image}}, nil, nil
		}
		if value == nil {
			value = map[string]bool{"ok": true}
		}
		return nil, value, nil
	})
}

type Page struct {
	Offset int `json:"offset,omitempty" jsonschema:"Zero-based number of entries to skip."`
	Limit  int `json:"limit,omitempty" jsonschema:"Page size. Default 100, maximum 500."`
}

func (p Page) bounds() (int, int, error) {
	if p.Offset < 0 || p.Offset > int(^uint(0)>>1)-500 || p.Limit < 0 || p.Limit > 500 {
		return 0, 0, invalid("pagination")
	}
	n := p.Limit
	if n == 0 {
		n = 100
	}
	return p.Offset, n, nil
}

type Group struct {
	GroupID string `json:"groupId"`
}
type File struct {
	FileID string `json:"fileId"`
}

func (c *call) group(id string) error {
	if !c.key.Contains(id) {
		return forbidden
	}
	return nil
}
func (c *call) fileGroup(ctx context.Context, id string) (string, error) {
	var group string
	err := c.Session.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT group_id FROM files WHERE id=?", id).Scan(&group)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", forbidden
	}
	if err != nil {
		return "", err
	}
	return group, c.group(group)
}
