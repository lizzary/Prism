package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"prism/internal/access"
	"prism/internal/gallery"
)

type mcpBearer struct {
	secret string
	base   http.RoundTripper
}

func (b mcpBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Authorization", "Bearer "+b.secret)
	return b.base.RoundTrip(req)
}

func TestScopedMCPClient(t *testing.T) {
	c := newGalleryClient(t)
	httpServer := httptest.NewServer(c.h)
	defer httpServer.Close()
	url := httpServer.URL + "/mcp"
	checkStatus := func(want int) {
		resp, err := httpServer.Client().Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("anonymous MCP status %d; want %d", resp.StatusCode, want)
		}
	}
	checkStatus(404)
	c.request("PUT", "/api/access/mcp", map[string]bool{"enabled": true}, 204, nil)
	checkStatus(401)
	var visible, private gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Visible"}, 200, &visible)
	c.request("POST", "/api/groups", map[string]string{"name": "Private"}, 200, &private)
	ids := map[*mcp.ClientSession]string{}
	connect := func(perms access.Permissions) *mcp.ClientSession {
		t.Helper()
		var issued access.Issued
		c.request("POST", "/api/mcp/keys", map[string]any{"name": "client", "scope": access.Scope{GroupIDs: []string{visible.ID}}, "permissions": perms}, 200, &issued)
		httpClient := http.Client{Transport: mcpBearer{issued.Secret, httpServer.Client().Transport}, Timeout: 10 * time.Second}
		client := mcp.NewClient(&mcp.Implementation{Name: "Prism-test", Version: "1"}, nil)
		session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &httpClient, MaxRetries: -1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		if init := session.InitializeResult(); !strings.Contains(init.Instructions, visible.ID) || strings.Contains(init.Instructions, private.ID) {
			t.Fatalf("unexpected initialization %+v", init)
		}
		ids[session] = issued.Key.ID
		return session
	}
	read := connect(access.Permissions{"group": {"query": true}, "file": {"query": true}})
	full := connect(access.Permissions{"group": {"query": true, "edit": true, "delete": true}, "file": {"query": true, "create": true, "edit": true, "delete": true}, "colorGroup": {"query": true, "create": true, "edit": true, "delete": true}})
	for session, want := range map[*mcp.ClientSession]int{read: 6, full: 16} {
		tools, err := session.ListTools(t.Context(), nil)
		if err != nil || len(tools.Tools) != want {
			t.Fatalf("listed %+v; want %d, err %v", tools, want, err)
		}
	}
	call := func(cs *mcp.ClientSession, name string, args map[string]any, denied bool) *mcp.CallToolResult {
		t.Helper()
		out, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.IsError != denied {
			t.Fatalf("%s: %+v", name, out.Content[0])
		}
		if denied && !strings.Contains(out.Content[0].(*mcp.TextContent).Text, "forbidden") {
			t.Fatalf("%s: %+v", name, out.Content[0])
		}
		return out
	}
	args := map[string]any{"groupId": visible.ID}
	groupList := call(read, "list_groups", map[string]any{}, false)
	if text := groupList.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, visible.ID) || strings.Contains(text, private.ID) {
		t.Fatalf("groups %s", text)
	}
	call(read, "update_group", map[string]any{"groupId": visible.ID, "name": "denied"}, true)
	call(full, "get_group", map[string]any{"groupId": private.ID}, true)
	call(full, "delete_group", map[string]any{"groupId": private.ID}, true)
	call(full, "list_files", map[string]any{"groupId": private.ID}, true)
	call(full, "update_group", map[string]any{"groupId": visible.ID, "name": "Allowed", "position": 0}, false)
	call(full, "get_group", args, false)
	path := filepath.Join(t.TempDir(), "small.png")
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 5, 3))); err != nil {
		t.Fatal(err)
	}
	// Embed the original workflow in a valid tEXt chunk before IEND.
	encoded := imageData.Bytes()
	withWorkflow := bytes.NewBuffer(slices.Clone(encoded[:len(encoded)-12]))
	chunk := []byte("tEXtworkflow\x00" + `{"nodes":[{"id":42}]}`)
	_ = binary.Write(withWorkflow, binary.BigEndian, uint32(len(chunk)-4))
	withWorkflow.Write(chunk)
	_ = binary.Write(withWorkflow, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	withWorkflow.Write(encoded[len(encoded)-12:])
	if err := os.WriteFile(path, withWorkflow.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	c.upload(private.ID, []string{"private.png"}, [][]byte{imageData.Bytes()}, false)
	secretFiles, _, err := c.app.resources.Gallery.BrowseFiles(t.Context(), private.ID, "", true, 0, 5)
	if err != nil || len(secretFiles) != 1 {
		t.Fatal(err, secretFiles)
	}
	secretID := secretFiles[0].ID
	job := call(full, "add_files", map[string]any{"groupId": visible.ID, "paths": []string{path}}, false).StructuredContent.(map[string]any)["taskId"]
	taskArgs := map[string]any{"taskId": job}
	other := connect(access.Permissions{"file": {"create": true}})
	call(other, "get_task", taskArgs, true)
	deadline := time.Now().Add(10 * time.Second)
	for {
		task := call(full, "get_task", taskArgs, false).StructuredContent.(map[string]any)
		if task["state"] == "done" {
			break
		}
		if task["state"] == "failed" || time.Now().After(deadline) {
			t.Fatal(task)
		}
		time.Sleep(10 * time.Millisecond)
	}
	result := call(read, "list_files", args, false).StructuredContent
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Files []gallery.FileRef }
	if err := json.Unmarshal(raw, &list, json.MatchCaseInsensitiveNames(true)); err != nil || len(list.Files) != 1 {
		t.Fatalf("%s %v", raw, err)
	}
	id := list.Files[0].ID
	for _, tool := range []string{"get_file", "view_file"} {
		call(read, tool, map[string]any{"fileId": secretID}, true)
	}
	for _, tool := range []string{"update_files", "delete_files"} {
		call(full, tool, map[string]any{"groupId": visible.ID, "fileIds": []string{id, secretID}}, true)
	}
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "targetGroupId": private.ID}, true)
	detail := call(read, "get_file", map[string]any{"fileId": id, "workflow": true}, false).Content[0].(*mcp.TextContent).Text
	if !strings.Contains(detail, `"nodes":[{"id":42}]`) || !strings.Contains(detail, `"metadata":`) {
		t.Fatal(detail)
	}
	preview := call(read, "view_file", map[string]any{"fileId": id}, false).Content[0].(*mcp.ImageContent)
	if !slices.Contains([]string{"image/jpeg", "image/png"}, preview.MIMEType) || len(preview.Data) == 0 {
		t.Fatalf("bad preview %+v", preview)
	}
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "addTags": []string{"sunset"}}, false)
	if _, err := c.app.resources.Gallery.BatchTags(t.Context(), []string{secretID}, []string{"sunset"}, nil); err != nil {
		t.Fatal(err)
	}
	searchResult := call(read, "search", map[string]any{"text": "sunset", "domains": map[string]bool{"tags": true}}, false)
	if text := searchResult.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, id) || strings.Contains(text, secretID) || !strings.Contains(text, `"total":1`) {
		t.Fatalf("search %s", text)
	}
	emptyPage := call(read, "search", map[string]any{"text": "sunset", "offset": 2, "limit": 1}, false).Content[0].(*mcp.TextContent).Text
	if !strings.Contains(emptyPage, `"total":1`) || strings.Contains(emptyPage, id) {
		t.Fatalf("empty scoped result %s", emptyPage)
	}
	colorID := call(full, "create_color_group", map[string]any{"groupId": visible.ID, "configName": "Palette", "name": "Red", "color": "#ff0000", "fileIds": []string{id}}, false).StructuredContent.(map[string]any)["id"]
	colorArgs := map[string]any{"groupId": visible.ID, "colorGroupId": colorID}
	// Exercise the permission guard of every tool with valid input.
	batch := map[string]any{"groupId": visible.ID, "fileIds": []string{id}}
	create := map[string]any{"groupId": visible.ID, "configName": "X", "name": "X", "color": "#aaaaaa"}
	for tool, input := range map[string]map[string]any{"list_groups": {}, "get_group": args, "list_files": args, "get_file": {"fileId": id}, "view_file": {"fileId": id}, "search": {"text": "sunset"}} {
		call(other, tool, input, true)
	}
	for tool, input := range map[string]map[string]any{"update_group": args, "delete_group": args, "list_color_groups": args, "create_color_group": create, "update_color_group": colorArgs, "delete_color_group": colorArgs, "add_files": {"groupId": visible.ID, "paths": []string{path}}, "get_task": taskArgs, "update_files": batch, "delete_files": batch} {
		call(read, tool, input, true)
	}
	call(full, "update_group", map[string]any{"groupId": private.ID, "name": "denied"}, true)
	call(full, "list_color_groups", map[string]any{"groupId": private.ID}, true)
	call(full, "create_color_group", map[string]any{"groupId": private.ID, "configName": "Denied", "name": "Denied", "color": "#112233"}, true)
	privateColor, err := c.app.resources.Gallery.CreateGroupColor(t.Context(), private.ID, "", "Hidden colors", gallery.NewColor{Name: "Hidden", Color: "#000000"})
	if err != nil {
		t.Fatal(err)
	}
	hiddenConfigs, err := c.app.resources.Gallery.ColorConfigs(t.Context(), private.ID)
	if err != nil {
		t.Fatal(err)
	}
	call(full, "create_color_group", map[string]any{"groupId": visible.ID, "configId": hiddenConfigs.Configs[0].ID, "name": "Denied", "color": "#110000"}, true)
	call(full, "list_files", map[string]any{"groupId": visible.ID, "colorGroupId": privateColor.ID}, true)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "colorGroupId": privateColor.ID}, true)
	for _, tool := range []string{"update_color_group", "delete_color_group"} {
		call(full, tool, map[string]any{"groupId": visible.ID, "colorGroupId": privateColor.ID}, true)
	}
	call(full, "search", map[string]any{"image": secretID, "domains": map[string]any{"similar": true}}, true)
	call(full, "search", map[string]any{"text": "X", "domains": map[string]any{"colorGroups": []string{privateColor.ID}}}, true)
	call(full, "add_files", map[string]any{"groupId": private.ID, "paths": []string{path}}, true)
	call(full, "add_files", map[string]any{"groupId": visible.ID, "paths": []string{filepath.Join(c.app.session.Path, "library", "groups", private.ID, "files")}}, true)
	scopedColor := connect(access.Permissions{"colorGroup": {"create": true}})
	call(scopedColor, "create_color_group", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "name": "Denied", "color": "#123456"}, true)
	// A key which still owns a retained task may lose its target group.
	keyURL := "/api/mcp/keys/" + ids[full]
	changeScope := func(groups ...string) {
		c.request("PATCH", keyURL, map[string]any{"scope": access.Scope{GroupIDs: groups}}, 200, nil)
	}
	changeScope(private.ID)
	call(full, "get_task", taskArgs, true)
	changeScope(visible.ID)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "position": 0}, false)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "note": "note"}, false)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "colorGroupId": ""}, false)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "createdAt": "2024-12-04T10:00:00Z", "comfy": map[string]string{"positive": "sunset"}}, false)
	changeScope(visible.ID, private.ID)
	call(full, "update_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}, "targetGroupId": private.ID}, false)
	call(read, "get_file", map[string]any{"fileId": id}, true)
	call(full, "update_files", map[string]any{"groupId": private.ID, "fileIds": []string{id}, "targetGroupId": visible.ID}, false)
	changeScope(visible.ID)

	call(full, "list_color_groups", args, false)
	call(full, "update_color_group", map[string]any{"groupId": visible.ID, "colorGroupId": colorID, "position": 0, "name": "Rose"}, false)
	call(full, "delete_color_group", colorArgs, false)
	call(full, "delete_files", map[string]any{"groupId": visible.ID, "fileIds": []string{id}}, false)
	call(full, "delete_group", args, false)
	c.request("PUT", "/api/access/mcp", map[string]bool{"enabled": false}, 204, nil)
	checkStatus(404)
}

type mcpSlowBody struct {
	io.Reader
	entered chan struct{}
	once    sync.Once
}

func (b *mcpSlowBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered) })
	return b.Reader.Read(p)
}

func TestSlowMCPBodyAllowsSnapshot(t *testing.T) {
	c := newGalleryClient(t)
	var g gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Slow client"}, 200, &g)
	c.request("PUT", "/api/access/mcp", map[string]bool{"enabled": true}, 204, nil)
	var issued access.Issued
	c.request("POST", "/api/mcp/keys", map[string]any{"name": "reader", "scope": access.Scope{GroupIDs: []string{g.ID}}, "permissions": access.Permissions{"group": {"query": true}}}, 200, &issued)
	reader, writer := io.Pipe()
	body := &mcpSlowBody{Reader: reader, entered: make(chan struct{})}
	req := httptest.NewRequest("POST", "http://localhost/mcp", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+issued.Secret)
	done := make(chan struct{})
	go func() { defer close(done); c.h.ServeHTTP(httptest.NewRecorder(), req) }()
	defer func() { writer.Close(); <-done }()
	select {
	case <-body.entered:
	case <-done:
		t.Fatal("request stopped before reading")
	case <-time.After(5 * time.Second):
		t.Fatal("request body was not read")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	unlock, err := c.app.session.Exclusive(ctx)
	if err != nil {
		t.Fatalf("slow MCP client held the gallery gate: %v", err)
	}
	unlock()
}
