package app

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"path/filepath"
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/search"
)

func workflowPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	end := append([]byte(nil), b.Bytes()[b.Len()-12:]...)
	b.Truncate(b.Len() - 12)
	data := []byte("tEXtprompt\x00" + `{"1":{"class_type":"KSampler","inputs":{"positive":["2",0]}},"2":{"class_type":"CLIPTextEncode","inputs":{"text":"moonlit garden"}}}`)
	b.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data)-4)))
	b.Write(data)
	b.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(data)))
	b.Write(end)
	return b.Bytes()
}

func TestUploadIndexAndRebuildThroughHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var group gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Garden"}, 200, &group)
	c.request("PATCH", "/api/settings", []byte(`{"indexing":{"upload":{"on":false},"auto":{"on":false}}}`), 200, nil)
	content := workflowPNG(t)
	c.upload(group.ID, []string{"moon.png"}, [][]byte{content}, false)
	var ids []string
	c.request("GET", "/api/index/waiting?group="+group.ID, nil, 200, &ids)
	if len(ids) != 1 {
		t.Fatal(ids)
	}
	file := "/api/files/" + ids[0]
	var f gallery.FileDetail
	c.request("GET", file, nil, 200, &f)
	if f.Width != 3 || f.Comfy != nil {
		t.Fatal(f)
	}
	c.request("GET", "/api/index/files?show=needed&kind=metadata&state=missing&q=moon", nil, 200, nil)
	var needs map[string]int
	c.request("POST", "/api/index/needs", map[string]any{"ids": ids}, 200, &needs)
	if needs["metadata"] != 1 || needs["embedding"] != 0 {
		t.Fatal(needs)
	}
	for _, k := range []string{"tagging", "embedding"} {
		c.request("POST", "/api/files/reindex", map[string]any{"ids": ids, "kinds": []string{k}}, 409, nil)
	}
	var run indexing.Started
	c.request("POST", "/api/index/run", map[string]string{"groupId": group.ID}, 200, &run)
	if run.FileCount != 1 || run.TaskID == "" {
		t.Fatal(run)
	}
	var overview indexing.Overview
	for deadline := time.Now().Add(10 * time.Second); ; {
		c.request("GET", "/api/index", nil, 200, &overview)
		if overview.LastAt != nil && overview.Kinds["metadata"].Done == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(overview)
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.request("POST", "/api/index/run", map[string]string{}, 409, nil)
	var results search.Result
	c.request("POST", "/api/search", map[string]string{"text": "moonlit garden"}, 200, &results)
	if results.Total != 1 || results.Files[0].File.ID != ids[0] {
		t.Fatal(results)
	}

	// A byte-identical overwrite with upload indexing off retains the workflow
	// and its corresponding fresh record.
	c.request("PATCH", "/api/settings", map[string]string{"conflict": "overwrite"}, 200, nil)
	c.upload(group.ID, []string{"moon.png"}, [][]byte{content}, false)
	c.request("GET", file, nil, 200, &f)
	if f.Comfy == nil || f.Comfy.Positive == nil || *f.Comfy.Positive != "moonlit garden" {
		t.Fatal(f)
	}

	c.request("PATCH", "/api/settings", []byte(`{"indexing":{"upload":{"on":true,"kinds":["metadata"]}}}`), 200, nil)
	c.upload(group.ID, []string{"new.png"}, [][]byte{content}, false)
	original := c.app.session.Path
	c.request("PATCH", "/api/settings", map[string]string{"dbPath": filepath.Join(c.app.home, "empty")}, 200, nil)
	c.request("GET", "/api/index", nil, 200, &overview)
	if overview.Total != 0 || overview.LastAt != nil {
		t.Fatal(overview)
	}
	c.request("PATCH", "/api/settings", map[string]string{"dbPath": original}, 200, nil)
	c.request("GET", "/api/index", nil, 200, &overview)
	if overview.Total != 2 || overview.Waiting != 0 || overview.Kinds["metadata"].Done != 2 || overview.LastAt == nil {
		t.Fatal(overview)
	}
}
