package app

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/tiff"

	"prism/internal/gallery"
	"prism/internal/media"
)

func TestSnapshotArchiveRoundTripHTTP(t *testing.T) {
	c := newGalleryClient(t)
	const api = "/api/snapshots"
	var group, other gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "watercolors"}, 200, &group)
	c.request("POST", "/api/groups", map[string]string{"name": "unsaved"}, 200, &other)
	var original bytes.Buffer
	src := image.NewNRGBA64(image.Rect(0, 0, 3, 1700))
	pixel := color.NRGBA64{R: 1234, G: 54321, B: 23456, A: 44271}
	src.SetNRGBA64(2, 1, pixel)
	if err := tiff.Encode(&original, src, nil); err != nil {
		t.Fatal(err)
	}
	c.upload(group.ID, []string{"画.tiff"}, [][]byte{original.Bytes()}, false)
	g := "/api/groups/" + group.ID
	var page struct {
		Files gallery.Table `json:"files"`
	}
	c.request("GET", g+"/page", nil, 200, &page)
	id := page.Files.Rows[0][0].(string)
	f := "/api/files/" + id
	c.request("PATCH", f, map[string]any{"note": "first", "userTags": []string{"blue"}}, 200, nil)
	var cfg gallery.ConfigList
	c.request("PUT", g+"/color-configs", map[string]any{
		"configs":        []gallery.ColorConfig{{ID: "draft", Name: "Hues", ColorGroups: []gallery.ColorGroup{{ID: "blue", Name: "Blue", Color: "#0000ff"}}}},
		"activeConfigId": "draft",
	}, 200, &cfg)
	color := cfg.IDs["blue"]
	c.request("PUT", g+"/arrangement", map[string]any{"order": []string{id}, "colors": map[string]string{id: color}}, 204, nil)
	c.request("PATCH", g, map[string]any{"covers": []string{id}}, 200, nil)
	c.request("PUT", g+"/view", map[string]string{"sort": "custom"}, 204, nil)
	start := func(client *galleryClient, url string, in any) map[string]any {
		t.Helper()
		var receipt transferReceipt
		client.request("POST", url, in, 200, &receipt)
		return waitTransfer(t, client, receipt, 0)
	}
	save := func(name string) string {
		t.Helper()
		return start(c, api, map[string]any{"name": name, "groupIds": []string{group.ID}})["id"].(string)
	}
	first := save("First")
	var overview struct {
		Head    string `json:"head"`
		Pending struct {
			Groups []struct {
				ID string `json:"id"`
			} `json:"groups"`
			Total int `json:"total"`
		} `json:"pending"`
	}
	c.request("GET", api, nil, 200, &overview)
	if overview.Head != first || len(overview.Pending.Groups) != 1 || overview.Pending.Groups[0].ID != other.ID {
		t.Fatalf("partial snapshot lost remaining changes: %+v", overview)
	}
	c.request("POST", api, map[string]any{"groupIds": []string{group.ID}}, 409, nil)
	c.request("PATCH", f, map[string]any{"note": "second", "userTags": []string{"red"}}, 200, nil)
	second := save("Second")
	verify := func(client *galleryClient, snapshot, note, tag string) {
		t.Helper()
		client.request("POST", api+"/"+snapshot+"/load", map[string]bool{}, 204, nil)
		var detail gallery.FileDetail
		client.request("GET", f, nil, 200, &detail)
		if detail.Note != note || len(detail.Tags) != 1 || detail.Tags[0].Key != tag || detail.Cover == nil || detail.Cover.Auto || detail.ColorGroup == nil || detail.ColorGroup.ID != color {
			t.Fatalf("restored file: %+v", detail)
		}
		var page struct {
			View map[string]string `json:"view"`
		}
		client.request("GET", g+"/page", nil, 200, &page)
		if page.View["sort"] != "custom" {
			t.Fatalf("restored page: %+v", page)
		}
		if got := client.request("GET", "/media/"+id+"/original", nil, 200, nil); !bytes.Equal(got, original.Bytes()) {
			t.Fatal("restored original differs")
		}
	}
	verify(c, first, "first", "blue")
	verify(c, second, "second", "red")
	dir := t.TempDir()
	input := map[string]any{"ids": []string{first, second}, "dir": dir}
	archive := start(c, api+"/export", input)["path"].(string)
	another := start(c, api+"/export", input)["path"].(string)
	if archive == another {
		t.Fatal("export overwrote a previous archive")
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range z.File {
		if e.Method != zip.Store {
			t.Fatal("archive member compressed", e.Name)
		}
	}
	z.Close()
	dest := newGalleryClient(t)
	importPath := map[string]string{"path": archive}
	var info struct {
		Snapshots []struct {
			Present bool `json:"present"`
		} `json:"snapshots"`
	}
	dest.request("POST", api+"/inspect", importPath, 200, &info)
	if len(info.Snapshots) != 2 || info.Snapshots[0].Present {
		t.Fatal(info)
	}
	if result := start(dest, api+"/import", importPath); result["added"] != float64(2) {
		t.Fatal(result)
	}
	dest.request("POST", api+"/inspect", importPath, 200, &info)
	if !info.Snapshots[0].Present {
		t.Fatal(info)
	}
	hash, err := media.ContentHash(bytes.NewReader(original.Bytes()), int64(original.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if got := dest.request("GET", "/media/h/"+hash+"/original", nil, 200, nil); !bytes.Equal(got, original.Bytes()) {
		t.Fatal("historical original differs")
	}
	display := dest.request("GET", "/media/h/"+hash+"/display", nil, 200, nil)
	rendered, err := png.Decode(bytes.NewReader(display))
	if err != nil {
		t.Fatal(err)
	}
	if rendered.Bounds() != src.Bounds() || rendered.At(2, 1) != pixel {
		t.Fatalf("historical TIFF display lost pixels: %v, %v", rendered.Bounds(), rendered.At(2, 1))
	}
	dest.request("GET", "/media/h/"+hash+"/low", nil, 200, nil)
	verify(dest, first, "first", "blue")
	verify(dest, second, "second", "red")
	dest.request("DELETE", api+"/"+second, nil, 409, nil)
	dest.request("DELETE", api+"/"+first, nil, 200, nil)
	dest.request("POST", api+"/"+first+"/restore", nil, 204, nil)
	dest.request("DELETE", api+"/"+first, nil, 200, nil)
	if result := start(dest, api+"/import", importPath); result["added"] != float64(1) || result["skipped"] != float64(1) {
		t.Fatal(result)
	}
	dest.request("DELETE", api+"/"+first, nil, 200, nil)
	var cleared struct {
		Cleared bool `json:"cleared"`
	}
	dest.request("DELETE", api+"/"+second+"?preserveHistory=true", nil, 409, nil)
	dest.request("DELETE", api+"/"+second, nil, 200, &cleared)
	if !cleared.Cleared {
		t.Fatal("last deletion did not clear history")
	}
	if _, err := os.Stat(filepath.Join(dest.app.session.Path, "history")); !os.IsNotExist(err) {
		t.Fatal("history remains", err)
	}
}
