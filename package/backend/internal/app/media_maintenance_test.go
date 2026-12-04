package app

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prism/internal/gallery"
)

func TestOpeningPrunesAndRepairsPreviews(t *testing.T) {
	c := newGalleryClient(t)
	var card gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "paint"}, 200, &card)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if result := c.upload(card.ID, []string{"gray.png"}, [][]byte{buf.Bytes()}, false); result.Added != 1 {
		t.Fatal(result)
	}
	a := c.app
	root := a.session.Path
	var hash string
	if err := a.session.Store.Write(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("UPDATE files SET tone=NULL RETURNING content_hash").Scan(&hash)
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.closeGallery(t.Context()); err != nil {
		t.Fatal(err)
	}
	shard := filepath.Join(root, "cache", "previews", hash[:2])
	if err := os.Remove(filepath.Join(shard, hash+"-low.jpg")); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(shard, hash[:2]+strings.Repeat("a", 62)+"-high.jpg")
	user := filepath.Join(shard, "private.jpg")
	for _, name := range []string{orphan, user} {
		if err := os.WriteFile(name, []byte("user file"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.attach(t.Context(), root, nil); err != nil {
		t.Fatal(err)
	}
	<-a.maintenanceDone
	var tone string
	if err := a.session.Store.Read(t.Context(), func(tx *sql.Tx) error { return tx.QueryRow("SELECT tone FROM files").Scan(&tone) }); err != nil || tone != "#000000" {
		t.Fatal(tone, err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("orphan remains", err)
	}
	for _, name := range []string{user, filepath.Join(shard, hash+"-low.jpg")} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
}
