//go:build models

package search

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/png"
	"log/slog"
	"math"
	"os"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/gallery"
	"prism/internal/indexing"
	"prism/internal/ingest"
	"prism/internal/media"
	"prism/internal/models"
	"prism/internal/settings"
	"prism/internal/tasks"
)

// Exercise the production upload and reindex paths with the installed weights.
// The matching text and picture must retrieve the cat ahead of a blank image.
func TestRealSemanticSearch(t *testing.T) {
	root, dep, cat := os.Getenv("PRISM_TEST_MODELS"), os.Getenv("PRISM_TEST_DEPENDENCE"), os.Getenv("PRISM_TEST_CAT")
	if root == "" || dep == "" || cat == "" {
		t.Skip("set PRISM_TEST_MODELS, PRISM_TEST_DEPENDENCE and PRISM_TEST_CAT")
	}
	const model = "siglip2-base-16-224"
	ctx := t.Context()
	s := service(t)
	bus := events.New()
	s.gallery = gallery.New(s.session, bus)
	s.scheduler = tasks.New(2, bus, nil)
	s.models = models.New(models.Options{Directory: root, Dependence: dep, Sources: map[string]string{model: "fixture"}, Parallelism: 2, Scheduler: s.scheduler, Bus: bus})
	t.Cleanup(s.models.Close)
	if !s.models.Ready(model) {
		t.Fatal("expected an installed SigLIP 2 Base/16-224 with manifest.json")
	}
	if _, err := settings.Initialize(ctx, s.session, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Patch(ctx, s.session, []byte(`{"gpu":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SelectModel(ctx, s.session, "embedding", model); err != nil {
		t.Fatal(err)
	}
	s.models.SetSelection("", model)
	m := media.New(ctx, s.session.Path, dep)
	idx, err := indexing.New(ctx, s.session, s.gallery, m, s.models, s.scheduler, bus, 2, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	pipeline := ingest.New(s.session, s.gallery, m, idx, s.scheduler, bus, slog.Default())
	t.Cleanup(func() {
		if err := s.scheduler.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
		pipeline.Wait()
		idx.Close()
	})
	group, err := s.gallery.CreateGroup(ctx, "Pictures")
	if err != nil {
		t.Fatal(err)
	}
	checkCaps := func(want string) {
		t.Helper()
		caps, err := s.Capabilities(ctx)
		if err != nil || caps["semantic"].Reason != want || caps["similar"].Available != (want == "") {
			t.Fatal(caps, err)
		}
	}
	checkCaps("noIndex")
	wait := func(id string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			for _, task := range s.scheduler.Snapshot() {
				if task.ID == id && task.FinishedAt != nil {
					if task.State != "done" {
						t.Fatalf("task failed: %+v", task)
					}
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("timed out waiting for", id)
	}
	upload := func(name string, data []byte) string {
		t.Helper()
		manifest, err := pipeline.Upload(ctx, group.ID, []ingest.Entry{{Name: name, Size: int64(len(data)), Type: "image/png"}})
		if err != nil || len(manifest.Accepted) != 1 {
			t.Fatal(manifest, err)
		}
		if err = pipeline.Receive(ctx, manifest.TaskID, manifest.Accepted[0].Slot, bytes.NewReader(data), nil); err != nil {
			t.Fatal(err)
		}
		wait(manifest.TaskID)
		if err := idx.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		var id string
		err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "SELECT id FROM files WHERE stored_name=? AND group_id=?", name, group.ID).Scan(&id)
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	catFile, err := os.ReadFile(cat)
	if err != nil {
		t.Fatal(err)
	}
	catID := upload("cat.png", catFile)
	if n := idx.Overview().Kinds["embedding"].Done; n != 1 {
		t.Fatalf("upload generated %d embedding records, expected one", n)
	}
	checkCaps("")
	if _, err := settings.Patch(ctx, s.session, []byte(`{"indexing":{"upload":{"on":false}}}`)); err != nil {
		t.Fatal(err)
	}
	var blank bytes.Buffer
	if err = png.Encode(&blank, image.NewRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	blankID := upload("blank.png", blank.Bytes())
	if n := idx.Overview().Kinds["embedding"].Missing; n != 1 {
		t.Fatalf("expected the second image to await reindex, missing=%d", n)
	}
	job, err := idx.Reindex([]string{blankID}, []string{"embedding"})
	if err != nil {
		t.Fatal(err)
	}
	wait(job.TaskID)
	if n := idx.Overview().Kinds["embedding"].Done; n != 2 {
		t.Fatalf("expected both embeddings after reindex, got %d", n)
	}
	result, err := s.Query(ctx, Input{Text: "一只猫", Domains: Domains{Semantic: true}})
	if err != nil || len(result.Files) == 0 || result.Files[0].File.ID != catID {
		t.Fatal(result, err)
	}
	t.Logf("caption ranked cat first, cosine %.4f", *result.Files[0].Similarity)
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	pic, err := s.UploadPicture(ctx, life, bytes.NewReader(catFile), "cat.png")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		result, err = s.Query(ctx, Input{Image: pic.Token, Domains: Domains{Similar: true}})
		if err != nil || len(result.Files) == 0 || result.Files[0].File.ID != catID || math.Abs(*result.Files[0].Similarity-1) > 1e-4 {
			t.Fatal(result, err)
		}
	}
	result, err = s.Query(ctx, Input{Image: catID, Domains: Domains{Similar: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Files {
		if f.File.ID == catID {
			t.Fatal("found source file in image search")
		}
	}
}
