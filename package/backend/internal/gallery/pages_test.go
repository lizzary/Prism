package gallery

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"prism/internal/library"
)

func galleryFixture(t testing.TB, files int) (*Service, string) {
	t.Helper()
	ctx := context.Background()
	sess, err := library.Open(ctx, t.TempDir(), 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sess.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	g := New(sess, nil)
	card, err := g.CreateGroup(ctx, "Illustrations")
	if err != nil {
		t.Fatal(err)
	}
	err = sess.Store.Write(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,tone,search_name) VALUES(?,?,?,?,'png','image',1920,1080,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range files {
			name := fmt.Sprintf("Illustration %d.png", i)
			now := time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339)
			if _, err := stmt.ExecContext(ctx, fmt.Sprintf("f_%026d", i), card.ID, name, name, 3000000+i, fmt.Sprintf("%x", sha256.Sum256([]byte(name))), now, now, "#192939", name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	g.changed(card.ID)
	return g, card.ID
}
func TestBrowseOrderAndCoverSampling(t *testing.T) {
	if got := coverOffsets(11); !slices.Equal(got, []int{0, 2, 4, 6, 8, 10}) {
		t.Fatal(got)
	}
	a := FileRow{FileRef: FileRef{ID: "a", Name: "x10"}, CreatedAt: "2026-01-01T00:00:00Z"}
	b := a
	b.ID = "b"
	b.Name = "X2"
	c := a
	c.ID = "c"
	c.CreatedAt = "2026-01-01T00:00:00.1Z"
	c.Size = 10
	rows := []FileRow{a, b, c}
	check := func(view string, active *ColorConfig, want string) {
		t.Helper()
		got := ""
		for _, r := range BrowseOrder(rows, []byte(view), active) {
			got += r.ID
		}
		if got != want {
			t.Fatalf("view %s: %q want %q", view, got, want)
		}
	}
	check("{}", nil, "cba")
	check(`{"sort":"size","dir":"asc"}`, nil, "bac")
	pos := 1
	rows[1].Position = &pos
	rows[0].Colors = map[string]string{"k": "red"}
	check(`{"sort":"custom","dir":"desc"}`, &ColorConfig{ID: "k", ColorGroups: []ColorGroup{{ID: "red"}}}, "acb")
}
func TestConfigOwnershipPollingAndRoundTrip(t *testing.T) {
	g, id := galleryFixture(t, 11)
	ctx := t.Context()
	full, err := g.Page(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	v := full.(map[string]any)["version"].(int64)
	got, err := g.Page(ctx, id, v)
	if err != nil || got.(map[string]any)["unchanged"] != true {
		t.Fatal(got, err)
	}
	cfg := "draft"
	out, err := g.SaveConfigs(ctx, id, []ColorConfig{{ID: cfg, Name: "Set", ColorGroups: []ColorGroup{{ID: "r", Name: "Red", Color: "#FF0000"}}}}, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	red := out.IDs["r"]
	files := []string{fmt.Sprintf("f_%026d", 1), fmt.Sprintf("f_%026d", 2)}
	if err := g.Arrange(ctx, id, files, map[string]*string{files[1]: &red}); err != nil {
		t.Fatal(err)
	}
	got, err = g.Page(ctx, id, v)
	if err != nil || got.(map[string]any)["version"] == v {
		t.Fatal(got, err)
	}
	card := got.(map[string]any)["group"].(Card)
	if len(card.Covers) != 6 || card.Palette.ColorGroups[0].FileCount != 1 {
		t.Fatal(card)
	}
	if err := g.Viewed(ctx, files[1]); err != nil {
		t.Fatal(err)
	}
	home, err := g.Home(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	last := home.(map[string]any)["lastViewed"].(map[string]any)
	if last["position"] != 1 {
		t.Fatal(last)
	}
	other, err := g.CreateGroup(ctx, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetActive(ctx, other.ID, out.Active); err == nil {
		t.Fatal("accepted another group's configuration")
	}
	undo, err := g.DeleteColor(ctx, red)
	if err != nil || !slices.Equal(undo.FileIDs, files[1:]) || *undo.Index != 0 {
		t.Fatal(undo, err)
	}
	if _, err := g.CreateColor(ctx, *out.Active, undo); err != nil {
		t.Fatal(err)
	}
	if err := g.SavePreference(ctx, id, "board", []byte("[]")); err == nil {
		t.Fatal("accepted array")
	}
	if _, err := g.Page(ctx, "missing", g.session.GroupVersion("missing")); err == nil {
		t.Fatal("nonexistent group returned unchanged")
	}
}
func BenchmarkPage10K(b *testing.B) {
	g, id := galleryFixture(b, 10000)
	if err := g.session.Store.Write(b.Context(), func(tx *sql.Tx) error {
		cfg := newID("cc_")
		if _, err := tx.Exec("INSERT INTO color_configs VALUES(?,?,?,0)", cfg, id, "Palette"); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE groups SET active_config_id=? WHERE id=?", cfg, id); err != nil {
			return err
		}
		for i := range 150 {
			if _, err := tx.Exec("INSERT INTO color_groups(id,config_id,name,color,position) VALUES(?,?,?,'#192939',?)", newID("cg_"), cfg, fmt.Sprint(i), i); err != nil {
				return err
			}
		}
		_, err := tx.Exec("INSERT INTO file_colors SELECT f.seq,c.config_id,c.id FROM files f JOIN color_groups c ON c.position=f.seq%150")
		return err
	}); err != nil {
		b.Fatal(err)
	}
	g.changed(id)
	b.Run("full_JSON_gzip", func(b *testing.B) {
		for b.Loop() {
			page, err := g.Page(b.Context(), id, 0)
			if err != nil {
				b.Fatal(err)
			}
			output, err := json.Marshal(page, json.FormatNilSliceAsNull(true))
			if err != nil {
				b.Fatal(err)
			}
			writer := gzip.NewWriter(io.Discard)
			if _, err := writer.Write(output); err != nil {
				b.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
	version := g.session.GroupVersion(id)
	b.Run("unchanged", func(b *testing.B) {
		for b.Loop() {
			result, err := g.Page(b.Context(), id, version)
			if err != nil || result.(map[string]any)["unchanged"] != true {
				b.Fatal(result, err)
			}
		}
	})
}
