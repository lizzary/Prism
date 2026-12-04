package app

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"image"
	"image/png"
	"io"
	"mime"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/settings"
)

type transferReceipt struct {
	TaskID string `json:"taskId"`
	Files  int    `json:"files"`
}

func waitTransfer(t *testing.T, c *galleryClient, receipt transferReceipt, files int) map[string]any {
	t.Helper()
	if receipt.Files != files || receipt.TaskID == "" {
		t.Fatalf("unexpected transfer receipt: %+v", receipt)
	}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		var list []struct {
			ID     string         `json:"id"`
			State  string         `json:"state"`
			Result map[string]any `json:"result"`
			Error  any            `json:"error"`
		}
		c.request("GET", "/api/tasks", nil, 200, &list)
		for _, job := range list {
			if job.ID == receipt.TaskID {
				switch job.State {
				case "done":
					return job.Result
				case "failed", "canceled":
					t.Fatalf("transfer %s: %s %v", job.ID, job.State, job.Error)
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("transfer did not finish")
	return nil
}

func TestExportAndDownloadHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var group gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "春"}, 200, &group)
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	c.upload(group.ID, []string{"甲.png", "乙.png"}, [][]byte{img.Bytes(), img.Bytes()}, false)
	var page struct {
		Files gallery.Table `json:"files"`
	}
	c.request("GET", "/api/groups/"+group.ID+"/page", nil, 200, &page)
	ids := []string{page.Files.Rows[0][0].(string), page.Files.Rows[1][0].(string)}
	dir := t.TempDir()
	template := []settings.Segment{
		{Type: "key", Kind: "agg", ID: "group.name"},
		{Type: "text", Text: "/图"},
	}
	config := map[string]any{
		"groupIds": []string{group.ID}, "outputDir": dir, "dates": map[string]string{"mode": "all"},
		"fileTypes": []string{"PNG"}, "template": template,
	}
	c.request("GET", "/api/export/options?scope=group&groups="+group.ID, nil, 200, nil)
	c.request("GET", "/api/export/keys", nil, 200, nil)
	last := "/api/export/last/" + group.ID
	if data := c.request("GET", last, nil, 200, nil); string(data) != "null" {
		t.Fatalf("new group's last export config: %s", data)
	}
	c.request("PUT", last, config, 204, nil)
	var saved map[string]any
	c.request("GET", last, nil, 200, &saved)
	if saved["outputDir"] != dir {
		t.Fatal(saved)
	}
	var preview struct {
		Files int `json:"files"`
		Root  struct {
			Dirs []struct {
				Name  string `json:"name"`
				Files []struct {
					Name string `json:"name"`
				} `json:"files"`
			} `json:"dirs"`
		} `json:"root"`
	}
	request := map[string]any{"config": config}
	c.request("POST", "/api/export/preview", request, 200, &preview)
	if preview.Files != 2 || len(preview.Root.Dirs) != 1 || preview.Root.Dirs[0].Name != "春" || len(preview.Root.Dirs[0].Files) != 2 {
		t.Fatal(preview)
	}
	var receipt transferReceipt
	c.request("POST", "/api/export", request, 200, &receipt)
	result := waitTransfer(t, c, receipt, 2)
	if result["files"] != float64(2) {
		t.Fatal(result)
	}
	for _, sample := range preview.Root.Dirs[0].Files {
		content, err := os.ReadFile(filepath.Join(dir, "春", sample.Name))
		if err != nil || !bytes.Equal(content, img.Bytes()) {
			t.Fatalf("%s: %v", sample.Name, err)
		}
	}

	name := []settings.Segment{{Type: "text", Text: "下载"}}
	c.request("PATCH", "/api/settings", map[string]any{"downloadName": name}, 200, nil)
	c.request("POST", "/api/export/name-preview", map[string]any{"template": name}, 200, nil)
	var one struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	c.request("POST", "/api/downloads", map[string]any{"ids": ids[:1]}, 200, &one)
	if one.Name != "下载.png" {
		t.Fatal(one)
	}
	req := httptest.NewRequest("GET", "http://localhost"+one.URL, nil)
	req.Header.Set("Range", "bytes=0-7")
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	disposition, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || w.Code != 206 || disposition != "attachment" || params["filename"] != one.Name || !bytes.Equal(w.Body.Bytes(), img.Bytes()[:8]) {
		t.Fatalf("download: %d %v %v", w.Code, params, err)
	}
	// A queued browser retry must use the same timestamp as the receipt.
	c.request("PATCH", "/api/settings", map[string]any{"downloadName": []settings.Segment{{Type: "key", Kind: "data", ID: "export.time"}}}, 200, nil)
	c.request("POST", "/api/downloads", map[string]any{"ids": ids[:1]}, 200, &one)
	req = httptest.NewRequest("GET", "http://localhost"+one.URL, nil)
	at, err := time.Parse(time.RFC3339, req.URL.Query().Get("at"))
	if err != nil || one.Name != at.Local().Format("2006-01-02_15-04-05")+".png" {
		t.Fatalf("timestamped receipt: %+v", one)
	}
	req.URL.RawQuery = "at=2000-01-01T00%3A00%3A00Z"
	w = httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	_, params, err = mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || params["filename"] != time.Unix(946684800, 0).Local().Format("2006-01-02_15-04-05")+".png" {
		t.Fatalf("timestamped attachment: %v %v", params, err)
	}
	c.request("PATCH", "/api/settings", map[string]any{"downloadName": name}, 200, nil)
	c.request("POST", "/api/downloads", map[string]any{"ids": ids}, 200, &receipt)
	result = waitTransfer(t, c, receipt, 2)
	download := "/api/downloads/" + receipt.TaskID
	if result["url"] != download {
		t.Fatal(result)
	}
	data := c.request("GET", download, nil, 200, nil)
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || f.Method != zip.Store || !bytes.Equal(content, img.Bytes()) {
			t.Fatal(f.Name, err)
		}
	}
	if !reflect.DeepEqual(names, []string{"下载.png", "下载(1).png"}) {
		t.Fatal(names)
	}
	c.request("GET", download, nil, 200, nil)
	c.request("PATCH", "/api/settings", map[string]string{"dbPath": t.TempDir()}, 200, nil)
	c.request("GET", download, nil, 404, nil)
}

func TestInvalidExportTemplatesHTTP(t *testing.T) {
	c := newGalleryClient(t)
	bad := []settings.Segment{{Type: "text", Text: ".."}}
	for _, test := range []struct {
		method, path, key string
	}{
		{"PATCH", "/api/settings", "downloadName"},
		{"POST", "/api/export/name-preview", "template"},
		{"PUT", "/api/export/last/home", "template"},
	} {
		var response struct {
			Error struct {
				Code     string   `json:"code"`
				Problems []string `json:"problems"`
			} `json:"error"`
		}
		data := c.request(test.method, test.path, map[string]any{test.key: bad}, 400, nil)
		if err := json.Unmarshal(data, &response); err != nil || response.Error.Code != "invalid" || !reflect.DeepEqual(response.Error.Problems, []string{"dotSegment"}) {
			t.Fatalf("%s: %s", test.path, data)
		}
	}
}
