package events

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubscribeInitialLatestAndReconnect(t *testing.T) {
	bus := New()
	bus.Publish("settings", 1)
	bus.Publish("tasks", "idle")
	bus.Publish("reset", nil)
	sub := bus.Subscribe()
	want := []Event{{"tasks", "idle"}, {"settings", 1}}
	if got := sub.Drain(); !reflect.DeepEqual(got, want) {
		t.Fatalf("initial state %v", got)
	}
	for i := range 1000 {
		bus.Publish("settings", i)
	}
	bus.Publish("reset", nil)
	bus.Publish("tasks", "running")
	want = []Event{{"settings", 999}, {"reset", nil}, {"tasks", "running"}}
	if got := sub.Drain(); !reflect.DeepEqual(got, want) {
		t.Fatalf("slow subscriber %v", got)
	}
	sub.Close()
	next := bus.Subscribe()
	defer next.Close()
	want = []Event{{"tasks", "running"}, {"settings", 999}}
	if got := next.Drain(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reconnect %v", got)
	}
}

func TestLibraryInvalidationsAreMergedAcrossSlowConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := New()
		sub := bus.Subscribe()
		defer sub.Close()
		bus.InvalidateLibrary("g_1", "g_2")
		bus.InvalidateLibrary("g_3", "g_2")
		if got := sub.Drain(); len(got) != 0 {
			t.Fatal(got)
		}
		time.Sleep(301 * time.Millisecond)
		bus.InvalidateLibrary("g_4")
		time.Sleep(301 * time.Millisecond)
		want := []Event{{"library", LibraryChange{[]string{"g_1", "g_2", "g_3", "g_4"}}}}
		if got := sub.Drain(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v", got)
		}
		bus.InvalidateLibrary()
		bus.InvalidateLibrary("g_3")
		time.Sleep(301 * time.Millisecond)
		if got := sub.Drain(); len(got) != 1 || len(got[0].Value.(LibraryChange).GroupIDs) != 0 {
			t.Fatalf("all groups %v", got)
		}
	})
}
