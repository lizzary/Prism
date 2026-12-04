package app

import (
	"encoding/json/jsontext"
	"testing"

	"prism/internal/gallery"
)

// Exercise the empty-gallery responses as well as the editor's partial
// updates, optional nulls, and stale group IDs sent by a second browser.
func TestGalleryEditorHTTP(t *testing.T) {
	c := newGalleryClient(t)
	c.request("POST", "/api/groups", map[string]string{"name": " "}, 400, nil)
	var first, second gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "One"}, 200, &first)
	c.request("POST", "/api/groups", map[string]string{"name": "Two"}, 200, &second)
	c.request("PUT", "/api/groups/order", map[string]any{"ids": []string{"stale", first.ID}}, 204, nil)
	var brief []gallery.GroupLabel
	c.request("GET", "/api/groups", nil, 200, &brief)
	if len(brief) != 2 || brief[0].ID != first.ID {
		t.Fatal(brief)
	}
	path := "/api/groups/" + first.ID
	c.request("PATCH", path, map[string]any{"name": "Revised", "covers": nil}, 200, &first)
	if first.Name != "Revised" || !first.CoverAuto || len(first.Covers) != 0 {
		t.Fatal(first)
	}
	pref := map[string]string{"sort": "resolution", "dir": "asc"}
	for _, route := range []string{path + "/view", path + "/board", "/api/home/view"} {
		c.request("PUT", route, pref, 204, nil)
		c.request("PUT", route, []byte("[]"), 400, nil)
	}
	var page struct {
		View  map[string]string `json:"view"`
		Board map[string]string `json:"board"`
	}
	c.request("GET", path+"/page", nil, 200, &page)
	if page.View["dir"] != "asc" || page.Board["sort"] != "resolution" {
		t.Fatal(page)
	}
	c.request("GET", path+"/page?since=-1", nil, 400, nil)
	c.request("GET", path+"/pictures?limit=0", nil, 400, nil)
	var pics struct {
		Files []gallery.FileRef `json:"files"`
		Next  *int              `json:"nextCursor"`
	}
	c.request("GET", path+"/pictures?limit=2", nil, 200, &pics)
	if len(pics.Files) != 0 || pics.Next != nil {
		t.Fatal(pics)
	}
	var random jsontext.Value
	c.request("GET", "/api/random", nil, 200, &random)
	if random.Kind() != 'n' {
		t.Fatal(string(random))
	}
	c.request("GET", "/api/random/sample?n=-1", nil, 400, nil)
	c.request("GET", "/api/random/sample?n=3", nil, 200, nil)
	var cfg gallery.ConfigList
	c.request("PUT", path+"/color-configs", map[string]any{"configs": []gallery.ColorConfig{{ID: "draft", Name: "set", ColorGroups: []gallery.ColorGroup{}}}, "activeConfigId": "draft"}, 200, &cfg)
	if cfg.Active == nil || len(cfg.Configs) != 1 {
		t.Fatal(cfg)
	}
	configPath := "/api/color-configs/" + *cfg.Active
	var red, blue gallery.ColorGroup
	c.request("POST", configPath+"/color-groups", map[string]string{"name": "Red", "color": "#FF0000"}, 200, &red)
	c.request("POST", configPath+"/color-groups", map[string]any{"name": "Blue", "color": "#0000ff", "index": 0}, 200, &blue)
	c.request("PUT", configPath+"/order", map[string]any{"colorGroupIds": []string{red.ID, red.ID}}, 400, nil)
	c.request("PUT", configPath+"/order", map[string]any{"colorGroupIds": []string{red.ID, blue.ID}}, 204, nil)
	c.request("PATCH", "/api/color-groups/"+red.ID, map[string]string{"color": "white"}, 400, nil)
	c.request("PATCH", "/api/color-groups/"+red.ID, map[string]string{"name": "Warm"}, 204, nil)
	c.request("GET", path+"/color-configs", nil, 200, &cfg)
	colors := cfg.Configs[0].ColorGroups
	if len(colors) != 2 || colors[0].Name != "Warm" || colors[0].Color != "#ff0000" {
		t.Fatal(colors)
	}
	var groups []map[string]any
	c.request("GET", "/api/color-groups", nil, 200, &groups)
	if len(groups) != 2 {
		t.Fatal(groups)
	}
	c.request("PUT", path+"/active-config", map[string]any{"configId": "unknown"}, 400, nil)
	c.request("PUT", path+"/active-config", map[string]any{"configId": nil}, 204, nil)
	var undo gallery.NewColor
	c.request("DELETE", "/api/color-groups/"+blue.ID, nil, 200, &undo)
	if undo.Index == nil || *undo.Index != 1 {
		t.Fatal(undo)
	}
	c.request("DELETE", "/api/color-groups/"+blue.ID, nil, 404, nil)
	c.request("GET", "/api/groups/missing/pictures", nil, 404, nil)
	c.request("GET", "/api/groups/missing/page", nil, 404, nil)
}
