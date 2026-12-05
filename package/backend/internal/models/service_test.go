package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"prism/internal/engine"
	"prism/internal/events"
	"prism/internal/tasks"
)

func sampleSpec(id, kind, body string) Spec {
	h := sha256.Sum256([]byte(body))
	return Spec{ID: id, Kind: kind, Name: id, Files: []File{{Path: "weights/model.onnx", Size: int64(len(body)), SHA256: hex.EncodeToString(h[:])}}}
}

func harness(t *testing.T, specs []Spec, sources map[string]string, complete func(string, string) error) *Service {
	t.Helper()
	bus := events.New()
	scheduler := tasks.New(2, bus, nil)
	s := newService(Options{Directory: t.TempDir(), Sources: sources, Bus: bus, Scheduler: scheduler, Downloaded: complete}, specs)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := scheduler.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		s.Close()
	})
	return s
}

func waitForTask(t *testing.T, s *Service, id string) tasks.Task {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		for _, v := range s.opts.Scheduler.Snapshot() {
			if v.ID == id && v.FinishedAt != nil {
				return v
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("task did not finish", id)
	return tasks.Task{}
}
func downloadTask(t *testing.T, s *Service, id string, again bool) tasks.Task {
	t.Helper()
	job, err := s.Download(id, again)
	if err != nil {
		t.Fatal(err)
	}
	return waitForTask(t, s, job)
}

func TestVerifiedInstallAndRedownload(t *testing.T) {
	const body = "test weights"
	spec := sampleSpec("sample", "tagging", body)
	spec.Files = append(spec.Files, File{Path: "tags.txt", Size: 6, GitBlob: "ce013625030ba8dba906f756967f9e9ca394464a"})
	var bad bool
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected authorization header")
		}
		if r.URL.Path == "/revision/tags.txt" {
			io.WriteString(w, "hello\n")
			return
		}
		if r.URL.Path != "/revision/weights/model.onnx" {
			t.Errorf("unexpected request %s", r.URL)
		}
		mu.Lock()
		defer mu.Unlock()
		if bad {
			io.WriteString(w, strings.Repeat("x", len(body)))
			return
		}
		io.WriteString(w, body)
	}))
	defer server.Close()
	installComplete := make(chan struct{})
	allowActivation := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(allowActivation) }) }
	defer release()
	var svc *Service
	svc = harness(t, []Spec{spec}, map[string]string{spec.ID: server.URL + "/revision"}, func(id, kind string) error {
		if !svc.Ready(id) || kind != "tagging" {
			return errors.New("installed model unavailable during activation")
		}
		close(installComplete)
		<-allowActivation
		svc.SetSelection(id, "")
		return nil
	})
	firstID, err := svc.Download(spec.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-installComplete:
	case <-time.After(4 * time.Second):
		t.Fatal("install did not reach activation")
	}
	if err := svc.opts.Scheduler.Cancel(firstID); !errors.Is(err, tasks.ErrConflict) {
		t.Fatal("cancellation accepted after files were committed", err)
	}
	release()
	first := waitForTask(t, svc, firstID)
	if first.State != "done" || !svc.List().List[0].InUse {
		t.Fatalf("first install %+v %+v", first, svc.List())
	}
	dir := filepath.Join(svc.opts.Directory, spec.ID)
	if !checkManifest(dir, spec) {
		t.Fatal("installation not recognized on restart")
	}
	if _, err := svc.Download(spec.ID, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate download %v", err)
	}
	mu.Lock()
	bad = true
	mu.Unlock()
	failed := downloadTask(t, svc, spec.ID, true)
	if failed.Error == nil || failed.Error.Code != "checksum" || svc.Ready(spec.ID) {
		t.Fatalf("bad redownload %+v %+v", failed, svc.List())
	}
	if children, err := os.ReadDir(svc.opts.Directory); err != nil || len(children) > 0 {
		t.Fatalf("partial or stale files left: %v %v", children, err)
	}
}

func TestDownloadFailuresAndQueuedCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/404") {
			http.NotFound(w, r)
			return
		}
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	a, b, c := sampleSpec("a", "tagging", "1"), sampleSpec("b", "embedding", "2"), sampleSpec("c", "tagging", "3")
	s := harness(t, []Spec{a, b, c}, map[string]string{"a": server.URL, "b": server.URL + "/404"}, nil)
	job, err := s.Download("a", false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP request never started")
	}
	queued, err := s.Download("b", false)
	if err != nil {
		t.Fatal(err)
	}
	if p := s.List().List[1].Progress; p == nil || !p.Queued {
		t.Fatal("queued status absent", p)
	}
	if err = s.opts.Scheduler.Cancel(queued); err != nil {
		t.Fatal(err)
	}
	if task := downloadTask(t, s, "c", false); task.Error == nil || task.Error.Code != "noSource" {
		t.Fatal(task)
	}
	if err = s.opts.Scheduler.Cancel(job); err != nil {
		t.Fatal(err)
	}
	if v := waitForTask(t, s, job); v.State != "canceled" {
		t.Fatal(v)
	}
	if children, err := os.ReadDir(s.opts.Directory); err != nil || len(children) > 0 {
		t.Fatalf("files after cancel %v %v", children, err)
	}
	for i := 0; i < 100 && s.List().List[1].Progress != nil; i++ {
		time.Sleep(time.Millisecond)
	}
	v := downloadTask(t, s, "b", false)
	if v.Error == nil || v.Error.Code != "network" || v.Error.Status != 404 || !strings.HasSuffix(v.Error.URL, "/404/weights/model.onnx") {
		t.Fatalf("missing HTTP failure details %+v", v.Error)
	}
}

type fixtureDriver struct {
	mu      sync.Mutex
	batches []int
	closed  chan struct{}
}

func (*fixtureDriver) Prepare(image.Image) ([]float32, error) { return nil, nil }
func (*fixtureDriver) BatchSize() int                         { return 4 }
func (d *fixtureDriver) Images(_ context.Context, p [][]float32) ([]Result, error) {
	d.mu.Lock()
	d.batches = append(d.batches, len(p))
	d.mu.Unlock()
	r := make([]Result, len(p))
	for i := range p {
		r[i].Vector = p[i]
	}
	return r, nil
}
func (*fixtureDriver) Text(context.Context, string) ([]float32, error) { return []float32{1}, nil }
func (d *fixtureDriver) Close() error                                  { close(d.closed); return nil }

func TestModelListTracksGPUProviderFailureAndRecovery(t *testing.T) {
	spec := sampleSpec("s", "embedding", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "1") }))
	defer server.Close()
	s := harness(t, []Spec{spec}, map[string]string{"s": server.URL}, nil)
	if task := downloadTask(t, s, "s", false); task.State != "done" {
		t.Fatal(task)
	}
	s.SetGPUName("Display adapter")
	s.SetSelection("", "s")
	s.open = func(Spec, string, string, bool, int) (inferenceDriver, error) { return nil, engine.ErrGPUUnavailable }
	work := func(*Session) error { return nil }
	if err := s.WithModel(t.Context(), "s", true, work); !errors.Is(err, engine.ErrGPUUnavailable) {
		t.Fatal(err)
	}
	if m := s.List().List[0]; !m.InUse || m.State != "ready" || m.Reason != "gpuUnavailable" {
		t.Fatal(m)
	}
	s.open = func(Spec, string, string, bool, int) (inferenceDriver, error) {
		return &fixtureDriver{closed: make(chan struct{})}, nil
	}
	if err := s.WithModel(t.Context(), "s", true, work); err != nil {
		t.Fatal(err)
	}
	if m := s.List().List[0]; m.Reason != "" {
		t.Fatal(m)
	}
}

func TestConcurrentInferenceAndIdleUnload(t *testing.T) {
	spec := sampleSpec("s", "embedding", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "1") }))
	defer server.Close()
	s := harness(t, []Spec{spec}, map[string]string{"s": server.URL}, nil)
	if task := downloadTask(t, s, "s", false); task.State != "done" {
		t.Fatal(task)
	}
	d := &fixtureDriver{closed: make(chan struct{})}
	s.idle = 50 * time.Millisecond
	s.open = func(Spec, string, string, bool, int) (inferenceDriver, error) { return d, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	start := make(chan struct{})
	ready := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			err := s.WithModel(ctx, "s", false, func(session *Session) error {
				ready <- struct{}{}
				select {
				case <-start:
				case <-ctx.Done():
					return ctx.Err()
				}
				out, err := session.Images(ctx, [][]float32{{float32(i)}})
				if err == nil && (len(out) != 1 || len(out[0].Vector) != 1 || out[0].Vector[0] != float32(i)) {
					t.Errorf("response routed to wrong input: %v", out)
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	for range 4 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("could not borrow concurrent sessions")
		}
	}
	close(start)
	wg.Wait()
	d.mu.Lock()
	batched := false
	for _, n := range d.batches {
		if n > 1 {
			batched = true
		}
	}
	d.mu.Unlock()
	if !batched {
		t.Fatal("simultaneous inputs were not batched")
	}
	select {
	case <-d.closed:
	case <-ctx.Done():
		t.Fatal("idle model not released")
	}
}

func TestDownloadBypassesBusyWorkSlotsAndDeleteUnloads(t *testing.T) {
	spec := sampleSpec("catalog-id", "embedding", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "1") }))
	defer server.Close()
	s := harness(t, []Spec{spec}, map[string]string{spec.ID: server.URL}, nil)
	release := make(chan struct{})
	occupied := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			s.opts.Scheduler.Unit(context.Background(), func() error {
				occupied <- struct{}{}
				<-release
				return nil
			})
		})
	}
	defer func() { close(release); wg.Wait() }()
	<-occupied
	<-occupied
	if task := downloadTask(t, s, spec.ID, false); task.State != "done" {
		t.Fatal(task)
	}

	d := &fixtureDriver{closed: make(chan struct{})}
	s.open = func(Spec, string, string, bool, int) (inferenceDriver, error) { return d, nil }
	err := s.WithModel(context.Background(), spec.ID, false, func(*Session) error {
		items := s.Loaded()
		if len(items) != 1 || items[0].Name != spec.Name || items[0].Kind != spec.Kind || items[0].Device != "CPU" || items[0].LastUsed.IsZero() {
			t.Fatalf("loaded snapshot %+v", items)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(spec.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.closed:
	default:
		t.Fatal("deleted model still open")
	}
	if s.Ready(spec.ID) || len(s.Loaded()) != 0 {
		t.Fatal("deleted model still present")
	}
	if _, err := os.Stat(filepath.Join(s.opts.Directory, spec.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("model directory still present: %v", err)
	}
}
