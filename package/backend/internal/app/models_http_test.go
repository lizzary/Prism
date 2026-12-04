package app

import (
	"context"
	"testing"
	"time"

	"prism/internal/models"
	"prism/internal/tasks"
)

func TestStageFourModelHTTP(t *testing.T) {
	c := newGalleryClient(t)
	var list models.List
	c.request("GET", "/api/models", nil, 200, &list)
	if len(list.List) != 7 || list.List[0].ID != "ram-plus" || list.List[3].Reason != "noSource" {
		t.Fatal(list)
	}
	sub := c.app.bus.Subscribe()
	defer sub.Close()
	var snapshot bool
	for _, e := range sub.Drain() {
		if e.Topic == "models" {
			snapshot = len(e.Value.(models.List).List) == len(list.List)
		}
	}
	if !snapshot {
		t.Fatal("model catalog missing from initial SSE snapshot")
	}
	c.request("PUT", "/api/models/ram-plus/use", nil, 409, nil)
	c.request("PUT", "/api/models/unknown/use", nil, 404, nil)
	c.request("POST", "/api/models/unknown/download", nil, 404, nil)
	for _, action := range []string{"download", "redownload"} {
		var task struct {
			ID string `json:"taskId"`
		}
		c.request("POST", "/api/models/animetimm-convformer-s36/"+action, nil, 200, &task)
		ctx, end := context.WithTimeout(t.Context(), 5*time.Second)
		for {
			var history []tasks.Task
			c.request("GET", "/api/tasks", nil, 200, &history)
			finished := false
			for _, entry := range history {
				if entry.ID == task.ID && entry.State == "failed" {
					if entry.Error == nil || entry.Error.Code != "noSource" {
						t.Fatal(entry)
					}
					finished = true
				}
			}
			c.request("GET", "/api/models", nil, 200, &list)
			if finished && list.List[3].State == "missing" {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(history, list)
			case <-time.After(time.Millisecond):
			}
		}
		end()
	}
}
