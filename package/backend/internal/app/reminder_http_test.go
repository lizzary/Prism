package app

import (
	"testing"
	"time"

	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/settings"
)

func TestAutoIndexReminderHTTP(t *testing.T) {
	c := newGalleryClient(t)
	c.request("PATCH", "/api/settings", []byte(`{"indexing":{"upload":{"on":false},"auto":{"age":{"background":true}}}}`), 200, nil)
	var group gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Automatic"}, 200, &group)
	sub := c.app.bus.Subscribe()
	defer sub.Close()
	c.upload(group.ID, []string{"garden.png"}, [][]byte{workflowPNG(t)}, false)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	var reminder *indexing.Reminder
	for reminder == nil {
		select {
		case <-sub.Ready():
			for _, e := range sub.Drain() {
				if e.Topic == "reminder" {
					c.request("GET", "/api/index/reminder", nil, 200, &reminder)
				}
			}
		case <-timeout.C:
			t.Fatal("no reminder for completed upload batch")
		}
	}
	if reminder.Rule != "age" || reminder.Waiting != 1 || reminder.Started != 1 || reminder.Hours != nil {
		t.Fatalf("unexpected reminder: %+v", reminder)
	}
	dismiss := "/api/index/reminder/" + reminder.ID + "/dismiss"
	var was indexing.ReminderOptions
	c.request("POST", dismiss, map[string]bool{"mute": true}, 200, &was)
	if !was.Backlog || !was.Age {
		t.Fatal(was)
	}
	c.request("POST", dismiss, map[string]bool{"mute": true}, 404, nil)
	var opts settings.Values
	c.request("GET", "/api/settings", nil, 200, &opts)
	if opts.Indexing.Auto.Backlog.Remind || opts.Indexing.Auto.Age.Remind || !opts.Indexing.Auto.Age.Background {
		t.Fatalf("mute changed wrong options: %+v", opts.Indexing.Auto)
	}
	c.request("GET", "/api/index/reminder", nil, 200, &reminder)
	if reminder != nil {
		t.Fatal(reminder)
	}
	c.request("PATCH", "/api/settings", map[string]any{"indexing": map[string]any{"auto": map[string]any{
		"backlog": map[string]bool{"remind": was.Backlog},
		"age":     map[string]bool{"remind": was.Age},
	}}}, 200, &opts)
	if !opts.Indexing.Auto.Backlog.Remind || !opts.Indexing.Auto.Age.Remind {
		t.Fatalf("undo: %+v", opts.Indexing.Auto)
	}
}
