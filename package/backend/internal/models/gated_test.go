package models

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMirroredTaggerMetadata(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("preprocess.json", `{"test":[{"type":"normalize","mean":[0.485,0.456,0.406],"std":[0.229,0.224,0.225]}]}`)
	write("selected_tags.csv", "name,category,best_threshold\ncat,0,0.5\nkitten,0,0.7\n")
	p, err := gatedProfile(gatedSpecs()[1], dir)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := p.tags([]float32{0.5, 0.69})
	if err != nil || len(tags) != 1 || tags[0].Name != "cat" || p.size != 448 || p.fill.R != 255 {
		t.Fatal(tags, p.size, err)
	}
	write("config.json", `{"tags":["cat","kitten"],"tags_split":[["general",1],["character",1]],"category_best_threshold":{"general":0.17,"character":0.27}}`)
	p, err = gatedProfile(gatedSpecs()[0], dir)
	if err != nil {
		t.Fatal(err)
	}
	tags, err = p.tags([]float32{0.25, 0.25})
	if err != nil || len(tags) != 1 || tags[0].Name != "cat" || p.size != 1008 || p.fill.R != 0 {
		t.Fatal(tags, p.size, err)
	}
}
