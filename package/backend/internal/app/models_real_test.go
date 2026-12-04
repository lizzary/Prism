//go:build models

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"prism/internal/models"
	"prism/internal/tasks"
)

// Exercise the real downloader using a local mirror of both verified RAM
// exports. Hold the first request across a gallery switch to check which
// database receives the automatic selection.
func TestRealModelDownloadAndSwitch(t *testing.T) {
	root := os.Getenv("PRISM_TEST_MODELS")
	if root == "" {
		t.Skip("set PRISM_TEST_MODELS to the model directory")
	}
	started, unblock := make(chan struct{}, 1), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	files := http.FileServer(http.Dir(root))
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-unblock:
			files.ServeHTTP(w, r)
		case <-ctx.Done():
		}
	}))
	defer mirror.Close()
	defer cancel()
	c := newGalleryClient(t)
	old := c.app.cfg.Library.Path
	target := filepath.Join(c.app.home, "second")
	c.app.cfg.Models.Sources.RAM = mirror.URL + "/ram-plus"
	c.app.cfg.Models.Sources.RAMInt8 = mirror.URL + "/ram-plus-int8"
	c.app.models.Close()
	c.app.initModels()
	t.Cleanup(c.app.models.Close)
	start := func(id string) string {
		t.Helper()
		var data struct {
			TaskID string `json:"taskId"`
		}
		c.request("POST", "/api/models/"+id+"/download", nil, 200, &data)
		return data.TaskID
	}
	finish := func(id string) {
		t.Helper()
		deadline := time.After(4 * time.Minute)
		for {
			var history []tasks.Task
			c.request("GET", "/api/tasks", nil, 200, &history)
			for _, task := range history {
				if task.ID == id && task.FinishedAt != nil {
					if task.State != "done" {
						t.Fatalf("download %s: %+v", task.State, task.Error)
					}
					return
				}
			}
			select {
			case <-deadline:
				t.Fatal("download timed out")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	selected := func() string {
		var m mergedSettings
		c.request("GET", "/api/settings", nil, 200, &m)
		return selectedID(m.Models.Tagging)
	}
	switchTo := func(path string) { c.request("PATCH", "/api/settings", map[string]string{"dbPath": path}, 200, nil) }
	first := start("ram-plus-int8")
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("download never started")
	}
	switchTo(target)
	close(unblock)
	finish(first)
	if got := selected(); got != "ram-plus-int8" {
		t.Fatalf("auto-selection: %s", got)
	}
	finish(start("ram-plus"))
	if got := selected(); got != "ram-plus-int8" {
		t.Fatalf("second download replaced %s", got)
	}
	var usage struct {
		Previous *string `json:"previous"`
	}
	c.request("PUT", "/api/models/ram-plus/use", nil, 200, &usage)
	if selectedID(usage.Previous) != "ram-plus-int8" {
		t.Fatalf("wrong undo target %v", usage)
	}
	switchTo(old)
	if got := selected(); got != "" {
		t.Fatalf("download changed old gallery: %s", got)
	}
	switchTo(target)
	var status models.List
	c.request("GET", "/api/models", nil, 200, &status)
	if selected() != "ram-plus" || !status.List[0].InUse || status.List[1].State != "ready" {
		t.Fatal(status)
	}
}
