package tui

import (
	"math"
	"time"

	tea "charm.land/bubbletea/v2"
)

type page int

const (
	pageHome page = iota
	pageLog
	pageTasks
	pageAccess
	pageHelp
	pageCount
)

type toastKind int

const (
	toastOK toastKind = iota
	toastInfo
	toastWarn
	toastError
)

type toast struct {
	text  string
	kind  toastKind
	until time.Time
}

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmQuit
	confirmPassword
)

// model is the whole terminal: the latest snapshot, the page on screen, the command line, and the clocks of the
// few animations.
type model struct {
	app  App
	logs *Logs

	snap Snapshot
	now  time.Time
	w, h int
	th   theme // follows the terminal's background once it says what that is
	t    *copy

	page    page
	prompt  prompt
	confirm confirmKind
	toast   toast

	records []Record // the log, oldest first (as many as the ring holds)
	lastSeq uint64

	logView       logView
	taskTop       int  // first row shown on the tasks page
	address       int  // the address chosen on the access page (0 this computer, then the network addresses)
	addressChosen bool // the user picked it (otherwise the first network address is shown)
	quitAsked     bool
	pace          map[string]paceSample // when each running task was first seen, and how far it was then

	// animation clocks
	started    time.Time // when the terminal opened
	lightAt    time.Time // when the light came on (Prism started serving)
	dimFrom    float64   // the dim the light is easing from
	dimAt      time.Time // when the dim target last changed
	frameAhead bool      // a frame tick is on its way
	lastPhase  Phase
	screen     *canvas // the cells of the last frame, reused for the next
	hits       []hit   // what can be clicked in the last frame
}

// messages
type (
	snapshotMsg struct{}
	logsMsg     struct{}
	tickMsg     time.Time
	frameMsg    time.Time
	doneMsg     struct {
		text string
		kind toastKind
	}
)

func newModel(app App, logs *Logs) *model {
	m := &model{app: app, logs: logs, now: time.Now(), w: 80, h: 24}
	m.started = m.now
	m.th = newTheme(nil)
	m.snap = app.Snapshot()
	m.t = textFor(m.snap.Language)
	m.lastPhase = m.snap.Phase
	if m.snap.Phase != Starting {
		m.lightAt = m.now.Add(-time.Hour) // already serving: the light is simply on
	}
	m.logView.level = levelInfo
	m.pullLogs()
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, tick(), m.frame())
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// frame schedules the next animation frame while something moves.
func (m *model) frame() tea.Cmd {
	if m.frameAhead || !m.moving() {
		return nil
	}
	m.frameAhead = true
	return tea.Tick(time.Second/14, func(t time.Time) tea.Msg { return frameMsg(t) })
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.clampScroll()
		return m, nil
	case tea.BackgroundColorMsg:
		m.th = newTheme(msg.Color)
		return m, nil
	case tickMsg:
		m.now = time.Time(msg)
		m.refresh()
		return m, tea.Batch(tick(), m.frame())
	case frameMsg:
		m.now = time.Time(msg)
		m.frameAhead = false
		return m, m.frame()
	case snapshotMsg:
		m.now = time.Now()
		m.refresh()
		return m, m.frame()
	case logsMsg:
		m.pullLogs()
		return m, nil
	case doneMsg:
		m.say(msg.text, msg.kind)
		return m, nil
	case tea.PasteMsg:
		if m.confirm == confirmNone {
			m.prompt.paste(msg.Content)
		}
		return m, nil
	case tea.MouseWheelMsg:
		m.wheel(msg)
		return m, nil
	case tea.MouseClickMsg:
		m.now = time.Now()
		if msg.Button == tea.MouseLeft && m.confirm == confirmNone {
			for _, h := range m.hits {
				if msg.Y == h.y && msg.X >= h.x0 && msg.X < h.x1 {
					return m, tea.Batch(h.act(m), m.frame())
				}
			}
		}
		return m, nil
	case tea.KeyPressMsg:
		m.now = time.Now()
		cmd := m.key(msg)
		return m, tea.Batch(cmd, m.frame())
	}
	return m, nil
}

// refresh takes a new snapshot and notices what changed.
func (m *model) refresh() {
	s := m.app.Snapshot()
	prevDim := m.dimTarget()
	m.snap = s
	m.t = textFor(s.Language)
	if s.Phase != m.lastPhase {
		if s.Phase == Running && m.lastPhase == Starting {
			m.lightAt = m.now
		}
		m.lastPhase = s.Phase
	}
	if d := m.dimTarget(); d != prevDim {
		m.dimFrom = m.dimNow()
		m.dimAt = m.now
	}
	m.trackPace()
	m.clampScroll()
}

// paceSample is where a task stood when the terminal first saw it running.
type paceSample struct {
	at   time.Time
	done int64
}

// trackPace remembers the first sighting of every running task, to tell how long it has left.
func (m *model) trackPace() {
	if m.pace == nil {
		m.pace = map[string]paceSample{}
	}
	live := map[string]bool{}
	for _, t := range m.snap.Tasks {
		if t.State != "running" || t.Total <= 0 {
			continue
		}
		live[t.ID] = true
		if _, ok := m.pace[t.ID]; !ok {
			m.pace[t.ID] = paceSample{at: m.now, done: t.Done}
		}
	}
	for id := range m.pace {
		if !live[id] {
			delete(m.pace, id)
		}
	}
}

// timeLeft estimates how long a running task still needs, from its pace since the terminal first saw it.
func (m *model) timeLeft(t Task) (string, bool) {
	p, ok := m.pace[t.ID]
	if !ok || t.Total <= 0 || t.Done <= p.done {
		return "", false
	}
	el := m.now.Sub(p.at)
	if el < 4*time.Second {
		return "", false
	}
	rate := float64(t.Done-p.done) / el.Seconds()
	left := time.Duration(float64(t.Total-t.Done)/rate) * time.Second
	if left < time.Minute {
		return m.t.span(left.Round(5 * time.Second)), true
	}
	return m.t.span(left.Round(time.Minute)), true
}

func (m *model) pullLogs() {
	fresh := m.logs.After(m.lastSeq)
	if len(fresh) == 0 {
		return
	}
	m.lastSeq = fresh[len(fresh)-1].Seq
	m.records = append(m.records, fresh...)
	if over := len(m.records) - m.logs.size(); over > 0 {
		m.records = append(m.records[:0:0], m.records[over:]...)
	}
	m.logView.arrived(m, fresh)
}

func (m *model) say(text string, kind toastKind) {
	m.toast = toast{text: text, kind: kind, until: m.now.Add(4 * time.Second)}
}

// key handles one key press.
func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if m.confirm != confirmNone {
		return m.answer(s)
	}
	if s == "ctrl+c" {
		return m.quit()
	}
	if m.page == pageLog && m.logView.finding {
		return m.logView.findKey(m, k)
	}
	if m.prompt.typing() {
		return m.prompt.key(m, k)
	}
	if cmd, ok := m.pageKey(s); ok {
		return cmd
	}
	switch s {
	case "/":
		m.prompt.start()
	case "up":
		m.prompt.recall(-1)
	case "esc":
		m.page = pageHome
	case "tab":
		m.page = (m.page + 1) % pageCount
	case "shift+tab":
		m.page = (m.page + pageCount - 1) % pageCount
	case "1", "2", "3", "4", "5":
		m.page = page(s[0] - '1')
	case "?":
		m.page = pageHelp
	case "l":
		m.page = pageLog
	case "o":
		return m.run("/open")
	case "c":
		return m.copyAddress()
	case "q":
		return m.quit()
	}
	return nil
}

// answer handles a key while a question waits on the command line.
func (m *model) answer(s string) tea.Cmd {
	kind := m.confirm
	switch s {
	case "enter", "y":
		m.confirm = confirmNone
		switch kind {
		case confirmQuit:
			m.quitAsked = true
			m.app.Quit()
		case confirmPassword:
			app, done := m.app, m.t.pwdDone
			return m.act(func() (string, error) {
				if err := app.ResetPassword(); err != nil {
					return "", err
				}
				return done, nil
			})
		}
	case "ctrl+c":
		m.confirm = confirmNone
		if kind == confirmQuit {
			m.quitAsked = true
			m.app.Quit()
		}
	case "esc", "n":
		m.confirm = confirmNone
	}
	return nil
}

// quit asks the app to stop: at once when nothing is running, after a question when tasks are; a second request
// while stopping stops without waiting.
func (m *model) quit() tea.Cmd {
	m.refresh()
	if m.snap.Phase == Stopping || m.quitAsked {
		m.app.Quit()
		return nil
	}
	if n := m.activeTasks(); n > 0 {
		m.confirm = confirmQuit
		return nil
	}
	m.quitAsked = true
	m.app.Quit()
	return nil
}

// taskCounts counts the running and the queued tasks.
func (m *model) taskCounts() (running, queued int) {
	for _, t := range m.snap.Tasks {
		switch t.State {
		case "running":
			running++
		case "queued":
			queued++
		}
	}
	return running, queued
}

func (m *model) activeTasks() int {
	n := 0
	for _, t := range m.snap.Tasks {
		if t.State == "running" || t.State == "queued" {
			n++
		}
	}
	return n
}

// act runs an app operation off the update loop and reports its outcome as a toast. f runs on another goroutine:
// it may call the app but must not touch the model (take what it needs from it beforehand).
func (m *model) act(f func() (string, error)) tea.Cmd {
	failed := m.t.failed
	return func() tea.Msg {
		text, err := f()
		if err != nil {
			return doneMsg{text: failed(err.Error()), kind: toastError}
		}
		return doneMsg{text: text, kind: toastOK}
	}
}

func (m *model) copyAddress() tea.Cmd {
	url := m.snap.Access.URL
	if m.page == pageAccess && m.snap.Access.LAN && m.address > 0 && m.address <= len(m.snap.Access.Addresses) {
		url = m.snap.Access.Addresses[m.address-1].URL
	}
	if url == "" {
		m.say(m.t.notYet, toastInfo)
		return nil
	}
	m.say(m.t.copied(url), toastOK)
	return tea.SetClipboard(url)
}

func (m *model) wheel(w tea.MouseWheelMsg) {
	d := 0
	switch w.Button {
	case tea.MouseWheelUp:
		d = -3
	case tea.MouseWheelDown:
		d = 3
	}
	switch m.page {
	case pageLog:
		m.logView.scroll(m, d)
	case pageTasks:
		m.taskTop = max(0, m.taskTop+d)
		m.clampScroll()
	}
}

func (m *model) clampScroll() {
	m.taskTop = min(m.taskTop, max(0, len(m.snap.Tasks)-1))
	if m.address > len(m.snap.Access.Addresses) {
		m.address = 0
	}
}

// moving reports whether anything on screen animates right now.
func (m *model) moving() bool {
	if m.snap.Phase == Starting || m.snap.Phase == Stopping {
		return true
	}
	if m.now.Sub(m.lightAt) < lightOn+300*time.Millisecond || m.now.Sub(m.dimAt) < time.Second {
		return true
	}
	return m.busy()
}

// look is the state of the mark's light at this moment.
func (m *model) look() markLook {
	l := markLook{reveal: 1, pulse: -1, dim: m.dimNow(), time: m.now.Sub(m.started).Seconds()}
	switch {
	case m.snap.Phase == Starting:
		// a faint thread of light feels its way towards the prism while Prism starts
		l.reveal = startReveal(m.snap.Step)
		l.pulse = math.Mod(m.now.Sub(m.started).Seconds()/2.2, 1) * l.reveal
	case m.now.Sub(m.lightAt) < lightOn:
		// then it reaches the prism and the rays open out, from wherever the thread had got to
		r0 := startReveal(StepServer)
		l.reveal = r0 + (1-r0)*easeOut(float64(m.now.Sub(m.lightAt))/float64(lightOn))
	case m.snap.Phase == Running && m.busy():
		l.pulse = math.Mod(m.now.Sub(m.started).Seconds()/2.6, 1.3) - 0.15
	}
	return l
}

// lightOn is how long the light takes to open out once Prism serves.
const lightOn = 1100 * time.Millisecond

// startReveal is how far the thread of light has got at a step of the startup.
func startReveal(step int) float64 {
	return 0.08 + 0.3*float64(min(step, StepServer)+1)/3
}

func (m *model) busy() bool {
	for _, t := range m.snap.Tasks {
		if t.State == "running" {
			return true
		}
	}
	return false
}

// dimTarget is how dim the light should be: the gallery unavailable dims it, stopping puts it out.
func (m *model) dimTarget() float64 {
	switch {
	case m.snap.Phase == Stopping:
		return []float64{0.45, 0.65, 0.85, 1}[min(max(m.snap.Step, 0), StepModels)]
	case m.snap.Phase == Running && m.snap.Library.Problem != nil:
		return 0.62
	}
	return 0
}

func (m *model) dimNow() float64 {
	t := clamp01(float64(m.now.Sub(m.dimAt)) / float64(900*time.Millisecond))
	return m.dimFrom + (m.dimTarget()-m.dimFrom)*easeOut(t)
}

func easeOut(t float64) float64 {
	t = clamp01(t)
	return 1 - (1-t)*(1-t)*(1-t)
}

// hit is a place in the frame that does something when clicked.
type hit struct {
	x0, x1, y int
	act       func(m *model) tea.Cmd
}

func (m *model) clickable(x0, x1, y int, act func(m *model) tea.Cmd) {
	m.hits = append(m.hits, hit{x0: x0, x1: x1, y: y, act: act})
}

func (m *model) View() tea.View {
	m.hits = m.hits[:0]
	m.screen = m.screen.reset(m.w, m.h)
	c := m.screen
	m.draw(c)
	v := tea.NewView(c.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = m.title()
	v.ProgressBar = m.progressBar()
	if x, y, ok := m.cursor(); ok {
		cur := tea.NewCursor(x, y)
		cur.Shape = tea.CursorBar
		cur.Color = m.th.star
		v.Cursor = cur
	}
	return v
}

// title is the window title: Prism and where it is reachable, or what it is doing.
func (m *model) title() string {
	switch m.snap.Phase {
	case Starting:
		return "Prism · " + m.t.starting
	case Stopping:
		return "Prism · " + m.t.stopping
	}
	if m.snap.Library.Problem != nil {
		return "Prism · " + m.t.unavailable
	}
	if m.snap.Access.Port > 0 {
		return "Prism · " + hostPort(m.snap.Access.URL)
	}
	return "Prism"
}

// progressBar shows the running tasks' progress on the terminal's tab and the taskbar button.
func (m *model) progressBar() *tea.ProgressBar {
	if m.snap.Phase != Running {
		return tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	}
	var done, total int64
	running := false
	for _, t := range m.snap.Tasks {
		if t.State != "running" {
			continue
		}
		running = true
		if t.Total > 0 {
			done += t.Done * 1000 / t.Total
			total += 1000
		}
	}
	if !running {
		return nil
	}
	if total == 0 {
		return tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	}
	return tea.NewProgressBar(tea.ProgressBarDefault, int(done*100/total))
}
