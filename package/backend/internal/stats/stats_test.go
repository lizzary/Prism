package stats

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/media"
)

func fixture(t *testing.T) *Service {
	t.Helper()
	ctx := t.Context()
	lib, err := library.Open(ctx, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return New(lib, media.New(ctx, lib.Path, ""), func() (int64, error) { return 345, nil })
}
func TestStreaks(t *testing.T) {
	cases := []struct {
		secs             []int
		current, longest int
		end              string
	}{
		{nil, 0, 0, ""}, {[]int{59}, 0, 0, ""}, {[]int{60}, 1, 1, "a"}, {[]int{100, 60, 59}, 2, 2, "b"}, {[]int{60, 59, 0}, 0, 1, "a"}, {[]int{60, 0, 61, 90}, 2, 2, "d"},
	}
	for _, test := range cases {
		var days []DayRecord
		for i, s := range test.secs {
			days = append(days, DayRecord{Day: string(rune('a' + i)), Seconds: s})
		}
		got := streaks(days)
		end := ""
		if got.LongestEnd != nil {
			end = *got.LongestEnd
		}
		if got.Current != test.current || got.Longest != test.longest || end != test.end {
			t.Errorf("%v => %+v, end %q", test.secs, got, end)
		}
	}
}

func TestAggregatesFiltersAndCalendar(t *testing.T) {
	s := fixture(t)
	ctx := t.Context()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.Local)
	s.now = func() time.Time { return now }
	old := now.AddDate(0, 0, -3).UTC().Format(time.RFC3339Nano)
	recent := now.UTC().Format(time.RFC3339Nano)
	err := s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO groups(id,name,created_at,position) VALUES('g','Mixed','',1),('empty','Empty','',0);
 INSERT INTO color_configs VALUES('cfg','g','Primary',0),('other','g','Secondary',1);
 UPDATE groups SET active_config_id='cfg' WHERE id='g';
 INSERT INTO color_groups VALUES('red','cfg','Red','#ff0000',0)`); err != nil {
			return err
		}
		const insert = `INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name) VALUES(?,'g',?,?,?, ?,20,10,?,'aaaaaaaaaaaa',?,?,?)`
		for _, row := range []struct {
			id, name, ext, kind, date string
			size                      int
		}{{"f1", "Big Snow", "jpeg", "image", old, 256 << 10}, {"f2", "Red snow", "mp4", "video", recent, 64 << 20}, {"f3", "Small snow", "tiff", "image", old, 100}} {
			if _, err := tx.ExecContext(ctx, insert, row.id, row.name+"."+row.ext, row.name, row.ext, row.kind, row.size, row.date, row.date, gallery.Normalize(row.name+"."+row.ext)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO snapshots(id,commit_hash,created_at,source,totals,summary,details,previews)
			VALUES('second','b',?,'created','{}','{}','{}','[]'),('first','a',?,'created','{}','{}','{}','[]')`,
			now.Add(time.Nanosecond).UTC().Format(time.RFC3339Nano), recent); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO file_colors SELECT seq,'cfg','red' FROM files WHERE id='f1'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := Backfill(ctx, s.session); err != nil {
		t.Fatal(err)
	}
	if err := Backfill(ctx, s.session); err != nil {
		t.Fatal(err)
	}
	scope := func(q ScopeQuery) object {
		t.Helper()
		v, err := s.Scope(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return v.(object)
	}
	all := scope(ScopeQuery{Group: "gone"})
	if all["scope"].(object)["kind"] != "all" || all["files"] != 3 || all["median"] != int64(256<<10) || all["videos"] != 1 {
		t.Fatal(all)
	}
	groups := all["children"].([]object)
	if len(groups) != 2 || groups[0]["id"] != "empty" || groups[1]["colorGroups"] != 1 {
		t.Fatal(groups)
	}
	if b := all["buckets"].([]object); b[0]["files"] != 1 || b[1]["files"] != 1 || b[5]["files"] != 1 {
		t.Fatal(b)
	}
	if none := scope(ScopeQuery{Group: "g", Color: unassigned}); none["files"] != 2 || len(none["tiles"].([]fileRow)) != 2 {
		t.Fatal(none)
	}
	if gone := scope(ScopeQuery{Group: "g", Color: "deleted"}); gone["scope"].(object)["kind"] != "group" {
		t.Fatal(gone)
	}
	red := scope(ScopeQuery{Group: "g", Color: "red"})
	whole := int64(256<<10 + 64<<20 + 100)
	if share := red["share"].(object); share["bytes"] != whole || share["ratio"] != float64(256<<10)/float64(whole) {
		t.Fatal(share)
	}
	if other := scope(ScopeQuery{Group: "g", Config: "other", Color: unassigned}); other["files"] != 3 {
		t.Fatal(other)
	}
	list, err := s.Files(ctx, FileQuery{Bucket: "b1", Type: "jpg", Text: "SNOW big", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := list.(object); got["total"] != 1 || got["rows"].([]fileRow)[0].ID != "f1" {
		t.Fatal(got)
	}
	storage, err := s.Storage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if history := storage.(object)["parts"].([]object)[4]; history["bytes"] != int64(345) {
		t.Fatal(history)
	}
	if got := storage.(object); got["groups"] != 2 || got["videos"] != 1 || got["files"] != 3 || got["growth"].(object)["files"] != 3 {
		t.Fatal(got)
	}
	if err := s.Present(ctx, 120); err != nil {
		t.Fatal(err)
	}
	history, err := s.Activity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	days := history.(object)["days"].([]DayRecord)
	if snaps := history.(object)["snapshots"].([]object); len(snaps) != 2 || snaps[0]["id"] != "first" || snaps[1]["id"] != "second" {
		t.Fatal(snaps)
	}
	if len(days) != 4 || days[0].Added != 2 || days[1].Added != 0 || days[2].Files != 2 || days[2].Bytes != 100+256<<10 || days[3].Seconds != 90 || days[3].Files != 3 {
		t.Fatal(days)
	}
	oldDay, err := s.Day(ctx, now.AddDate(0, 0, -3).Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	if d := oldDay.(object); d["kept"] != 2 || len(d["groups"].([]object)) != 1 {
		t.Fatal(d)
	}
}
func TestCommittedGalleryActivity(t *testing.T) {
	s := fixture(t)
	ctx := t.Context()
	g := gallery.New(s.session, events.New())
	t.Cleanup(func() {
		if err := g.CloseFiles(); err != nil {
			t.Error(err)
		}
	})
	group, err := g.CreateGroup(ctx, "Art")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := s.Scope(ctx, ScopeQuery{Group: group.ID})
	if err != nil {
		t.Fatal(err)
	}
	if share := empty.(object)["share"].(object); share["ratio"] != float64(0) || share["bytes"] != int64(0) {
		t.Fatal(share)
	}
	path := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(path, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	m := media.Metadata{Kind: "image", Ext: "jpg", Width: 10, Height: 10, Size: 5, CreatedAt: time.Now(), Hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	id, _, err := g.CommitFile(ctx, group.ID, "image.jpg", path, "keep", m)
	if err != nil {
		t.Fatal(err)
	}
	check := func(files, added, removed, opened int) {
		t.Helper()
		day := time.Now().Format(time.DateOnly)
		value, err := s.Day(ctx, day)
		if err != nil {
			t.Fatal(err)
		}
		r := value.(object)["record"].(DayRecord)
		if r.Files != files || r.Bytes != int64(files)*5 || r.Added != added || r.Removed != removed || r.Opened != opened {
			t.Fatal(r)
		}
		scope, err := s.Scope(ctx, ScopeQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if got := scope.(object)["files"]; got != files {
			t.Errorf("stale scope after mutation: %v", got)
		}
	}
	check(1, 1, 0, 0)
	for i := 0; i < 2; i++ {
		if err := g.Viewed(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	check(1, 1, 0, 1)
	if _, err := g.DeleteFiles(ctx, []string{id, id}); err != nil {
		t.Fatal(err)
	}
	check(0, 1, 1, 1)
	if _, err := g.RestoreFiles(ctx, []string{id}); err != nil {
		t.Fatal(err)
	}
	check(1, 1, 0, 1)
}
