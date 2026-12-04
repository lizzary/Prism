// Command tuipreview shows Prism's terminal with sample state, to work on its look without the server.
// Everything here is made up: there is no gallery, no web server and no model behind it.
//
//	go run ./tools/tuipreview [-scene live] [-lang en|zh-CN] [-no_tui]
//
// Scenes: live (starts, works, and stops when you quit), idle, busy, starting, stopping, unavailable, lan, trouble.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"prism/internal/tui"
)

func main() {
	scene := flag.String("scene", "live", "live, idle, busy, starting, stopping, unavailable, lan or trouble")
	lang := flag.String("lang", "en", "en or zh-CN")
	noTUI := flag.Bool("no_tui", false, "print the log instead of showing the interface")
	flag.Parse()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := tui.NewLogs(2000)
	d := newDemo(*scene, *lang, logs, cancel)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range sig {
			d.Quit()
		}
	}()
	go d.run(ctx)

	var err error
	if *noTUI {
		err = tui.RunPlain(ctx, d, logs, os.Stdin, os.Stdout)
	} else {
		err = tui.Run(ctx, d, logs)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// demo is a stand-in for the app: it moves made-up tasks along and writes a plausible log.
type demo struct {
	mu      sync.Mutex
	scene   string
	snap    tui.Snapshot
	changed chan struct{}
	log     *slog.Logger
	cancel  context.CancelFunc
	rnd     *rand.Rand
	started time.Time
	quits   int
	nextID  int
}

var groups = []string{"Pixiv 收藏 · 风景", "SDXL 角色立绘", "壁纸 · 4K", "Fanbox · 雨宮ことり", "动态与短片", "FLUX 测试", "猫", "城市与街景"}

func newDemo(scene, lang string, logs *tui.Logs, cancel context.CancelFunc) *demo {
	d := &demo{scene: scene, changed: make(chan struct{}, 1), cancel: cancel, rnd: rand.New(rand.NewPCG(7, 11)), started: time.Now()}
	d.log = slog.New(logs.Handler(slog.LevelDebug))
	now := time.Now()
	d.snap = tui.Snapshot{
		Version:  "0.6.0",
		Language: lang,
		Phase:    tui.Running,
		Since:    now.Add(-2*time.Hour - 14*time.Minute),
		Access: tui.Access{
			URL: "http://127.0.0.1:6170", Port: 6170, Password: true,
			MCP: true, MCPURL: "http://127.0.0.1:6170/mcp", MCPKeys: 3,
		},
		Library: tui.Library{Path: `D:\Prism\data`, Size: 19_756_849_766, Files: 12408, Groups: 24},
		Web:     tui.Web{Served: true},
		Deps: []tui.Dependency{
			{Name: "ONNX Runtime", Version: "1.23.2"},
			{Name: "llama.cpp", Version: "b6213"},
			{Name: "ffmpeg", Version: "7.1.1"},
		},
		GPU: tui.GPU{Name: "NVIDIA GeForce RTX 4070", Enabled: true, Provider: "CUDA"},
	}
	s := &d.snap
	switch scene {
	case "live":
		s.Phase, s.Step, s.Since = tui.Starting, tui.StepConfig, time.Time{}
		s.Access, s.Library, s.Deps, s.GPU = tui.Access{}, tui.Library{}, nil, tui.GPU{}
	case "starting":
		s.Phase, s.Step, s.Since = tui.Starting, tui.StepLibrary, time.Time{}
		s.Library = tui.Library{Path: `D:\Prism\data`, Size: -1}
		s.Deps, s.GPU = nil, tui.GPU{}
		s.Access.URL = ""
	case "stopping":
		s.Phase, s.Step = tui.Stopping, tui.StepTasks
		d.addBusyTasks(now)
	case "busy":
		d.addBusyTasks(now)
		s.Models = []tui.Model{
			{Name: "RAM++ INT8", Kind: tui.Tagging, Device: "CUDA", LastUsed: now},
			{Name: "SigLIP 2 Base/16-224", Kind: tui.Embedding, Device: "CUDA", LastUsed: now.Add(-3 * time.Minute)},
		}
	case "unavailable":
		s.Library = tui.Library{Path: `D:\Prism\data`, Size: -1, Problem: &tui.Problem{Kind: tui.ProblemLocked}}
	case "lan":
		s.Access.LAN, s.Access.LANSaved, s.Access.Password = true, true, false
		s.Access.Addresses = []tui.Address{
			{Name: "Wi-Fi", Wireless: true, URL: "http://192.168.1.23:6170"},
			{Name: "Ethernet 2", URL: "http://10.0.0.15:6170"},
		}
	case "trouble":
		s.Access.Port, s.Access.Wanted, s.Access.URL = 6171, 6170, "http://127.0.0.1:6171"
		s.Access.LANSaved = true
		s.Web = tui.Web{Served: false, Reason: tui.WebMissing}
		s.Deps[1] = tui.Dependency{Name: "llama.cpp", Version: "b5890", State: tui.DepMismatch, Detail: "b6213"}
		s.Deps[2] = tui.Dependency{Name: "ffmpeg", State: tui.DepMissing}
		s.GPU = tui.GPU{Name: "", Enabled: true}
		d.snap.Tasks = append(d.snap.Tasks, tui.Task{ID: "t_9", Type: "model-download", State: "failed", Label: "SigLIP 2 Large", Error: "network", Finished: now.Add(-6 * time.Minute)})
	}
	return d
}

func (d *demo) addBusyTasks(now time.Time) {
	d.snap.Tasks = []tui.Task{
		{ID: d.id(), Type: "index", State: "running", Stage: "tagging", Groups: []string{groups[0]}, Done: 1204, Total: 2980, Started: now.Add(-4 * time.Minute)},
		{ID: d.id(), Type: "export", State: "running", Stage: "copying", Groups: []string{groups[2], groups[1], groups[6]}, Label: `D:\Export`, Done: 312, Total: 1020, Started: now.Add(-90 * time.Second)},
		{ID: d.id(), Type: "model-download", State: "running", Stage: "downloading", Label: "SigLIP 2 Large", Done: 412_000_000, Total: 1_710_000_000, Bytes: true, Started: now.Add(-40 * time.Second)},
		{ID: d.id(), Type: "snapshot", State: "queued", Label: "Before cleanup", Queue: 1},
		{ID: d.id(), Type: "reindex", State: "queued", Groups: []string{groups[3]}, Queue: 1},
		{ID: d.id(), Type: "upload", State: "done", Groups: []string{groups[5]}, Done: 12, Total: 12, Finished: now.Add(-3 * time.Minute)},
		{ID: d.id(), Type: "download", State: "canceled", Groups: []string{groups[4]}, Finished: now.Add(-25 * time.Minute)},
	}
}

func (d *demo) id() string { d.nextID++; return fmt.Sprintf("t_%d", d.nextID) }

// App

func (d *demo) Snapshot() tui.Snapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.snap
	s.Tasks = append([]tui.Task(nil), d.snap.Tasks...)
	s.Models = append([]tui.Model(nil), d.snap.Models...)
	return s
}

func (d *demo) Changed() <-chan struct{} { return d.changed }

func (d *demo) touch() {
	select {
	case d.changed <- struct{}{}:
	default:
	}
}

func (d *demo) OpenBrowser() error {
	d.log.Info("Opened the browser", "module", "app", "url", d.Snapshot().Access.URL)
	return nil
}

func (d *demo) SetLAN(on bool) error {
	d.mu.Lock()
	d.snap.Access.LANSaved = on
	d.mu.Unlock()
	d.log.Info("Saved server mode", "module", "access", "on", on, "applies", "next start")
	d.touch()
	return nil
}

func (d *demo) SetMCP(on bool) error {
	d.mu.Lock()
	d.snap.Access.MCP = on
	if d.snap.Access.MCPURL == "" {
		d.snap.Access.MCPURL = d.snap.Access.URL + "/mcp"
	}
	d.mu.Unlock()
	d.log.Info("MCP service "+map[bool]string{true: "on", false: "off"}[on], "module", "mcp")
	d.touch()
	return nil
}

func (d *demo) ResetPassword() error {
	d.mu.Lock()
	d.snap.Access.Password = false
	d.mu.Unlock()
	d.log.Warn("Password login turned off from the terminal; signed out every session", "module", "access", "sessions", 3)
	d.touch()
	return nil
}

func (d *demo) Quit() {
	d.mu.Lock()
	d.quits++
	q := d.quits
	if d.snap.Phase != tui.Stopping {
		d.snap.Phase, d.snap.Step = tui.Stopping, tui.StepRequests
	}
	d.mu.Unlock()
	d.touch()
	if q == 1 {
		d.log.Info("Shutting down", "module", "app")
		go d.stop()
	} else {
		d.log.Warn("Stopping without waiting", "module", "app")
		go func() { time.Sleep(300 * time.Millisecond); d.cancel() }()
	}
}

// stop walks through the shutdown steps.
func (d *demo) stop() {
	step := func(s int, wait time.Duration, msg string, args ...any) {
		d.mu.Lock()
		d.snap.Step = s
		d.mu.Unlock()
		d.touch()
		time.Sleep(wait)
		d.log.Info(msg, args...)
	}
	step(tui.StepRequests, 500*time.Millisecond, "Stopped taking requests", "module", "http")
	step(tui.StepTasks, 1400*time.Millisecond, "Tasks stopped", "module", "tasks", "canceled", d.cancelTasks())
	step(tui.StepClose, 700*time.Millisecond, "Closed the gallery", "module", "library", "wal", "checkpointed")
	step(tui.StepModels, 500*time.Millisecond, "Unloaded models", "module", "models")
	if d.scene == "stopping" {
		return
	}
	time.Sleep(300 * time.Millisecond)
	d.cancel()
}

func (d *demo) cancelTasks() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for i := range d.snap.Tasks {
		t := &d.snap.Tasks[i]
		if t.State == "running" || t.State == "queued" {
			t.State, t.Finished = "canceled", time.Now()
			n++
		}
	}
	d.snap.Models = nil
	return n
}

// run moves the scene along.
func (d *demo) run(ctx context.Context) {
	if d.scene == "live" {
		d.startup()
	} else {
		d.log.Info("Prism "+d.snap.Version+" started", "module", "app", "home", `D:\Prism`)
	}
	if d.scene == "unavailable" {
		d.log.Error("Can't open the gallery", "module", "library", "path", `D:\Prism\data`, "err", "the folder is locked by another Prism (pid 8812)")
	}
	if d.scene == "trouble" {
		d.log.Warn("Port 6170 is in use, moved to 6171", "module", "http")
		d.log.Warn("No web app in frontend/, serving the API only", "module", "http", "dir", `D:\Prism\frontend`)
		d.log.Warn("ffmpeg not found; videos get no poster or duration", "module", "media", "dir", `D:\Prism\dependence`)
		d.log.Warn("llama.cpp is b5890, Prism was built for b6213", "module", "models")
		d.log.Error("Model download failed", "module", "models", "model", "siglip2-large", "err", "connection reset by peer")
	}
	frame := time.NewTicker(200 * time.Millisecond)
	defer frame.Stop()
	chatter := time.NewTimer(time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-frame.C:
			d.advance()
		case <-chatter.C:
			d.chat()
			chatter.Reset(time.Duration(800+d.rnd.IntN(2600)) * time.Millisecond)
		}
	}
}

func (d *demo) startup() {
	set := func(f func(s *tui.Snapshot)) {
		d.mu.Lock()
		f(&d.snap)
		d.mu.Unlock()
		d.touch()
	}
	d.log.Info("Prism 0.6.0 starting", "module", "app", "home", `D:\Prism`)
	time.Sleep(700 * time.Millisecond)
	d.log.Info("Read config.toml", "module", "config", "port", 6170, "lan", false, "parallelism", 8)
	set(func(s *tui.Snapshot) {
		s.Step = tui.StepLibrary
		s.Library = tui.Library{Path: `D:\Prism\data`, Size: -1}
		s.Access.Password, s.Access.MCP, s.Access.MCPKeys = true, true, 3
	})
	d.log.Debug("Registered sqlite-vec", "module", "store")
	time.Sleep(600 * time.Millisecond)
	d.log.Info("Found dependencies", "module", "models", "onnxruntime", "1.23.2", "llama.cpp", "b6213", "ffmpeg", "7.1.1")
	set(func(s *tui.Snapshot) {
		s.Deps = []tui.Dependency{{Name: "ONNX Runtime", Version: "1.23.2"}, {Name: "llama.cpp", Version: "b6213"}, {Name: "ffmpeg", Version: "7.1.1"}}
		s.GPU = tui.GPU{Name: "NVIDIA GeForce RTX 4070", Enabled: true, Provider: "CUDA"}
	})
	time.Sleep(700 * time.Millisecond)
	d.log.Info("Opened the gallery", "module", "library", "path", `D:\Prism\data`, "files", 12408, "groups", 24)
	set(func(s *tui.Snapshot) {
		s.Step = tui.StepServer
		s.Library = tui.Library{Path: `D:\Prism\data`, Size: -1, Files: 12408, Groups: 24}
	})
	time.Sleep(500 * time.Millisecond)
	d.log.Info("Serving the web app", "module", "http", "addr", "127.0.0.1:6170", "frontend", `D:\Prism\frontend`)
	set(func(s *tui.Snapshot) {
		s.Phase, s.Since = tui.Running, time.Now()
		s.Access.URL, s.Access.Port, s.Access.MCPURL = "http://127.0.0.1:6170", 6170, "http://127.0.0.1:6170/mcp"
		s.Web.Served = true
	})
	time.Sleep(900 * time.Millisecond)
	set(func(s *tui.Snapshot) { s.Library.Size = 19_756_849_766 })
	d.log.Debug("Counted the preview cache", "module", "media", "size", "2.1 GB", "took", 812*time.Millisecond)
	time.Sleep(1500 * time.Millisecond)
	now := time.Now()
	set(func(s *tui.Snapshot) {
		s.Tasks = append(s.Tasks, tui.Task{ID: d.id(), Type: "index", State: "running", Stage: "preparing", Groups: []string{groups[0]}, Total: 0, Started: now})
	})
	d.log.Info("Automatic indexing started", "module", "indexing", "files", 2980, "rule", "backlog")
}

// advance moves running tasks forward and starts queued ones when a lane frees up.
func (d *demo) advance() {
	if d.scene == "starting" || d.scene == "stopping" || d.scene == "unavailable" {
		return
	}
	d.mu.Lock()
	now := time.Now()
	changed := false
	var finished []tui.Task
	for i := range d.snap.Tasks {
		t := &d.snap.Tasks[i]
		if t.State != "running" || d.snap.Phase != tui.Running {
			continue
		}
		changed = true
		switch {
		case t.Type == "index" && t.Total == 0:
			if now.Sub(t.Started) > 1500*time.Millisecond {
				t.Total, t.Stage = 2980, "tagging"
			}
			continue
		case t.Bytes:
			t.Done += int64(14_000_000 + d.rnd.IntN(9_000_000))
		case t.Type == "index" || t.Type == "reindex":
			t.Done += int64(3 + d.rnd.IntN(7))
		default:
			t.Done += int64(1 + d.rnd.IntN(4))
		}
		if t.Type == "index" && t.Stage == "tagging" && t.Done > t.Total*55/100 {
			t.Stage = "embedding"
		}
		if t.Done >= t.Total {
			t.Done, t.State, t.Finished = t.Total, "done", now
			finished = append(finished, *t)
		}
	}
	// models follow the index stages
	for _, t := range d.snap.Tasks {
		if t.State != "running" {
			continue
		}
		switch t.Stage {
		case "tagging":
			d.useModel(tui.Model{Name: "RAM++ INT8", Kind: tui.Tagging, Device: "CUDA"}, now)
		case "embedding":
			d.useModel(tui.Model{Name: "SigLIP 2 Base/16-224", Kind: tui.Embedding, Device: "CUDA"}, now)
		}
	}
	// a finished task lets the next one in its lane start
	if len(finished) > 0 {
		for i := range d.snap.Tasks {
			t := &d.snap.Tasks[i]
			if t.State == "queued" {
				t.State, t.Started, t.Queue = "running", now, 0
				if t.Total == 0 {
					t.Total, t.Stage = 640, map[string]string{"snapshot": "saving", "reindex": "metadata"}[t.Type]
				}
				break
			}
		}
		// keep finished ones after the active ones, newest first
		var active, done []tui.Task
		for _, t := range d.snap.Tasks {
			if t.State == "running" || t.State == "queued" {
				active = append(active, t)
			} else {
				done = append(done, t)
			}
		}
		d.snap.Tasks = append(active, done...)
	}
	d.mu.Unlock()
	for _, t := range finished {
		d.log.Info("Task finished", "module", "tasks", "task", t.ID, "type", t.Type, "files", t.Total)
	}
	if changed {
		d.touch()
	}
}

func (d *demo) useModel(m tui.Model, now time.Time) {
	m.LastUsed = now
	for i := range d.snap.Models {
		if d.snap.Models[i].Kind == m.Kind {
			d.snap.Models[i] = m
			return
		}
	}
	d.snap.Models = append(d.snap.Models, m)
	go d.log.Info("Loaded model", "module", "models", "model", m.Name, "device", m.Device, "took", 1840*time.Millisecond)
}

// chat writes the kind of log lines a working server writes.
func (d *demo) chat() {
	if d.Snapshot().Phase != tui.Running {
		return
	}
	g := groups[d.rnd.IntN(len(groups))]
	switch d.rnd.IntN(12) {
	case 0, 1, 2:
		d.log.Debug("GET /api/groups/g_"+fmt.Sprint(d.rnd.IntN(90)+10)+"/page", "module", "http", "status", 200, "took", time.Duration(2+d.rnd.IntN(40))*time.Millisecond, "unchanged", true)
	case 3, 4:
		d.log.Info("Indexed a batch", "module", "indexing", "group", g, "files", 24+d.rnd.IntN(40), "kind", "tagging")
	case 5:
		d.log.Info("Saved page settings", "module", "gallery", "group", g)
	case 6:
		d.log.Debug("Slow query", "module", "store", "took", time.Duration(120+d.rnd.IntN(200))*time.Millisecond, "sql", "SELECT … FROM files WHERE group_id = ? ORDER BY sort_key")
	case 7:
		d.log.Info("Moved files to another colour group", "module", "gallery", "group", g, "files", 1+d.rnd.IntN(9))
	case 8:
		d.log.Warn("Couldn’t make a preview; the file may be damaged", "module", "media", "file", "f_01JD"+fmt.Sprint(d.rnd.IntN(9000)+1000)+".webp", "err", "unexpected EOF")
	case 9:
		d.log.Info("Searched", "module", "search", "domains", "tags,prompt", "results", d.rnd.IntN(400), "took", time.Duration(8+d.rnd.IntN(60))*time.Millisecond)
	default:
		d.log.Debug("Session refreshed", "module", "access", "from", "192.168.1."+fmt.Sprint(20+d.rnd.IntN(30)))
	}
}
