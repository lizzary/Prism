package httpapi

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prism/internal/events"
	"prism/internal/tasks"
)

type testApplication struct {
	Application
	bus               *events.Bus
	scheduler         *tasks.Scheduler
	stopping          chan struct{}
	locked, switching bool
	info              any
	failInfo          bool
}

func (a *testApplication) Info() any {
	if a.failInfo {
		panic("private detail")
	}
	return a.info
}
func (a *testApplication) Switching() bool  { return a.switching }
func (a *testApplication) MCPEnabled() bool { return false }
func (a *testApplication) Resources(context.Context) (*Resources, func(), error) {
	return nil, nil, errors.New("no gallery")
}
func (a *testApplication) PasswordEnabled() bool    { return a.locked }
func (a *testApplication) SessionValid(string) bool { return false }
func (a *testApplication) Settings(context.Context) (any, error) {
	return map[string]string{"theme": "dark"}, nil
}
func (a *testApplication) PatchSettings(_ context.Context, p []byte) (any, error) {
	var settings map[string]any
	if err := json.Unmarshal(p, &settings); err != nil {
		return nil, err
	}
	a.bus.Publish("settings", settings)
	return settings, nil
}

func handler(t *testing.T, dir string) (http.Handler, *testApplication) {
	t.Helper()
	bus := events.New()
	app := &testApplication{bus: bus, info: map[string]string{"version": "test"}, stopping: make(chan struct{})}
	settings, _ := app.Settings(t.Context())
	bus.Publish("settings", settings)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	frontend := OpenFrontend(dir)
	t.Cleanup(func() {
		if err := frontend.Close(); err != nil {
			t.Error(err)
		}
	})
	app.scheduler = tasks.New(2, bus, log)
	return New(app, bus, app.scheduler, frontend, false, log, app.stopping), app
}

func request(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(method, "http://localhost:6170"+path, strings.NewReader(body))
	for k, v := range headers {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	h.ServeHTTP(rec, r)
	return rec
}

func TestEndpointsAndGuards(t *testing.T) {
	dir := t.TempDir()
	h, app := handler(t, dir)
	folderBody, _ := json.Marshal(map[string]string{"parent": dir, "name": "new folder"})
	cases := []struct {
		method, path, body string
		headers            map[string]string
		status             int
		contains           string
	}{
		{"GET", "/api/info", "", nil, 200, `"version":"test"`},
		{"GET", "/api/settings", "", nil, 200, `"theme":"dark"`},
		{"PATCH", "/api/settings", `{"theme":"light"}`, map[string]string{"Origin": "http://localhost:6170"}, 200, `"theme":"light"`},
		{"GET", "/api/tasks", "", nil, 200, "[]"},
		{"POST", "/api/tasks/absent/cancel", "", nil, 404, `"code":"notFound"`},
		{"DELETE", "/api/tasks/history", "", nil, 204, ""},
		{"GET", "/api/fs/roots", "", nil, 200, "{"},
		{"POST", "/api/fs/folders", string(folderBody), nil, 200, "new folder"},
		{"POST", "/api/fs/folders", string(folderBody), nil, 409, `"code":"conflict"`},
		{"GET", "/api/info", "", map[string]string{"Host": "unrecognized.invalid:6170"}, 403, `"code":"forbidden"`},
		{"PATCH", "/api/settings", "{}", map[string]string{"Origin": "http://localhost:5191"}, 403, `"code":"forbidden"`},
		{"PATCH", "/api/settings", `null`, nil, 400, `"code":"invalid"`},
		{"PATCH", "/api/settings", `{"a":0,"a":1}`, nil, 400, `"code":"invalid"`},
		{"POST", "/api/info", "", nil, 405, `"code":"invalid"`},
		{"GET", "/api/no-such-endpoint", "", nil, 404, `"code":"notFound"`},
		{"GET", "/", "", nil, 200, "API-only"},
	}
	for _, c := range cases {
		resp := request(h, c.method, c.path, c.body, c.headers)
		if resp.Code != c.status || !strings.Contains(resp.Body.String(), c.contains) {
			t.Errorf("%s %s: %d %s", c.method, c.path, resp.Code, resp.Body.String())
		}
	}
	resp := request(h, "PATCH", "/api/settings", strings.Repeat(" ", 8<<20)+"{}", nil)
	if resp.Code != 400 {
		t.Errorf("oversized body returned %d", resp.Code)
	}
	app.locked = true
	if resp := request(h, "GET", "/api/fs/roots", "", nil); resp.Code != 401 {
		t.Errorf("locked returned %d", resp.Code)
	}
	app.locked = false
	app.switching = true
	if resp := request(h, "GET", "/api/tasks", "", nil); resp.Code != 503 {
		t.Errorf("switching returned %d", resp.Code)
	}
	app.switching = false
	app.failInfo = true
	if resp := request(h, "GET", "/api/info", "", nil); resp.Code != 500 || strings.Contains(resp.Body.String(), "private") {
		t.Errorf("panic response: %d %s", resp.Code, resp.Body.String())
	}
}

func TestGzipAndFrontend(t *testing.T) {
	dir := t.TempDir()
	for _, subdir := range []string{"assets", "fonts"} {
		if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"index.html":                         "<html>Prism</html>",
		"assets/bundle-Ab01xy67.js":          "export default 1",
		"fonts/PlusJakartaSans-Variable.ttf": "font",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h, app := handler(t, dir)
	app.info = strings.Repeat("x", 1500)
	rec := request(h, "GET", "/api/info", "", map[string]string{"Accept-Encoding": "gzip"})
	z, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != fmt.Sprintf("%q", app.info) {
		t.Error("incomplete compressed response")
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if rec := request(h, "GET", "/api/info", "", map[string]string{"Accept-Encoding": "*, gzip;q=0"}); rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("gzip refusal ignored")
	}
	for _, c := range []struct {
		path            string
		status          int
		contains, cache string
	}{
		{"/", 200, "Prism", "no-store"},
		{"/assets/bundle-Ab01xy67.js", 200, "export default", "immutable"},
		{"/fonts/PlusJakartaSans-Variable.ttf", 200, "font", "no-cache"},
		{"/no-such-route", 404, "notFound", "no-store"},
		{"/../config.toml", 404, "notFound", "no-store"},
	} {
		rec := request(h, "GET", c.path, "", nil)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.contains) || !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: %d %s %s", c.path, rec.Code, rec.Header(), rec.Body.String())
		}
	}
	if err := os.Remove(filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	if rec := request(h, "GET", "/", "", nil); !strings.Contains(rec.Body.String(), "API-only") {
		t.Error("missing installed index was not handled")
	}
}

func TestEventsReconnectAndUpdate(t *testing.T) {
	h, app := handler(t, t.TempDir())
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	connect := func() (*bufio.Reader, io.Closer) {
		r, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatal(resp.Header)
		}
		return bufio.NewReader(resp.Body), resp.Body
	}
	check := func(reader *bufio.Reader, topic, data string) {
		t.Helper()
		var lines []string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if line == "\n" {
				break
			}
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
		if len(lines) != 2 || lines[0] != "event: "+topic || lines[1] != "data: "+data {
			t.Fatalf("unexpected SSE frame: %q", lines)
		}
	}
	first, closer := connect()
	defer closer.Close()
	check(first, "tasks", "[]")
	check(first, "settings", `{"theme":"dark"}`)
	if resp := request(h, "PATCH", "/api/settings", `{"theme":"light"}`, nil); resp.Code != 200 {
		t.Fatal(resp.Body.String())
	}
	check(first, "settings", `{"theme":"light"}`)
	second, closer := connect()
	defer closer.Close()
	check(second, "tasks", "[]")
	check(second, "settings", `{"theme":"light"}`)
	id, err := app.scheduler.Submit(tasks.Spec{Type: "export"}, func(ctx context.Context, _ *tasks.Progress) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := app.scheduler.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	running := request(h, "GET", "/api/tasks", "", nil)
	if !strings.Contains(running.Body.String(), `"state":"running"`) {
		_, err := json.Marshal(app.scheduler.Snapshot())
		t.Fatalf("unexpected task: %s (snapshot encoding: %v)", running.Body.String(), err)
	}
	check(second, "tasks", running.Body.String())
	if rec := request(h, "POST", "/api/tasks/"+id+"/cancel", "", nil); rec.Code != 204 {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	// Drain cancellation updates that were already buffered when shutdown began.
	close(app.stopping)
	for _, reader := range []*bufio.Reader{first, second} {
		if _, err := io.Copy(io.Discard, reader); err != nil {
			t.Fatalf("stream shutdown: %v", err)
		}
	}
}

func TestListenMovesPastOccupiedPort(t *testing.T) {
	blocked, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	p := blocked.Addr().(*net.TCPAddr).Port
	if p > 65526 {
		t.Skip("ephemeral port too close to upper bound")
	}
	next, err := Listen(t.Context(), false, p)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	addr := next.Addr().(*net.TCPAddr)
	if addr.Port <= p || addr.Port >= p+10 || !addr.IP.IsLoopback() {
		t.Fatalf("unexpected bind: %s", addr)
	}
	if _, err = Listen(t.Context(), false, 65536); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("invalid port returned %v", err)
	}
}
