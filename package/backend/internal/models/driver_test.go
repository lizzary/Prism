package models

import (
	"image"
	"image/color"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"prism/internal/engine"
)

func TestPublicFileInventory(t *testing.T) {
	expected := []int{3, 3, 2, 3, 3, 3, 150}
	specs := Catalog()
	if len(specs) != len(expected) {
		t.Fatal(len(specs))
	}
	for i, s := range specs {
		if len(s.Files) != expected[i] || s.Size() == 0 {
			t.Fatalf("%s has %d files, size %d", s.ID, len(s.Files), s.Size())
		}
		seen := map[string]bool{}
		for _, f := range s.Files {
			if seen[f.Path] || f.Size <= 0 || (len(f.SHA256) != 64 && len(f.GitBlob) != 40) {
				t.Fatalf("invalid %s file: %+v", s.ID, f)
			}
			seen[f.Path] = true
		}
	}
}

func TestPixelLayoutAndPadding(t *testing.T) {
	// Non-zero bounds exercise cropping and aspect-preserving resize.
	img := image.NewNRGBA(image.Rect(10, 20, 14, 22))
	for y := 20; y < 22; y++ {
		for x := 10; x < 14; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	p := driverProfile{size: 4, resize: "pad", std: [3]float32{1, 1, 1}, fill: color.NRGBA{A: 255}, background: color.NRGBA{R: 255, G: 255, B: 255, A: 255}}
	x, err := p.prepare(img)
	if err != nil || len(x) != 48 {
		t.Fatal(x, err)
	}
	if x[0] != 0 || x[4] != 1 || x[12] != 0 || x[20] != 0 || x[36] != 0 {
		t.Fatalf("unexpected RGB padding %v", x)
	}
	p.nhwc, p.bgr = true, true
	x, err = p.prepare(img)
	if err != nil || x[12] != 0 || x[13] != 0 || x[14] != 1 {
		t.Fatalf("unexpected BGR %v, %v", x, err)
	}
}

func TestEmbeddingDistanceConversion(t *testing.T) {
	large, ok := (Spec{ID: "siglip2-large"}).Embedding()
	if !ok || large.Dimension != 1024 || large.Table != "vec_siglip2_large" {
		t.Fatal(large)
	}
	if score, keep := large.Similarity(0.875, false); score != 0.125 || !keep {
		t.Fatal(score, keep)
	}
	if _, keep := large.Similarity(0.875, true); keep {
		t.Fatal("unexpected image match")
	}
	if _, keep := large.Similarity(1.125, false); keep {
		t.Fatal("unexpected negative cosine match")
	}
}

func TestDriverTagThresholdsAndEmbedding(t *testing.T) {
	p := driverProfile{logits: true}
	row := make([]float32, 70)
	for i := range row {
		row[i] = float32(i) / 10
		p.labels = append(p.labels, label{"tag", 0.5})
	}
	p.labels[69].threshold = 1
	tags, err := p.tags(row)
	if err != nil || len(tags) != 64 || !slices.IsSortedFunc(tags, func(a, b Tag) int {
		if a.Confidence > b.Confidence {
			return -1
		}
		if a.Confidence < b.Confidence {
			return 1
		}
		return 0
	}) {
		t.Fatal(tags, err)
	}
	if tags[0].Confidence != float32(1/(1+math.Exp(-float64(row[68])))) {
		t.Fatal(tags[0])
	}
	v, err := normalize([]float32{3, 4})
	if err != nil || !slices.Equal(v, []float32{0.6, 0.8}) {
		t.Fatal(v, err)
	}
	if _, err := normalize([]float32{0, 0}); err == nil {
		t.Fatal("accepted zero embedding")
	}
	ports := []engine.Port{{Name: "logits", Shape: []int64{-1, 70}, Type: "float32"}, {Name: "prediction", Shape: []int64{-1, 70}, Type: "float32"}}
	if i, err := selectOutput(ports, 70, "prediction", "logits"); err != nil || i != 1 {
		t.Fatal(i, err)
	}
}

func TestGemmaReferenceVectors(t *testing.T) {
	path := os.Getenv("PRISM_TEST_TOKENIZER")
	if path == "" {
		t.Skip("set PRISM_TEST_TOKENIZER to a catalog Gemma tokenizer.json")
	}
	tok, err := loadGemma(path)
	if err != nil {
		t.Fatal(err)
	}
	// HF tokenizers 0.22.2, on both pinned tokenizer.json files.
	for _, c := range []struct {
		text      string
		canonical bool
		want      []int64
	}{
		{"A CAT", true, []int64{235250, 4401, 1}},
		{"一只猫", true, []int64{88015, 236985, 1}},
		{"城市夜景", false, []int64{29450, 201249, 1}},
		{"CITY, NIGHT!", true, []int64{8918, 3354, 1}},
		{"CITY, NIGHT!", false, []int64{8918, 235269, 3354, 235341, 1}},
		{"Mixed 中文 ★", false, []int64{43631, 102546, 53323, 1}},
		{"🚴‍♀️", true, []int64{246368, 67292, 1}},
		{"ɑ𝛑", false, []int64{240527, 457, 374, 372, 362, 1}},
		{"a  <pad> Cat", false, []int64{235250, 139, 0, 4401, 1}},
	} {
		ids, mask := tok.encode(c.text, c.canonical)
		if !slices.Equal(ids[:len(c.want)], c.want) {
			t.Errorf("%q: %v, want %v", c.text, ids, c.want)
		}
		for i := range ids {
			if (mask[i] == 1) != (i < len(c.want)) || (i >= len(c.want) && ids[i] != 0) {
				t.Fatalf("padding %q: %v %v", c.text, ids, mask)
			}
		}
	}
	ids, mask := tok.encode(strings.Repeat(" a cat", 64), true)
	if ids[63] != 1 || mask[63] != 1 {
		t.Fatal("EOS truncated")
	}
}
