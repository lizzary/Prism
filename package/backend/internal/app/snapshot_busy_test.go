package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/tasks"
)

func TestSnapshotLoadSaveFirstAndBusyHTTP(t *testing.T) {
	c := newGalleryClient(t)
	const api = "/api/snapshots"
	var group gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Original"}, 200, &group)
	var receipt transferReceipt
	create := map[string]any{"name": "Original", "groupIds": []string{group.ID}}
	c.request("POST", api, create, 200, &receipt)
	base := waitTransfer(t, c, receipt, 0)["id"].(string)

	// Hold the single backup lane so an actual HTTP export stays queued until
	// every competing operation has been checked, independent of machine speed.
	hold := make(chan struct{})
	releaseWorker := sync.OnceFunc(func() { close(hold) })
	defer releaseWorker()
	_, err := c.app.scheduler.Submit(tasks.Spec{Type: "snapshot-export"}, func(ctx context.Context, p *tasks.Progress) (any, error) {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	export := map[string]any{"ids": []string{base}, "dir": t.TempDir()}
	c.request("POST", api+"/export", export, 200, &receipt)
	type overview struct {
		Head      string  `json:"head"`
		Busy      *string `json:"busy"`
		Snapshots []struct {
			ID   string  `json:"id"`
			Name *string `json:"name"`
		} `json:"snapshots"`
	}
	get := func() overview {
		t.Helper()
		var value overview
		c.request("GET", api, nil, 200, &value)
		return value
	}
	if v := get(); v.Busy == nil || *v.Busy != receipt.TaskID {
		t.Fatalf("missing queued backup %s: %+v", receipt.TaskID, v)
	}
	// Hold the gallery gate too. A busy request should return at admission
	// even when a backup or another writer holds exclusive access to the data.
	unlock, err := c.app.session.Exclusive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	releaseGate := sync.OnceFunc(unlock)
	defer releaseGate()
	for _, op := range []struct{ method, path, body string }{
		{"POST", api + "/" + base + "/load", `{"saveFirst":true}`}, {"DELETE", api + "/" + base, ""},
		{"POST", api + "/" + base + "/restore", "{}"}, {"POST", api, `{"groupIds":[]}`},
		{"POST", api + "/export", "{}"}, {"POST", api + "/import", "{}"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		req := httptest.NewRequestWithContext(ctx, op.method, "http://localhost"+op.path, bytes.NewBufferString(op.body))
		response := httptest.NewRecorder()
		c.h.ServeHTTP(response, req)
		cancel()
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != 409 || body.Error.Code != "busy" {
			t.Errorf("%s %s returned %d %s", op.method, op.path, response.Code, response.Body)
		}
	}
	releaseGate()
	releaseWorker()
	waitTransfer(t, c, receipt, 0)

	c.request("PATCH", "/api/groups/"+group.ID, map[string]string{"name": "Working"}, 200, nil)
	var extra gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "New"}, 200, &extra)
	// An invalid target must not leave an unexpected automatic snapshot.
	c.request("POST", api+"/missing/load", map[string]bool{"saveFirst": true}, 404, nil)
	if len(get().Snapshots) != 1 {
		t.Fatal("saved changes before validating the target")
	}
	// A tab opened while a load waits for readers must see the busy state too.
	sub := c.app.bus.Subscribe()
	defer sub.Close()
	waitLoading := func(want bool) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-sub.Ready():
				for _, event := range sub.Drain() {
					if event.Topic == "snapshotLoading" && event.Value == want {
						return
					}
				}
			case <-timer.C:
				t.Fatalf("missing snapshotLoading=%v", want)
			}
		}
	}
	release, err := c.app.session.Shared(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	endRead := sync.OnceFunc(release)
	defer endRead()
	loaded := make(chan int, 1)
	go func() {
		resp := httptest.NewRecorder()
		req := httptest.NewRequest("POST", api+"/"+base+"/load", bytes.NewBufferString(`{"saveFirst":true}`))
		req.Host = "localhost"
		c.h.ServeHTTP(resp, req)
		loaded <- resp.Code
	}()
	waitLoading(true)
	late := c.app.bus.Subscribe()
	seen := false
	for _, event := range late.Drain() {
		seen = seen || event.Topic == "snapshotLoading" && event.Value == true
	}
	late.Close()
	if !seen {
		t.Fatal("new subscriber missed the active load")
	}
	endRead()
	if status := <-loaded; status != 204 {
		t.Fatalf("load returned HTTP %d", status)
	}
	waitLoading(false)
	var names []gallery.GroupLabel
	c.request("GET", "/api/groups", nil, 200, &names)
	if len(names) != 1 || names[0].ID != group.ID || names[0].Name != "Original" {
		t.Fatal(names)
	}
	saved := get()
	if saved.Head != base || saved.Busy != nil || len(saved.Snapshots) != 2 || saved.Snapshots[1].Name != nil {
		t.Fatal(saved)
	}
	unnamed := saved.Snapshots[1].ID
	// No changes since loading the base: saveFirst must skip creating a third
	// snapshot and restore both dirty groups from the unnamed snapshot.
	c.request("POST", api+"/"+unnamed+"/load", map[string]bool{"saveFirst": true}, 204, nil)
	c.request("GET", "/api/groups", nil, 200, &names)
	byID := map[string]string{}
	for _, g := range names {
		byID[g.ID] = g.Name
	}
	if byID[group.ID] != "Working" || byID[extra.ID] != "New" || len(names) != 2 {
		t.Fatal(names)
	}
	if v := get(); v.Head != unnamed || len(v.Snapshots) != 2 {
		t.Fatal(v)
	}
}
