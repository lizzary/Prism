package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/ingest"
)

// Each of the first three staging passes overlaps an actual gallery edit.
// The fourth capture must make forward progress and include all three edits.
func TestSnapshotConcurrentEditsAndRunningUpload(t *testing.T) {
	for _, workers := range []int{1, 8} {
		t.Run(strconv.Itoa(workers), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			c := galleryClientWithParallelism(t, workers)
			var group gallery.Card
			c.request("POST", "/api/groups", map[string]string{"name": "Original"}, 200, &group)
			var pic bytes.Buffer
			if err := png.Encode(&pic, image.NewGray(image.Rect(0, 0, 3, 5))); err != nil {
				t.Fatal(err)
			}
			c.upload(group.ID, []string{"picture.png"}, [][]byte{pic.Bytes()}, false)
			var page struct {
				Files gallery.Table `json:"files"`
			}
			c.request("GET", "/api/groups/"+group.ID+"/page", nil, 200, &page)
			file := page.Files.Rows[0][0].(string)
			edits := make(chan string)
			committed := make(chan error)
			done := make(chan struct{})
			go func() {
				defer close(done)
				for note := range edits {
					release, err := c.app.session.Shared(ctx)
					if err == nil {
						_, err = c.app.resources.Gallery.EditFile(ctx, file, gallery.FilePatch{Note: &note})
						release()
					}
					committed <- err
				}
			}()
			defer func() { close(edits); <-done }()
			passes := 0
			var editErr error
			snap, err := c.app.resources.Snapshots.Create(ctx, "Editing", []string{group.ID}, func(int, int) {
				passes++
				if passes <= 3 {
					edits <- fmt.Sprintf("edit %d", passes)
					editErr = <-committed
				}
			})
			if editErr != nil || err != nil || passes != 4 {
				t.Fatalf("capture made %d passes: %v, %v", passes, editErr, err)
			}
			c.request("PATCH", "/api/files/"+file, map[string]string{"note": "unsaved"}, 200, nil)

			var manifest ingest.Manifest
			c.request("POST", "/api/groups/"+group.ID+"/uploads", map[string]any{"files": []ingest.Entry{{Name: "pending.png", Size: int64(pic.Len())}}}, 200, &manifest)
			state := func() string {
				for _, task := range c.app.scheduler.Snapshot() {
					if task.ID == manifest.TaskID {
						return task.State
					}
				}
				return ""
			}
			for state() != "running" {
				select {
				case <-ctx.Done():
					t.Fatalf("upload did not start: %s", state())
				case <-time.After(time.Millisecond):
				}
			}
			c.request("POST", "/api/snapshots/"+snap["id"].(string)+"/load", map[string]bool{}, 204, nil)
			if st := state(); st != "canceled" {
				t.Fatalf("load left upload %s", st)
			}
			var detail gallery.FileDetail
			c.request("GET", "/api/files/"+file, nil, 200, &detail)
			if detail.Note != "edit 3" {
				t.Fatalf("loaded note %q", detail.Note)
			}
			c.upload(group.ID, []string{"after.png"}, [][]byte{pic.Bytes()}, false)
		})
	}
}
