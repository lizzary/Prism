package app

import (
	"testing"

	"prism/internal/stats"
)

// The statistics page expects arrays even for a new library, and nullable
// references for each level outside the actual scope.
func TestStatisticsHTTP(t *testing.T) {
	c := newGalleryClient(t)
	for _, url := range []string{"/api/stats/files?bucket=b6", "/api/stats/files?type=raw", "/api/stats/files?limit=-1", "/api/stats/days/2026-02-30"} {
		c.request("GET", url, nil, 400, nil)
	}
	c.request("POST", "/api/stats/presence", map[string]string{}, 400, nil)
	c.request("POST", "/api/stats/presence", map[string]int{"seconds": 120}, 200, nil)
	c.request("POST", "/api/stats/presence", map[string]float64{"seconds": 59.75}, 200, nil)
	var activity struct {
		Today     string            `json:"today"`
		Days      []stats.DayRecord `json:"days"`
		Snapshots []any             `json:"snapshots"`
	}
	c.request("GET", "/api/stats/activity", nil, 200, &activity)
	if len(activity.Days) != 1 || activity.Days[0].Seconds != 150 || activity.Snapshots == nil {
		t.Fatal(activity)
	}
	var day struct {
		Record stats.DayRecord `json:"record"`
		Groups []any           `json:"groups"`
	}
	c.request("GET", "/api/stats/days/"+activity.Today, nil, 200, &day)
	if day.Record != activity.Days[0] || day.Groups == nil {
		t.Fatal(day)
	}
	var scope struct {
		Scope    map[string]any `json:"scope"`
		Children []any          `json:"children"`
		Buckets  []any          `json:"buckets"`
	}
	c.request("GET", "/api/stats/scope?group=deleted", nil, 200, &scope)
	if scope.Scope["kind"] != "all" || scope.Scope["group"] != nil || scope.Scope["color"] != nil || scope.Children == nil || len(scope.Buckets) != 6 {
		t.Fatal(scope)
	}
	var list struct {
		Rows []any `json:"rows"`
	}
	c.request("GET", "/api/stats/files?limit=0", nil, 200, &list)
	if list.Rows == nil {
		t.Fatal(list)
	}
	var storage struct {
		Parts []any `json:"parts"`
	}
	c.request("GET", "/api/stats/storage", nil, 200, &storage)
	if len(storage.Parts) != 5 {
		t.Fatal(storage)
	}
}
