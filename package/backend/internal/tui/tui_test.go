package tui

import (
	"bytes"
	"fmt"
	"image/color"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fakeApp hands out a fixed snapshot.
type fakeApp struct {
	snap Snapshot
	ch   chan struct{}
	quit int
}

func (f *fakeApp) Snapshot() Snapshot       { return f.snap }
func (f *fakeApp) Changed() <-chan struct{} { return f.ch }
func (f *fakeApp) OpenBrowser() error       { return nil }
func (f *fakeApp) SetLAN(on bool) error     { f.snap.Access.LANSaved = on; return nil }
func (f *fakeApp) SetMCP(on bool) error     { f.snap.Access.MCP = on; return nil }
func (f *fakeApp) ResetPassword() error     { f.snap.Access.Password = false; return nil }
func (f *fakeApp) Quit()                    { f.quit++ }

var testNow = time.Date(2026, 12, 4, 14, 20, 0, 0, time.Local)

func baseSnapshot() Snapshot {
	return Snapshot{
		Version: "0.6.0", Language: "en", Phase: Running, Since: testNow.Add(-2*time.Hour - 14*time.Minute),
		Access:  Access{URL: "http://127.0.0.1:6170", Port: 6170, Password: true, MCP: true, MCPURL: "http://127.0.0.1:6170/mcp", MCPKeys: 3},
		Library: Library{Path: `D:\Prism\data`, Size: 19_756_849_766, Files: 12408, Groups: 24},
		Web:     Web{Served: true},
		Deps:    []Dependency{{Name: "ONNX Runtime", Version: "1.23.2"}, {Name: "llama.cpp", Version: "b6213"}, {Name: "ffmpeg", Version: "7.1.1"}},
		GPU:     GPU{Name: "NVIDIA GeForce RTX 4070", Enabled: true, Provider: "CUDA"},
	}
}

func busyTasks() []Task {
	return []Task{
		{ID: "t1", Type: "index", State: "running", Stage: "tagging", Groups: []string{"Pixiv 收藏 · 风景"}, Done: 1204, Total: 2980, Started: testNow.Add(-4 * time.Minute)},
		{ID: "t2", Type: "export", State: "running", Stage: "copying", Groups: []string{"壁纸 · 4K", "猫"}, Label: `D:\Export`, Done: 312, Total: 1020},
		{ID: "t3", Type: "model-download", State: "running", Stage: "downloading", Label: "SigLIP 2 Large", Done: 412_000_000, Total: 1_710_000_000, Bytes: true},
		{ID: "t4", Type: "index", State: "running", Stage: "preparing", Groups: []string{"猫"}},
		{ID: "t5", Type: "snapshot", State: "queued", Label: "Before cleanup", Queue: 1},
		{ID: "t6", Type: "upload", State: "done", Groups: []string{"FLUX 测试"}, Done: 12, Total: 12, Finished: testNow.Add(-3 * time.Minute)},
		{ID: "t7", Type: "download", State: "failed", Error: "diskFull", Finished: testNow.Add(-2 * time.Hour)},
		{ID: "t8", Type: "mystery-type", State: "canceled", Finished: testNow.Add(-50 * time.Hour)},
	}
}

// scenes are the states the layout must hold up in, including the awkward ones.
func scenes() map[string]Snapshot {
	out := map[string]Snapshot{}
	out["idle"] = baseSnapshot()

	b := baseSnapshot()
	b.Tasks = busyTasks()
	b.Models = []Model{{Name: "RAM++ INT8", Kind: Tagging, Device: "CUDA", LastUsed: testNow}, {Name: "SigLIP 2 Base/16-224", Kind: Embedding, Device: "CUDA", LastUsed: testNow.Add(-3 * time.Minute)}}
	out["busy"] = b

	s := Snapshot{Version: "0.6.0", Phase: Starting, Step: StepLibrary, Library: Library{Path: `D:\Prism\data`, Size: -1}}
	out["starting"] = s
	out["blank"] = Snapshot{}

	st := baseSnapshot()
	st.Phase, st.Step, st.Tasks = Stopping, StepTasks, busyTasks()
	out["stopping"] = st

	u := baseSnapshot()
	u.Library = Library{Path: `D:\Prism\data`, Size: -1, Problem: &Problem{Kind: ProblemLocked}}
	out["unavailable"] = u
	o := baseSnapshot()
	o.Library.Problem = &Problem{Kind: ProblemOther, Detail: strings.Repeat("a long and winding error message ", 8)}
	out["other-problem"] = o

	l := baseSnapshot()
	l.Access.LAN, l.Access.LANSaved, l.Access.Password = true, true, false
	l.Access.Addresses = []Address{{Name: "Wi-Fi", Wireless: true, URL: "http://192.168.1.23:6170"}, {Name: "Ethernet 2", URL: "http://10.0.0.15:6170"}, {URL: "http://172.16.200.201:6170"}}
	out["lan"] = l

	tr := baseSnapshot()
	tr.Access.Port, tr.Access.Wanted, tr.Access.URL, tr.Access.LANSaved = 6171, 6170, "http://127.0.0.1:6171", true
	tr.Web = Web{Reason: WebUnreadable, Detail: "access is denied"}
	tr.Deps = []Dependency{{Name: "ONNX Runtime", State: DepFailed, Detail: "LoadLibrary failed"}, {Name: "llama.cpp", Version: "b5890", State: DepMismatch, Detail: "b6213"}, {Name: "ffmpeg", State: DepMissing}}
	tr.GPU = GPU{Enabled: true}
	tr.Tasks = []Task{{ID: "x", Type: "model-download", State: "failed", Label: "SigLIP 2 Large", Error: "network", Finished: testNow.Add(-6 * time.Minute)}}
	out["trouble"] = tr

	// everything as long as it gets
	lg := baseSnapshot()
	lg.Library.Path = `D:\Users\someone with a long name\Pictures\Collections\Prism libraries\The main gallery`
	lg.GPU = GPU{Name: "NVIDIA GeForce RTX 4090 Laptop GPU with Max-Q Design", Enabled: false}
	lg.Access.LAN, lg.Access.LANSaved = true, false
	for i := 0; i < 6; i++ {
		lg.Access.Addresses = append(lg.Access.Addresses, Address{Name: fmt.Sprintf("vEthernet (Default Switch %d)", i), URL: fmt.Sprintf("http://192.168.%d.123:61700", 100+i)})
	}
	for i := 0; i < 40; i++ {
		lg.Tasks = append(lg.Tasks, Task{ID: fmt.Sprint("l", i), Type: "snapshot-import", State: []string{"running", "queued", "done"}[i%3], Stage: "importing",
			Groups: []string{strings.Repeat("很长的分组名称", 4), "B", "C"}, Label: strings.Repeat("label ", 6), Done: int64(i), Total: 40, Queue: i})
	}
	lg.Models = []Model{{Name: "AnimeTIMM ConvFormer-S36 with a very long model name", Kind: Tagging, Device: "DirectML", LastUsed: testNow.Add(-4 * time.Minute)}}
	lg.Access.MCPKeys = 1234567
	lg.Library.Files, lg.Library.Groups = 123456789, 99999
	out["long"] = lg
	return out
}

func testLogs() *Logs {
	logs := NewLogs(200)
	h := slog.New(logs.Handler(slog.LevelDebug))
	for i := 0; i < 120; i++ {
		switch i % 4 {
		case 0:
			h.Debug("GET /api/groups/g_42/page", "module", "http", "status", 200, "took", 12*time.Millisecond)
		case 1:
			h.Info("Indexed a batch", "module", "indexing", "group", "Pixiv 收藏 · 风景", "files", 40)
		case 2:
			h.Warn("Couldn’t make a preview; the file may be damaged "+strings.Repeat("and more ", i%7), "module", "media", "file", "f_01JD.webp", "err", "unexpected EOF")
		case 3:
			h.With("module", "tasks").WithGroup("task").Error("Task failed", "id", "t_9", "err", fmt.Errorf("disk full"))
		}
	}
	return logs
}

func newTestModel(s Snapshot, lang string, dark bool, w, h int) *model {
	s.Language = lang
	m := newModel(&fakeApp{snap: s, ch: make(chan struct{})}, testLogs())
	m.now = testNow
	m.started = testNow.Add(-time.Minute)
	m.lightAt = testNow.Add(-time.Hour)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	bg := color.Color(rgb(0x0c0c0c))
	if !dark {
		bg = rgb(0xffffff)
	}
	m.Update(tea.BackgroundColorMsg{Color: bg})
	m.now = testNow
	return m
}

var sizes = [][2]int{{30, 8}, {40, 12}, {60, 20}, {72, 20}, {80, 24}, {100, 30}, {120, 30}, {140, 40}, {160, 45}, {220, 60}}

// overlays put the screen in each of its transient states.
var overlays = map[string]func(m *model){
	"none": func(*model) {},
	"menu": func(m *model) { m.prompt.start() },
	"typed": func(m *model) {
		m.prompt.start()
		m.prompt.insert([]rune("lan o"))
	},
	"history": func(m *model) {
		m.prompt.remember("/mcp off")
		m.prompt.recall(-1)
	},
	"quit": func(m *model) { m.confirm = confirmQuit },
	"pwd":  func(m *model) { m.confirm = confirmPassword },
	"toast": func(m *model) {
		m.say(strings.Repeat("a message that is rather long ", 6), toastError)
	},
	"find": func(m *model) {
		m.logView.finding = true
		m.logView.query = []rune("preview")
	},
	"scrolled": func(m *model) {
		m.logView.back = 30
		m.logView.unseen = 7
		m.taskTop = 15
	},
}

// TestLayout draws every page in every scene, size, language, theme and transient state, and checks that the frame
// is exactly the terminal's size.
func TestLayout(t *testing.T) {
	for name, s := range scenes() {
		for _, size := range sizes {
			for _, lang := range []string{"en", "zh-CN"} {
				for _, dark := range []bool{true, false} {
					for on, overlay := range overlays {
						for p := page(0); p < pageCount; p++ {
							m := newTestModel(s, lang, dark, size[0], size[1])
							m.page = p
							overlay(m)
							where := fmt.Sprintf("%s %dx%d %s dark=%v %s page=%d", name, size[0], size[1], lang, dark, on, p)
							frame := func() (out string) {
								defer func() {
									if r := recover(); r != nil {
										t.Fatalf("%s: panic: %v", where, r)
									}
								}()
								return m.View().Content
							}()
							lines := strings.Split(frame, "\n")
							if len(lines) != size[1] {
								t.Fatalf("%s: %d lines, want %d", where, len(lines), size[1])
							}
							for i, l := range lines {
								if w := ansi.StringWidth(l); w > size[0] {
									t.Fatalf("%s: line %d is %d wide: %q", where, i, w, ansi.Strip(l))
								}
							}
						}
					}
				}
			}
		}
	}
}

// TestHomeShowsAddress checks the address is on the home page at the usual sizes.
func TestHomeShowsAddress(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 30}, {120, 30}, {160, 45}} {
		for _, lang := range []string{"en", "zh-CN"} {
			m := newTestModel(scenes()["busy"], lang, true, size[0], size[1])
			if out := ansi.Strip(m.View().Content); !strings.Contains(out, "http://127.0.0.1:6170") {
				t.Errorf("%dx%d %s: no address on the home page:\n%s", size[0], size[1], lang, out)
			}
		}
	}
}

// TestCopyComplete checks that both languages define every string.
func TestCopyComplete(t *testing.T) {
	allowedEmpty := map[string]bool{}
	en, zh := reflect.ValueOf(english), reflect.ValueOf(chinese)
	for i := 0; i < en.NumField(); i++ {
		f := en.Type().Field(i)
		if f.Name == "zh" {
			continue
		}
		for _, v := range []reflect.Value{en.Field(i), zh.Field(i)} {
			switch v.Kind() {
			case reflect.Func, reflect.Map, reflect.Slice:
				if v.IsNil() {
					t.Errorf("%s is missing", f.Name)
				}
			case reflect.String:
				if v.String() == "" && !allowedEmpty[f.Name] {
					t.Errorf("%s is empty", f.Name)
				}
			case reflect.Array:
				for j := 0; j < v.Len(); j++ {
					if v.Index(j).String() == "" {
						t.Errorf("%s[%d] is empty", f.Name, j)
					}
				}
			}
		}
		if en.Field(i).Kind() == reflect.Map {
			for _, k := range en.Field(i).MapKeys() {
				if !zh.Field(i).MapIndex(k).IsValid() {
					t.Errorf("%s[%v] has no Chinese", f.Name, k)
				}
			}
		}
	}
	for _, c := range commands {
		if english.cmdDesc[c.name] == "" || chinese.cmdDesc[c.name] == "" {
			t.Errorf("/%s has no description", c.name)
		}
		for _, a := range c.args {
			if english.argDesc[c.name+" "+a] == "" || chinese.argDesc[c.name+" "+a] == "" {
				t.Errorf("/%s %s has no description", c.name, a)
			}
		}
	}
}

// TestMarkCells checks both marks: no two parts claim a cell, every cell fits the mark's box, and the heights.
func TestMarkCells(t *testing.T) {
	for _, tc := range []struct {
		m mark
		h int
	}{{prismMark, 5}, {largeMark, 8}} {
		seen := map[[2]int]bool{}
		for _, c := range tc.m.cells {
			k := [2]int{c.x, c.y}
			if seen[k] {
				t.Errorf("cell %v is drawn twice", k)
			}
			seen[k] = true
			if c.x < 0 || c.y < 0 || c.x >= tc.m.w || c.y >= tc.m.h {
				t.Errorf("cell %v is outside %dx%d", k, tc.m.w, tc.m.h)
			}
		}
		if tc.m.h != tc.h {
			t.Errorf("a mark is %d rows tall, want %d", tc.m.h, tc.h)
		}
	}
}

func TestCommands(t *testing.T) {
	m := newTestModel(scenes()["idle"], "en", true, 120, 30)
	app := m.app.(*fakeApp)
	run := func(line string) {
		cmd := m.run(line)
		if cmd != nil {
			if msg, ok := cmd().(doneMsg); ok {
				m.Update(msg)
			}
		}
	}
	run("/log warn")
	if m.page != pageLog || m.logView.level != levelWarn {
		t.Errorf("/log warn: page %d level %d", m.page, m.logView.level)
	}
	run("/ta")
	if m.page != pageTasks {
		t.Errorf("/ta did not open the tasks")
	}
	run("/lan on")
	if !app.snap.Access.LANSaved {
		t.Errorf("/lan on did not save server mode")
	}
	run("/mcp off")
	if app.snap.Access.MCP {
		t.Errorf("/mcp off did not stop MCP")
	}
	run("/reset_pwd")
	if m.confirm != confirmPassword {
		t.Fatalf("/reset_pwd did not ask")
	}
	if cmd := m.answer("enter"); cmd != nil {
		m.Update(cmd())
	}
	if app.snap.Access.Password {
		t.Errorf("confirming /reset_pwd did not turn the password off")
	}
	run("/nonsense")
	if !strings.Contains(m.toast.text, "/nonsense") {
		t.Errorf("unknown command toast: %q", m.toast.text)
	}
	run("/lan maybe")
	if !strings.Contains(m.toast.text, "on | off") {
		t.Errorf("bad argument toast: %q", m.toast.text)
	}
	// quitting with nothing running stops at once; with tasks it asks first
	run("/quit")
	if app.quit != 1 {
		t.Errorf("/quit with nothing running: %d quits", app.quit)
	}
	busy := newTestModel(scenes()["busy"], "en", true, 120, 30)
	busy.run("/quit")
	if busy.confirm != confirmQuit || busy.app.(*fakeApp).quit != 0 {
		t.Errorf("/quit with tasks running should ask first")
	}
}

func TestSuggestions(t *testing.T) {
	m := newTestModel(scenes()["idle"], "en", true, 120, 30)
	m.prompt.set("/")
	if got := len(m.suggestions()); got != len(commands) {
		t.Errorf("/ suggests %d commands, want %d", got, len(commands))
	}
	m.prompt.set("/lan ")
	s := m.suggestions()
	if len(s) != 2 || s[0].text != "/lan on" || !s[1].current {
		t.Errorf("/lan suggestions: %+v", s)
	}
	m.prompt.set("/re")
	if s := m.suggestions(); len(s) != 1 || s[0].text != "/reset_pwd" {
		t.Errorf("/re suggestions: %+v", s)
	}
	m.prompt.set("/zzz")
	if s := m.suggestions(); len(s) != 0 {
		t.Errorf("/zzz suggestions: %+v", s)
	}
}

func TestPlainAccessAndConfirmations(t *testing.T) {
	s := baseSnapshot()
	s.Access.LANSaved = true
	s.Access.Addresses = []Address{{URL: "http://192.168.1.2:6170"}}
	app := &fakeApp{snap: s}
	var output bytes.Buffer
	pl := plain{app: app, out: &output}
	pl.command("/access")
	got := output.String()
	if strings.Contains(got, s.Access.Addresses[0].URL) || !strings.Contains(got, english.onAfterRestart) || !strings.Contains(got, s.Access.MCPURL) {
		t.Fatalf("access before restart: %s", got)
	}
	app.snap.Access.LAN = true
	app.snap.Access.Password = false
	output.Reset()
	pl.command("/access")
	if got := output.String(); !strings.Contains(got, s.Access.Addresses[0].URL) || !strings.Contains(got, english.suggestPassword) {
		t.Fatalf("active LAN: %s", got)
	}
	app.snap.Access.Password = true
	pl.command("/reset_pwd")
	pl.command("/reset_pwd")
	if !app.snap.Access.Password {
		t.Fatal("repeated command bypassed yes confirmation")
	}
	pl.command("/reset_pwd")
	pl.command("yes")
	if app.snap.Access.Password {
		t.Fatal("password still enabled")
	}
	app.snap.Tasks = []Task{{State: "queued"}}
	pl.command("/quit")
	if pl.confirm != "/quit" || app.quit != 0 {
		t.Fatal("quit ignored a newly queued task")
	}
	pl.command("no")
	if app.quit != 0 {
		t.Fatal("declined quit stopped the app")
	}
	pl.command("/quit")
	pl.command("yes")
	if app.quit != 1 {
		t.Fatal("confirmed quit did not stop the app")
	}
}

func TestLogsRing(t *testing.T) {
	l := NewLogs(3)
	h := slog.New(l.Handler(slog.LevelInfo))
	h.Debug("dropped")
	for i := 0; i < 5; i++ {
		h.Info(fmt.Sprint("line ", i), "module", "m", "n", i)
	}
	got := l.After(0)
	if len(got) != 3 || got[0].Msg != "line 2" || got[2].Msg != "line 4" || got[0].Module != "m" {
		t.Fatalf("ring: %+v", got)
	}
	if after := l.After(got[1].Seq); len(after) != 1 || after[0].Msg != "line 4" {
		t.Fatalf("after: %+v", after)
	}
	g := slog.New(l.Handler(slog.LevelInfo)).With("module", "tasks").WithGroup("task")
	g.Info("x", "id", 7, slog.Group("sub", "a", 1))
	r := l.After(0)[2]
	if r.Module != "tasks" || len(r.Attrs) != 2 || r.Attrs[0].Key != "task.id" || r.Attrs[1].Key != "task.sub.a" {
		t.Fatalf("attrs: %+v", r)
	}
}

func TestFormat(t *testing.T) {
	cases := map[string]string{
		groupDigits(0): "0", groupDigits(999): "999", groupDigits(12408): "12,408", groupDigits(-1234567): "-1,234,567",
		bytesText(0): "0 B", bytesText(1023): "1023 B", bytesText(19_756_849_766): "18.4 GB", bytesText(1_710_000_000): "1.6 GB",
		english.span(8 * time.Second): "8s", english.span(134 * time.Minute): "2h 14m", chinese.span(134 * time.Minute): "2 小时 14 分",
		truncateMiddle(`D:\Prism\data\very\long\path`, 15): `D:\Pris…ng\path`,
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if percent(2979, 2980) != 99 || percent(2980, 2980) != 100 || percent(1, 0) != 0 {
		t.Errorf("percent")
	}
}
