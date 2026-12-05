package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"net/url"
	"testing"

	"prism/internal/gallery"
	"prism/internal/search"
)

func TestStageThreeSearchHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var caps map[string]struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	}
	c.request("GET", "/api/search/capabilities", nil, 200, &caps)
	for _, d := range []string{"semantic", "similar"} {
		if caps[d].Available || caps[d].Reason != "noModel" {
			t.Fatalf("%s = %+v", d, caps[d])
		}
	}
	var group gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Star Sky"}, 200, &group)
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	c.upload(group.ID, []string{"Star Sky.png"}, [][]byte{img.Bytes()}, false)
	var board search.Board
	c.request("GET", "/api/groups/"+group.ID+"/find?q=star_sky.png", nil, 200, &board)
	if len(board.Files) != 1 || len(board.Files[0].Matched) != 1 || board.Files[0].Matched[0] != "name" {
		t.Fatal(board)
	}
	id := board.Files[0].ID
	c.request("PATCH", "/api/files/"+id, map[string]any{"userTags": []string{"流星／星空"}}, 200, nil)
	var result search.Result
	c.request("POST", "/api/search", map[string]string{"text": "流星/星空"}, 200, &result)
	if result.Total != 1 || result.Files[0].File.ID != id || result.Files[0].Tag.Label != "流星／星空" {
		t.Fatal(result)
	}
	var index search.Index
	c.request("GET", "/api/tags", nil, 200, &index)
	if index.Files != 1 || len(index.Tags) != 1 || index.Tags[0].Key != "流星/星空" {
		t.Fatal(index)
	}
	var samples []search.Sample
	path := "/api/tags/" + url.PathEscape(index.Tags[0].Key) + "/samples"
	c.request("GET", path, nil, 200, &samples)
	if len(samples) != 1 || samples[0].File.ID != id {
		t.Fatal(samples)
	}
	c.request("GET", path+"?n=-1", nil, 400, nil)
	c.request("GET", "/api/groups/missing/find?q=query", nil, 404, nil)
	c.request("POST", "/api/search", map[string]any{"domains": map[string]any{"misspelled": true}}, 400, nil)
	ids := map[string]any{"ids": []string{id}}
	c.request("POST", "/api/files/delete", ids, 200, nil)
	c.request("POST", "/api/search", map[string]string{"text": "流星/星空"}, 200, &result)
	if result.Total != 0 || len(result.Files) != 0 {
		t.Fatal(result)
	}
	c.request("POST", "/api/files/restore", ids, 200, nil)
	c.request("POST", "/api/search", map[string]string{"text": "流星/星空"}, 200, &result)
	if result.Total != 1 || result.Files[0].File.ID != id {
		t.Fatal(result)
	}
}

func TestQueryImageHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 23, 9))); err != nil {
		t.Fatal(err)
	}
	var pic search.Picture
	c.request("POST", "/api/search/images?name=cat.png", raw.Bytes(), 200, &pic)
	if pic.Name != "cat.png" || pic.Preview != "/api/search/images/"+pic.Token {
		t.Fatal(pic)
	}
	preview := c.request("GET", pic.Preview, nil, 200, nil)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(preview))
	if err != nil || cfg.Width != 23 || cfg.Height != 9 {
		t.Fatal(cfg, err)
	}
	c.request("GET", "/api/search/images/q_missing", nil, 404, nil)
	c.request("POST", "/api/search/images", []byte("plain text"), 415, nil)
}
