package exporting

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"path"
	"slices"
	"testing"
	"time"

	"prism/internal/exporting/naming"
	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/settings"
)

func textPart(s string) settings.Segment { return settings.Segment{Type: "text", Text: s} }
func keyPart(kind, id string) settings.Segment {
	return settings.Segment{Type: "key", Kind: kind, ID: id}
}

func TestTemplateProblems(t *testing.T) {
	for _, tc := range []struct {
		template []settings.Segment
		download bool
		codes    []string
	}{
		{nil, false, []string{"empty"}},
		{[]settings.Segment{textPart("/a//../NUL.txt/b./")}, false, []string{"absolute", "emptySegment", "dotSegment", "reserved", "trailingDot", "noFileName"}},
		{[]settings.Segment{textPart("a\\b")}, true, []string{"invalidText"}},
		{[]settings.Segment{textPart("A*")}, false, []string{"invalidText"}},
		{[]settings.Segment{keyPart("agg", "file.ext")}, true, []string{"invalidKey"}},
		{[]settings.Segment{keyPart("data", "imported.md")}, false, []string{"invalidKey"}},
	} {
		err := naming.Validate(tc.template, tc.download, "template")
		p, ok := err.(naming.Problem)
		if !ok || !slices.Equal(p.Problems(), tc.codes) {
			t.Errorf("%v => %v, want %v", tc.template, err, tc.codes)
		}
	}
}
func TestExpansion(t *testing.T) {
	r := record{FileRef: gallery.FileRef{Name: "Art", Ext: "png", Kind: "image"}, imported: time.Date(2025, 3, 7, 0, 0, 0, 0, time.UTC), groupName: `a /?  b` + "\x01"}
	now := time.Date(2026, 1, 20, 6, 5, 4, 0, time.UTC)
	template := []settings.Segment{keyPart("agg", "imported.date"), textPart("/"), keyPart("agg", "group.name"), textPart("/"), keyPart("agg", "color.name"), textPart("/"), keyPart("data", "imported.date"), textPart("_"), keyPart("data", "export.time"), textPart("_"), keyPart("data", "index.export"), textPart(".PNG")}
	for lang, folder := range map[string]string{"en": "2025-03-07", "zh-CN": "2025年3月7日"} {
		out, entries, err := layout(t.Context(), []record{r, r}, template, lang, now, "root", 1, true)
		if err != nil {
			t.Fatal(err)
		}
		sub := out.Root.Dirs[0].Dirs[0]
		if sub.Path != folder+"/a ／？ b" || sub.Count != 2 || sub.Hidden != 1 || len(sub.Files) != 1 || entries[0].RelPath != path.Join(sub.Path, sub.Files[0].Name) || sub.Files[0].Name != "2025-03-07_2026-01-20_06-05-04_001.png" {
			t.Fatal(sub, entries)
		}
	}
	r.Name = "CoN.txt."
	_, entries, err := layout(t.Context(), []record{r, r}, DefaultTemplate(), "en", now, "root", 0, true)
	if err != nil || entries[1].RelPath != "a ／？ b/CoN_.txt(1).png" {
		t.Fatal(entries, err)
	}
}

func exportFixture(t testing.TB, n int) (*library.Session, Config) {
	t.Helper()
	ctx := context.Background()
	s, err := library.Open(ctx, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	err = s.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO groups(id,name,created_at,position) VALUES('g1','Sketches','2025-03-07T12:00:00Z',1),('g2','Old','2025-03-07T12:00:00Z',0)`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`WITH RECURSIVE n(i) AS(SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
   INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name)
   SELECT printf('f_%026d',i),CASE WHEN i%2=0 THEN 'g2' ELSE 'g1' END,printf('Art%d.png',i),printf('Art%d',i),'png','image',640,480,1234,printf('%064x',i),'2025-03-07T12:00:00Z',strftime('%Y-%m-%dT%H:%M:%SZ','2025-03-07 12:00:00','+' || (i/20) || ' seconds'),printf('art%d',i) FROM n`, n)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO color_configs VALUES('cfg','g1','Palette',0);
   INSERT INTO color_groups VALUES('red','cfg','Red','#ff0000',0);
   UPDATE groups SET active_config_id='cfg' WHERE id='g1';
   INSERT INTO file_colors SELECT seq,'cfg','red' FROM files WHERE group_id='g1' AND seq%3=0;`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, Config{GroupIDs: []string{"g1", "g2"}, Dates: DateRange{Mode: "all"}, OutputDir: t.TempDir(), FileTypes: []string{"PNG"}, Template: DefaultTemplate()}
}

func TestSelectionPreferencesAndOptions(t *testing.T) {
	s, c := exportFixture(t, 12)
	ctx := t.Context()
	c.Dates = DateRange{Mode: "range", From: "2025-03-06", To: "2025-03-08"}
	c.Template = append([]settings.Segment{keyPart("data", "index.export"), textPart("/")}, c.Template...)
	entries, err := Plan(ctx, s, c, "en", time.Now())
	if err != nil || len(entries) != 12 {
		t.Fatal(entries, err)
	}
	if entries[0].RelPath != "001/Old/Art2.png" || entries[4].RelPath != "005/Old/Art10.png" || entries[8].RelPath != "009/Sketches/Art5.png" || entries[7].RelPath != "008/Sketches/Red/Art3.png" {
		t.Fatal(entries)
	}
	c.GroupIDs = []string{"g1"}
	n, err := Count(ctx, s, c)
	if err != nil || n != 6 {
		t.Fatal(n, err)
	}
	c.Dates.From = "2026-03-01"
	c.Dates.To = "2026-03-01"
	n, err = Count(ctx, s, c)
	if err != nil || n != 0 {
		t.Fatal(n, err)
	}
	opts, err := Options(ctx, s, gallery.New(s, nil), "group", []string{"g1"}, "zh-CN")
	if err != nil || len(opts.FileTypes) != 1 || opts.FileTypes[0].Count != 6 || opts.Keys.Agg[0].Keys[0].Label != "分组名称" {
		t.Fatal(opts, err)
	}
	doc := jsontext.Value(`{"extra":{"zoom":3},"fileTypes":null,"template":[{"type":"text","text":"Test"}]}`)
	for _, scope := range []string{"home", "g1"} {
		v, err := Last(ctx, s, scope)
		if err != nil || string(v) != "null" {
			t.Fatal(v, err)
		}
		if err := SaveLast(ctx, s, scope, doc); err != nil {
			t.Fatal(err)
		}
		v, err = Last(ctx, s, scope)
		if err != nil || string(v) != string(doc) {
			t.Fatal(v, err)
		}
	}
	ids := []string{entries[3].ID, entries[0].ID, entries[3].ID}
	dl, err := DownloadPlan(ctx, s, ids, []settings.Segment{textPart("x")}, "en", time.Now())
	if err != nil || len(dl) != 2 || dl[0].ID != ids[0] || dl[1].RelPath != "x(1).png" {
		t.Fatal(dl, err)
	}
	samples, err := NamePreview(ctx, s, []settings.Segment{textPart("x")}, "en")
	if err != nil || len(samples) != 3 || samples[2].Name != "x(2).png" || samples[0].Original != "Art1.png" {
		t.Fatal(samples, err)
	}
}
func BenchmarkPreview100K(b *testing.B) {
	s, c := exportFixture(b, 100000)
	for b.Loop() {
		p, err := Preview(b.Context(), s, c, "zh-CN", 5)
		if err != nil || p.Files != 100000 || p.Bytes != 123400000 {
			b.Fatal(p.Files, err)
		}
	}
}

func TestLocalDateBoundaries(t *testing.T) {
	s, cfg := exportFixture(t, 4)
	ctx := t.Context()
	start := time.Date(2025, 3, 7, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	err := s.Store.Write(ctx, func(tx *sql.Tx) error {
		times := []time.Time{start.Add(-time.Nanosecond), start, end.Add(-time.Nanosecond), end}
		for i, timestamp := range times {
			if _, err := tx.ExecContext(ctx, "UPDATE files SET imported_at=? WHERE seq=?", timestamp.UTC().Format(time.RFC3339Nano), i+1); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Dates = DateRange{Mode: "range", From: "2025-03-07", To: "2025-03-07"}
	entries, err := Plan(ctx, s, cfg, "en", time.Now())
	if err != nil || len(entries) != 2 || entries[0].StoredName != "Art2.png" || entries[1].StoredName != "Art3.png" {
		t.Fatal(entries, err)
	}
	options, err := Options(ctx, s, gallery.New(s, nil), "home", nil, "en")
	if err != nil || options.Calendar[cfg.Dates.From] != 2 {
		t.Fatal(options.Calendar, err)
	}
}

func TestRepresentativeDownloads(t *testing.T) {
	s, _ := exportFixture(t, 6)
	ctx := t.Context()
	err := s.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO file_comfy(file_seq,positive) VALUES(4,'positive');
			UPDATE files SET kind='video',ext='mp4',stored_name='Art5.mp4' WHERE seq=5`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	samples, err := NamePreview(ctx, s, []settings.Segment{keyPart("data", "file.kind")}, "zh-CN")
	if err != nil || len(samples) != 3 {
		t.Fatal(samples, err)
	}
	if samples[0].Original != "Art4.png" || samples[0].Name != "图片.png" ||
		samples[1].Original != "Art1.png" || samples[1].Name != "图片(1).png" ||
		samples[2].Original != "Art5.mp4" || samples[2].Name != "视频.mp4" {
		t.Fatal(samples)
	}
}
