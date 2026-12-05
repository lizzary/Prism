package search

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/indexing/vector"
	"prism/internal/models"
	"prism/internal/settings"
	"prism/internal/tasks"
)

const fixtureModel = "siglip2-base"

func axes(x, y float32) []float32 {
	v := make([]float32, 768)
	v[0], v[1] = x, y
	return v
}

func putVectors(t *testing.T, s *Service, points map[string][]float32) {
	t.Helper()
	if err := s.session.Store.Write(t.Context(), func(tx *sql.Tx) error {
		for hash, v := range points {
			if err := vector.Put(t.Context(), tx, fixtureModel, hash, "today", v); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestVectorDomainUnionAndSelfExclusion(t *testing.T) {
	s := seed(t)
	write(t, s, "UPDATE files SET content_hash='b' WHERE seq=3")
	putVectors(t, s, map[string][]float32{"a": axes(1, 0), "b": axes(.8, .6), "d": axes(-1, 0), "orphan": axes(1, 0)})
	// A repeated index of the same content must keep its original shared vector.
	putVectors(t, s, map[string][]float32{"b": axes(-1, 0)})
	in := Input{Text: "star sky", Domains: Domains{Tags: true, Semantic: true, Similar: true}, Image: "f1"}
	out, err := s.query(t.Context(), in, Result{Terms: split(in.Text)}, vectorQuery{model: fixtureModel, text: vector.Encode(axes(1, 0)), file: in.Image})
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != 2 {
		t.Fatalf("got %d hits: %+v", out.Total, out.Files)
	}
	for i, h := range out.Files {
		if h.File.ID != []string{"f2", "f3"}[i] || math.Abs(h.Score-[]float64{12, 11}[i]) > 1e-4 || h.Similarity == nil || math.Abs(*h.Similarity-.8) > 1e-4 || !slices.Equal(h.Matched, []string{"tags", "semantic", "similar"}) {
			t.Fatalf("hit %d: %+v", i, h)
		}
	}
	out, err = s.query(t.Context(), Input{}, Result{}, vectorQuery{model: fixtureModel, file: "f1"})
	if err != nil || len(out.Files) != 2 || out.Files[0].File.ID != "f3" {
		t.Fatalf("empty-text image query: %+v %v", out, err)
	}
	if err := s.session.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if err := vector.Prune(t.Context(), tx, nil); err != nil {
			return err
		}
		for _, table := range []string{"embeddings", "vec_siglip2_base"} {
			var n int
			if err := tx.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
				return err
			}
			if n != 3 {
				t.Errorf("%s after pruning: %d rows", table, n)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestVectorDomainFileCaps(t *testing.T) {
	s := service(t)
	populate(t, s, 300)
	putVectors(t, s, map[string][]float32{"abc": axes(1, 0)})
	for _, tc := range []struct {
		query       vectorQuery
		total, rows int
	}{
		{vectorQuery{model: fixtureModel, text: vector.Encode(axes(1, 0))}, 200, 180},
		{vectorQuery{model: fixtureModel, file: "f299"}, 90, 90},
	} {
		got, err := s.query(t.Context(), Input{}, Result{}, tc.query)
		if err != nil || got.Total != tc.total || len(got.Files) != tc.rows {
			t.Fatalf("total=%d rows=%d err=%v", got.Total, len(got.Files), err)
		}
		for _, f := range got.Files {
			if f.File.ID == tc.query.file {
				t.Fatal("query returned source file")
			}
		}
	}
}

func TestMissingVectorRepairAndUndoRetention(t *testing.T) {
	s := service(t)
	write(t, s, "INSERT INTO embeddings(model_id,content_hash,built_at) VALUES('siglip2-base','undoable','today')")
	err := s.session.Store.Write(t.Context(), func(tx *sql.Tx) error {
		ctx := t.Context()
		ok, err := vector.Exists(ctx, tx, fixtureModel, "undoable")
		if err != nil {
			return err
		}
		if ok {
			t.Fatal("registry row without payload counted as indexed")
		}
		if err := vector.Put(ctx, tx, fixtureModel, "undoable", "today", axes(1, 0)); err != nil {
			return err
		}
		if err := vector.Prune(ctx, tx, []string{"undoable"}); err != nil {
			return err
		}
		ok, err = vector.Exists(ctx, tx, fixtureModel, "undoable")
		if !ok || err != nil {
			t.Fatal("missing repaired or undoable vector", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestQueryPictureLifecycle(t *testing.T) {
	s := service(t)
	s.scheduler = tasks.New(2, events.New(), nil)
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 12, 8))); err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithCancel(t.Context())
	defer cancel()
	pic, err := s.UploadPicture(t.Context(), life, &body, "C:\\images\\cat.png")
	if err != nil || pic.Name != "cat.png" || !strings.HasPrefix(pic.Token, "q_") {
		t.Fatalf("%+v %v", pic, err)
	}
	preview, err := s.Preview(pic.Token)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(preview))
	if err != nil || cfg.Width != 12 || cfg.Height != 8 {
		t.Fatal(cfg, err)
	}
	_, err = s.UploadPicture(t.Context(), life, strings.NewReader("invalid"), "x")
	if !errors.Is(err, problem{"unsupported", "unsupported media"}) {
		t.Fatalf("bad picture: %v", err)
	}
	cancel()
	if _, err := s.Preview(pic.Token); err == nil {
		t.Fatal("expired preview still accessible")
	}
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(filepath.Join(s.session.Path, "temp", pic.Token)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired file left in temp")
		}
		time.Sleep(time.Millisecond)
	}
}

func populateVectorGallery(b *testing.B, s *Service, model string, v []float32) {
	b.Helper()
	spec, ok := (models.Spec{ID: model}).Embedding()
	if !ok {
		b.Fatal(model)
	}
	write(b, s, `INSERT INTO groups(id,name,position,created_at) VALUES('g','gallery',0,'');
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
		INSERT INTO files(seq,id,group_id,name,stored_name,search_name,kind,ext,width,height,size,content_hash,created_at,imported_at)
		SELECT i,'f'||i,'g','sample','image'||i,'sample','image','png',1,1,1,printf('%064x',i),'','today' FROM n`)
	other := slices.Clone(v)
	for i := range other {
		other[i] = -other[i]
	}
	if err := s.session.Store.Write(b.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(b.Context(), "INSERT INTO embeddings(rowid,model_id,content_hash,built_at) SELECT seq,?,content_hash,'today' FROM files", model); err != nil {
			return err
		}
		_, err := tx.ExecContext(b.Context(), "INSERT INTO "+spec.Table+`(rowid,embedding)
			SELECT rowid, CASE WHEN rowid%2=0 THEN ? ELSE ? END FROM embeddings`, vector.Encode(v), vector.Encode(other))
		return err
	}); err != nil {
		b.Fatal(err)
	}
}

// Measures sqlite-vec retrieval, multi-domain scoring and file materialization
// from a pre-encoded prompt. BenchmarkSemantic100K also runs the native encoder.
func BenchmarkVector100K(b *testing.B) {
	s := service(b)
	v := axes(1, 0)
	populateVectorGallery(b, s, fixtureModel, v)
	query := vectorQuery{model: fixtureModel, text: vector.Encode(v)}
	input := Input{Text: "a cat", Domains: Domains{Semantic: true}}
	for b.Loop() {
		got, err := s.query(b.Context(), input, Result{Terms: split(input.Text)}, query)
		if err != nil || got.Total != 200 || len(got.Files) != 180 {
			b.Fatalf("total=%d, rows=%d: %v", got.Total, len(got.Files), err)
		}
	}
}

// Supply a verified installed model, as for TestRealSemanticSearch. Match and
// mismatch vectors form a deterministic synthetic corpus across 100k hashes.
func BenchmarkSemantic100K(b *testing.B) {
	dir, dep := os.Getenv("PRISM_TEST_MODELS"), os.Getenv("PRISM_TEST_DEPENDENCE")
	if dir == "" || dep == "" {
		b.Skip("set PRISM_TEST_MODELS and PRISM_TEST_DEPENDENCE")
	}
	const model = "siglip2-base-16-224"
	s := service(b)
	bus := events.New()
	s.scheduler = tasks.New(4, bus, nil)
	s.models = models.New(models.Options{Directory: dir, Dependence: dep, Sources: map[string]string{model: "fixture"}, Parallelism: 4, Scheduler: s.scheduler, Bus: bus})
	b.Cleanup(s.models.Close)
	ctx := b.Context()
	if _, err := settings.Initialize(ctx, s.session, nil); err != nil {
		b.Fatal(err)
	}
	if _, err := settings.Patch(ctx, s.session, []byte(`{"gpu":false}`)); err != nil {
		b.Fatal(err)
	}
	if _, err := settings.SelectModel(ctx, s.session, "embedding", model); err != nil {
		b.Fatal(err)
	}
	s.models.SetSelection("", model)
	input := Input{Text: "一只猫", Domains: Domains{Semantic: true}}
	var embedding []float32
	if err := s.models.WithModel(ctx, model, false, func(m *models.Session) error {
		var err error
		embedding, err = m.Text(ctx, input.Text)
		return err
	}); err != nil {
		b.Fatal(err)
	}
	populateVectorGallery(b, s, model, embedding)
	for b.Loop() {
		got, err := s.Query(ctx, input)
		if err != nil || got.Total != 200 || len(got.Files) != 180 {
			b.Fatalf("total=%d, rows=%d: %v", got.Total, len(got.Files), err)
		}
	}
}
