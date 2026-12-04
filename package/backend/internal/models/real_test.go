//go:build models

package models

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Run against the installed exports and a cat picture. A selected subtest
// requires all of its artifacts, so an incomplete installation fails loudly.
func TestRealModels(t *testing.T) {
	root, dep, cat := os.Getenv("PRISM_TEST_MODELS"), os.Getenv("PRISM_TEST_DEPENDENCE"), os.Getenv("PRISM_TEST_CAT")
	if root == "" || dep == "" || cat == "" {
		t.Skip("set PRISM_TEST_MODELS, PRISM_TEST_DEPENDENCE and PRISM_TEST_CAT")
	}
	f, err := os.Open(cat)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range Catalog() {
		t.Run(spec.ID, func(t *testing.T) {
			d, err := OpenDriver(spec, filepath.Join(root, spec.ID), dep, os.Getenv("PRISM_TEST_GPU") == "1", 4)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := d.Close(); err != nil {
					t.Error(err)
				}
			}()
			pixels, err := d.Prepare(img)
			if err != nil {
				t.Fatal(err)
			}
			batch, err := d.Images(t.Context(), [][]float32{pixels})
			if err != nil {
				t.Fatal(err)
			}
			if len(batch) != 1 {
				t.Fatal("expected one image result")
			}
			if spec.Kind == "tagging" {
				tags := batch[0].Tags
				if len(tags) == 0 || len(tags) > 64 {
					t.Fatalf("unexpected tag count %d", len(tags))
				}
				found := false
				for i, tag := range tags {
					if tag.Confidence < 0 || tag.Confidence > 1 || (i > 0 && tag.Confidence > tags[i-1].Confidence) {
						t.Fatal(tags)
					}
					switch strings.ToLower(tag.Name) {
					case "cat", "kitten", "tabby", "animal", "animal_focus":
						found = true
					}
				}
				t.Logf("highest scores: %v", tags[:min(5, len(tags))])
				if !found {
					t.Fatalf("expected cat or animal in %v", tags)
				}
				return
			}
			dim := 768
			if spec.ID == "siglip2-large" {
				dim = 1024
			}
			v := batch[0].Vector
			if len(v) != dim {
				t.Fatalf("got %d dimensions, expected %d", len(v), dim)
			}
			dot := func(a, b []float32) float64 {
				var x float64
				for i := range a {
					x += float64(a[i]) * float64(b[i])
				}
				return x
			}
			if math.Abs(dot(v, v)-1) > 1e-4 {
				t.Fatal("image vector must have unit norm")
			}
			var scores []float64
			for _, prompt := range []string{"一只猫", "城市夜景"} {
				vec, err := d.Text(t.Context(), prompt)
				if err != nil {
					t.Fatal(err)
				}
				if len(vec) != dim || math.Abs(dot(vec, vec)-1) > 1e-4 {
					t.Fatal("invalid text vector")
				}
				scores = append(scores, dot(v, vec))
			}
			t.Logf("cosine similarity for cat / city: %.4f / %.4f", scores[0], scores[1])
			if !(scores[0] > scores[1]) {
				t.Fatal("image should rank the matching caption first")
			}
		})
	}
}
