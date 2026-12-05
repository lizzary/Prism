package app

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"prism/internal/config"
	"prism/internal/gallery"
	"prism/internal/httpapi"
	"prism/internal/ingest"
	"prism/internal/media"
	"prism/internal/tasks"
)

type galleryClient struct {
	t   *testing.T
	app *application
	h   http.Handler
}

func newGalleryClient(t *testing.T) *galleryClient {
	return galleryClientWithParallelism(t, 1)
}

func galleryClientWithParallelism(t *testing.T, workers int) *galleryClient {
	a := newApp(t.Context(), t.TempDir(), "test", func() {})
	a.cfg = config.Default(a.home)
	a.cfg.Performance.Parallelism = workers
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.scheduler = tasks.New(workers, a.bus, a.logger)
	a.initModels()
	t.Cleanup(a.models.Close)
	if err := a.attach(t.Context(), a.cfg.Library.Path, nil); err != nil {
		t.Fatal(err)
	}
	frontend := httpapi.OpenFrontend(a.home)
	t.Cleanup(func() {
		if err := a.closeGallery(context.Background()); err != nil {
			t.Error(err)
		}
		_ = frontend.Close()
	})
	return &galleryClient{t, a, httpapi.New(a, a.bus, a.scheduler, frontend, false, a.logger, make(chan struct{}))}
}
func (c galleryClient) request(method, url string, input any, status int, out any) []byte {
	c.t.Helper()
	var data []byte
	var err error
	switch v := input.(type) {
	case []byte:
		data = v
	case nil:
	default:
		data, err = json.Marshal(v)
	}
	if err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequest(method, "http://localhost"+url, bytes.NewReader(data))
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	if w.Code != status {
		c.t.Fatalf("%s %s got %d, want %d: %s", method, url, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			c.t.Fatal(err)
		}
	}
	return w.Body.Bytes()
}
func (c galleryClient) upload(group string, names []string, contents [][]byte, retry bool) ingest.Result {
	c.t.Helper()
	var files []ingest.Entry
	for i, name := range names {
		files = append(files, ingest.Entry{Name: name, Size: int64(len(contents[i])), ModifiedAt: time.Unix(12345, 0).UTC()})
	}
	var m ingest.Manifest
	c.request("POST", "/api/groups/"+group+"/uploads", map[string]any{"files": files}, 200, &m)
	for _, e := range m.Accepted {
		url := fmt.Sprintf("/api/uploads/%s/%d", m.TaskID, e.Slot)
		if retry && e.Index == 0 {
			c.request("PUT", url, contents[e.Index][:1], 400, nil)
		}
		c.request("PUT", url, contents[e.Index], 204, nil)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var list []struct {
			ID     string         `json:"id"`
			State  string         `json:"state"`
			Result jsontext.Value `json:"result"`
			Error  *tasks.Failure `json:"error"`
		}
		c.request("GET", "/api/tasks", nil, 200, &list)
		for _, job := range list {
			if job.ID != m.TaskID {
				continue
			}
			switch job.State {
			case "done":
				var result ingest.Result
				if err := json.Unmarshal(job.Result, &result); err != nil {
					c.t.Fatal(err)
				}
				return result
			case "failed", "canceled":
				c.t.Fatalf("upload %s: %+v", job.State, job.Error)
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.t.Fatal("upload did not finish")
	return ingest.Result{}
}

func TestStageTwoGalleryHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var g gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "绘画"}, 200, &g)
	group := "/api/groups/" + g.ID
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.White)
	var p, j, b bytes.Buffer
	if err := png.Encode(&p, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	result := c.upload(g.ID, []string{"a.png", "b.jpg", "c.gif", "notes.txt"}, [][]byte{p.Bytes(), j.Bytes(), b.Bytes(), nil}, true)
	if result.Added != 3 || result.Skipped != 1 {
		t.Fatal(result)
	}
	var page struct {
		Files   gallery.Table `json:"files"`
		Version int64         `json:"version"`
	}
	c.request("GET", group+"/page", nil, 200, &page)
	if len(page.Files.Rows) != 3 || page.Files.Columns[0] != "id" {
		t.Fatalf("unexpected page: %+v", page)
	}
	first := page.Files.Rows[0][0].(string)
	second := page.Files.Rows[1][0].(string)
	third := page.Files.Rows[2][0].(string)
	var unchanged map[string]any
	c.request("GET", fmt.Sprintf("%s/page?since=%d", group, page.Version), nil, 200, &unchanged)
	if len(unchanged) != 2 || unchanged["unchanged"] != true {
		t.Fatal(unchanged)
	}
	file := "/api/files/" + first
	var d gallery.FileDetail
	c.request("GET", file, nil, 200, &d)
	if d.Ext != "png" || d.Width != 4 || d.Height != 3 {
		t.Fatal(d)
	}
	c.request("PATCH", file, map[string]any{"note": "sample", "userTags": []string{"Bird"}}, 200, &d)
	if d.Note != "sample" || len(d.Tags) != 1 {
		t.Fatal(d)
	}
	var cfg gallery.ConfigList
	c.request("PUT", group+"/color-configs", map[string]any{
		"configs": []gallery.ColorConfig{{ID: "draft-config", Name: "季节", ColorGroups: []gallery.ColorGroup{{ID: "draft-color", Name: "春", Color: "#88ccaa"}}}}, "activeConfigId": "draft-config",
	}, 200, &cfg)
	cg := cfg.IDs["draft-color"]
	c.request("GET", group+"/color-configs", nil, 200, nil)
	c.request("PUT", group+"/active-config", map[string]string{"configId": *cfg.Active}, 204, nil)
	configPath := "/api/color-configs/" + *cfg.Active
	var extra gallery.ColorGroup
	c.request("POST", configPath+"/color-groups", map[string]any{"name": "冬", "color": "#ddeeff", "fileIds": []string{second}}, 200, &extra)
	c.request("PATCH", "/api/color-groups/"+extra.ID, map[string]string{"name": "雪"}, 204, nil)
	c.request("PUT", configPath+"/order", map[string]any{"colorGroupIds": []string{extra.ID, cg}}, 204, nil)
	c.request("GET", "/api/color-groups", nil, 200, nil)
	var undo gallery.NewColor
	c.request("DELETE", "/api/color-groups/"+extra.ID, nil, 200, &undo)
	if undo.Name != "雪" || len(undo.FileIDs) != 1 || undo.FileIDs[0] != second {
		t.Fatal(undo)
	}
	c.request("GET", "/api/groups", nil, 200, nil)
	c.request("PUT", "/api/groups/order", map[string]any{"ids": []string{g.ID}}, 204, nil)
	c.request("GET", group+"/pictures?limit=2", nil, 200, nil)
	c.request("GET", "/api/random?exclude="+first, nil, 200, nil)
	c.request("GET", "/api/random/sample?n=2", nil, 200, nil)
	for _, path := range []string{"/api/home/view", group + "/board", group + "/view"} {
		c.request("PUT", path, map[string]string{"sort": "custom", "dir": "desc"}, 204, nil)
	}
	c.request("POST", "/api/files/tags", map[string]any{"ids": []string{second, third}, "add": []string{"Winter"}}, 200, nil)
	c.request("PUT", "/api/files/notes", map[string]string{second: "second", third: "third"}, 200, nil)
	var summary gallery.FileSummary
	c.request("POST", "/api/files/summary", map[string]any{"ids": []string{second, third}}, 200, &summary)
	if len(summary.Tags) != 1 || summary.Tags[0].Count != 2 || summary.Notes.Distinct != 2 {
		t.Fatal(summary)
	}
	c.request("PUT", group+"/arrangement", map[string]any{"order": []string{third, first, second}, "colors": map[string]string{first: cg}}, 204, nil)
	c.request("PATCH", group, map[string]any{"covers": []string{first}}, 200, &g)
	c.request("GET", file, nil, 200, &d)
	if d.ColorGroup == nil || d.ColorGroup.ID != cg || d.Cover == nil || d.Cover.Auto {
		t.Fatal(d)
	}
	c.request("POST", file+"/viewed", nil, 204, nil)
	c.request("GET", "/api/home", nil, 200, nil)
	// All three name conflict policies, including preservation of identity and edits.
	c.request("PATCH", "/api/settings", map[string]string{"conflict": "skip"}, 200, nil)
	if r := c.upload(g.ID, []string{"a.png"}, [][]byte{p.Bytes()}, false); r.Skipped != 1 || r.Added != 0 {
		t.Fatal(r)
	}
	c.request("PATCH", "/api/settings", map[string]string{"conflict": "keep"}, 200, nil)
	if r := c.upload(g.ID, []string{"a.png"}, [][]byte{p.Bytes()}, false); r.Added != 1 {
		t.Fatal(r)
	}
	c.request("PATCH", "/api/settings", map[string]string{"conflict": "overwrite"}, 200, nil)
	var replacement bytes.Buffer
	if err := png.Encode(&replacement, image.NewRGBA(image.Rect(0, 0, 7, 9))); err != nil {
		t.Fatal(err)
	}
	if r := c.upload(g.ID, []string{"a.png"}, [][]byte{replacement.Bytes()}, false); r.Added != 0 || r.Overwritten != 1 {
		t.Fatal(r)
	}
	c.request("GET", file, nil, 200, &d)
	if d.ID != first || d.Width != 7 || d.Note != "sample" || len(d.Tags) != 1 || d.ColorGroup == nil || d.Cover == nil {
		t.Fatal(d)
	}
	if got := c.request("GET", "/media/"+first+"/original?v="+d.V, nil, 200, nil); !bytes.Equal(got, replacement.Bytes()) {
		t.Fatal("wrong original")
	}
	for _, q := range []string{"high", "medium", "low"} {
		c.request("GET", "/media/"+first+"/"+q, nil, 200, nil)
	}
	hash, err := media.ContentHash(bytes.NewReader(replacement.Bytes()), int64(replacement.Len()))
	if err != nil {
		t.Fatal(err)
	}
	c.request("GET", "/media/h/"+hash+"/low", nil, 200, nil)
	// Simulate termination after DB commit and before final rename.
	base := filepath.Join(c.app.session.Path, "library", "groups", g.ID, "files")
	if err := c.app.closeGallery(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(base, "a.png"), filepath.Join(base, "a.png.prism-partial")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "orphan.jpg.prism-partial"), j.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.app.attach(t.Context(), c.app.cfg.Library.Path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "orphan.jpg.prism-partial")); !os.IsNotExist(err) {
		t.Fatalf("uncommitted partial: %v", err)
	}
	if got := c.request("GET", "/media/"+first+"/original", nil, 200, nil); !bytes.Equal(got, replacement.Bytes()) {
		t.Fatal("recovery did not finish rename")
	}
	ids := map[string][]string{"ids": {first}}
	c.request("POST", "/api/files/delete", ids, 200, nil)
	c.request("GET", file, nil, 404, nil)
	c.request("POST", "/api/files/restore", ids, 200, nil)
	c.request("GET", file, nil, 200, &d)
	if d.Note != "sample" || d.Cover == nil || d.ColorGroup == nil || len(d.Tags) != 1 {
		t.Fatal(d)
	}
	var deleted map[string]int
	c.request("DELETE", group, nil, 200, &deleted)
	if deleted["deleted"] != 4 {
		t.Fatal(deleted)
	}
	c.request("GET", group+"/page", nil, 404, nil)
}

func TestVideoUploadAndRange(t *testing.T) {
	deps := os.Getenv("PRISM_TEST_DEPENDENCE")
	if deps == "" {
		t.Skip("set PRISM_TEST_DEPENDENCE to run with ffmpeg and ffprobe")
	}
	c := newGalleryClient(t)
	res := *c.app.resources
	res.Media = media.New(res.Lifetime, res.Session.Path, deps)
	res.Ingest = ingest.New(res.Session, res.Gallery, res.Media, res.Index, c.app.scheduler, c.app.bus, c.app.logger)
	c.app.resources = &res
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "frontend", "public", "mock", "loop.webm"))
	if err != nil {
		t.Fatal(err)
	}
	var g gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Video"}, 200, &g)
	result := c.upload(g.ID, []string{"wrong-extension.png"}, [][]byte{source}, false)
	if result.Added != 1 {
		t.Fatal(result)
	}
	var page struct {
		Files gallery.Table `json:"files"`
	}
	c.request("GET", "/api/groups/"+g.ID+"/page", nil, 200, &page)
	id := page.Files.Rows[0][0].(string)
	var detail gallery.FileDetail
	c.request("GET", "/api/files/"+id, nil, 200, &detail)
	if detail.Kind != "video" || detail.Ext != "webm" || detail.Duration == nil {
		t.Fatal(detail)
	}
	poster := c.request("GET", "/media/"+id+"/original", nil, 200, nil)
	if _, err := jpeg.Decode(bytes.NewReader(poster)); err != nil {
		t.Fatal(err)
	}
	url := "http://localhost/media/" + id + "/stream?v=" + detail.V
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("Range", "bytes=2-20")
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), source[2:21]) {
		t.Fatalf("invalid video range: %d", w.Code)
	}
	req = httptest.NewRequest("GET", url, nil)
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w = httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	if w.Code != 304 {
		t.Fatalf("video conditional GET: %d", w.Code)
	}
}

// A switch must also release a receiver stalled inside the transport's Read.
type stalledUpload struct {
	started chan struct{}
	stop    chan struct{}
	once    sync.Once
}

func (b *stalledUpload) Read([]byte) (int, error) {
	close(b.started)
	<-b.stop
	return 0, io.ErrUnexpectedEOF
}
func (b *stalledUpload) Close() error { b.once.Do(func() { close(b.stop) }); return nil }

type uploadWriter struct {
	*httptest.ResponseRecorder
	body *stalledUpload
}

func (w uploadWriter) SetReadDeadline(time.Time) error { return w.body.Close() }

func TestGallerySwitchInterruptsIncompleteBody(t *testing.T) {
	c := newGalleryClient(t)
	var g gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Old"}, 200, &g)
	var m ingest.Manifest
	c.request("POST", "/api/groups/"+g.ID+"/uploads", map[string]any{"files": []ingest.Entry{{Name: "image.png", Size: 64}}}, 200, &m)
	body := &stalledUpload{started: make(chan struct{}), stop: make(chan struct{})}
	defer body.Close()
	req := httptest.NewRequest("PUT", "http://localhost/api/uploads/"+m.TaskID+"/0", body)
	done := make(chan struct{})
	go func() { defer close(done); c.h.ServeHTTP(uploadWriter{httptest.NewRecorder(), body}, req) }()
	select {
	case <-body.started:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not start")
	}
	target := filepath.Join(c.app.home, "another")
	patch, err := json.Marshal(map[string]string{"dbPath": target})
	if err != nil {
		t.Fatal(err)
	}
	switched := make(chan error, 1)
	go func() { _, err := c.app.PatchSettings(t.Context(), patch); switched <- err }()
	select {
	case err := <-switched:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		_ = body.Close()
		<-switched
		t.Fatal("switch waited for stalled client")
	}
	<-done
	c.request("GET", "/api/groups/"+g.ID+"/page", nil, 404, nil)
	job := c.app.scheduler.Snapshot()[0]
	if job.ID != m.TaskID || job.State != "canceled" {
		t.Fatalf("%+v", job)
	}
}
