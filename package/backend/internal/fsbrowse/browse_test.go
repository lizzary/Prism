package fsbrowse

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestListAndCreate(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"album10", "Album2", "folder?"} {
		if _, err := Create(t.Context(), root, name); err != nil {
			t.Fatal(err)
		}
	}
	older := time.Now().Add(-time.Hour)
	for _, name := range []string{filepath.Join("Album2", "prism.db"), "one.JPG", "two.jpg", "note.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("prism"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(root, "one.JPG"), older, older); err != nil {
		t.Fatal(err)
	}
	listing, err := List(t.Context(), root, []string{".JpG"})
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Folders) != 3 || listing.Folders[0].Name != "Album2" || !listing.Folders[0].HasDatabase || listing.Folders[1].HasDatabase || listing.Folders[2].Name != "folder" {
		t.Fatalf("folders %+v", listing.Folders)
	}
	if len(listing.Files) != 2 || listing.Files[0].Name != "two.jpg" || listing.Files[1].Size != 5 {
		t.Fatalf("files %+v", listing.Files)
	}
	if listing.Parent == nil || *listing.Parent != filepath.Dir(listing.Path) {
		t.Fatal(listing.Parent, listing.Path)
	}
	if _, err := Create(t.Context(), root, "folder"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), root, ".."); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := List(t.Context(), filepath.Join(root, "missing"), nil); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), ".", "test"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := List(ctx, root, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	listing, err = List(t.Context(), root, nil)
	if err != nil || len(listing.Files) != 0 {
		t.Fatal(err, listing.Files)
	}
}

func TestRootsAndNames(t *testing.T) {
	locations, err := Roots(t.Context())
	if err != nil || len(locations.Roots) == 0 {
		t.Fatal(locations, err)
	}
	for _, loc := range locations.Roots {
		if !filepath.IsAbs(loc.Path) {
			t.Fatal(loc)
		}
	}
	for input, want := range map[string]string{"CON": "CON_", "nul.foo": "nul_.foo", "..": "", "a / b:*?": "a  b", "<OK>. ": "OK", " LPT1.log ": "LPT1_.log"} {
		if got := cleanName(input); got != want {
			t.Fatalf("cleanName(%q)=%q", input, got)
		}
	}
	items := []string{"x" + strings.Repeat("9", 100), "x20", "X2", "x0001"}
	slices.SortFunc(items, naturalOrder)
	if items[0] != "x0001" || items[1] != "X2" || items[2] != "x20" {
		t.Fatal(items)
	}
}
