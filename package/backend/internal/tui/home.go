package tui

import (
	"image/color"
	"math"
	"strings"
	"time"
)

// The home page: the mark beside Prism's name, its state and its addresses; then what Prism serves and runs on
// (Access, Gallery, Engine); then its tasks; then the latest log lines when there is room.

const markGap = 4 // columns between the mark and the text beside it

// seg is a run of text in one colour.
type seg struct {
	s string
	p pen
}

// row is one line of a panel: a quiet label and its value.
type row struct {
	label string
	value []seg
	text  string // a line of prose without a label, wrapped instead
	under bool   // the prose explains the row above, so it sits under the values rather than the labels
	tone  color.RGBA
	card  bool // the value starts with a graphics card's name, which may drop its maker's words to fit
}

type panel struct {
	title string
	rows  []row
}

func (m *model) drawHome(c *canvas, bottom int) {
	y := 0
	if m.h >= 26 {
		y = 1
	}
	size := m.markSize()
	y = m.drawHomeHeader(c, y, size)
	if p := m.snap.Library.Problem; p != nil && m.snap.Phase == Running {
		y = m.drawProblem(c, y+1, *p)
	}
	panels := m.panels()
	cols := m.panelColumns()
	if size == markLarge && m.accessLineFits() {
		// the access switches already sit beside the large mark
		panels, cols = panels[1:], 2
	}
	// keep room below for the tasks' title and two tasks (or the startup steps)
	room := bottom - 1 - y - 1 - 4
	if cols == 1 {
		// stacked panels: keep the ones that fit whole, in order of importance
		panels = fitPanels(panels, m.w-2*margin, room)
	}
	gridH := min(m.gridHeight(panels, cols), room)
	if len(panels) > 0 && gridH >= 3 {
		y++
		m.drawGrid(c, y, gridH, panels, cols)
		y += gridH
	}
	y++
	switch m.snap.Phase {
	case Starting:
		m.drawSteps(c, y, bottom-1, m.t.starting, m.t.startSteps[:])
	case Stopping:
		m.drawSteps(c, y, bottom-1, m.t.stopping, m.t.stopSteps[:])
	default:
		m.drawHomeTasks(c, y, bottom-1)
	}
}

type markSize int

const (
	markNone markSize = iota
	markSmall
	markLarge
)

// markSize picks the mark the terminal has room for.
func (m *model) markSize() markSize {
	switch {
	case m.w >= 100 && m.h >= 27:
		return markLarge
	case m.w >= 72 && m.h >= 20:
		return markSmall
	}
	return markNone
}

// drawProblem draws why the gallery could not be opened and what to do, across the page, and returns the row
// after it.
func (m *model) drawProblem(c *canvas, y int, p Problem) int {
	t := m.t
	k := min(int(p.Kind), len(t.problems)-1)
	reason := t.problems[k]
	if p.Kind == ProblemOther && p.Detail != "" {
		reason = p.Detail
	}
	w := m.w - 2*margin - 3
	bg := mix(m.th.bg, m.th.warn, 0.09)
	lines := wrap(reason, w)
	fix := wrap(t.fix[k], w)
	h := len(lines) + len(fix)
	c.fill(margin-1, y, m.w-2*(margin-1), h+2, pen{bg: bg})
	for i := 0; i < h+2; i++ {
		c.cell(margin-1, y+i, "▌", pen{fg: m.th.warn, bg: bg})
	}
	yy := y + 1
	for _, l := range lines {
		c.text(margin+2, yy, l, pen{fg: m.th.ink, bg: bg})
		yy++
	}
	for _, l := range fix {
		c.text(margin+2, yy, l, pen{fg: m.th.ink2, bg: bg})
		yy++
	}
	return y + h + 2
}

// drawHomeHeader draws the mark and the lines beside it, and returns the row after them.
func (m *model) drawHomeHeader(c *canvas, y int, size markSize) int {
	x, top, h := m.headerX(size), y, 5
	switch size {
	case markLarge:
		largeMark.draw(c, margin, y, m.th, m.look())
		top, h = y+1, largeMark.h
	case markSmall:
		prismMark.draw(c, margin, y, m.th, m.look())
	}
	// name and version, and the tabs when they fit beside them
	nx := c.text(x, top, "Prism", m.th.pen(m.th.ink).bold())
	if m.snap.Version != "" {
		nx = c.text(nx+2, top, m.snap.Version, m.th.pen(m.th.ink3))
	}
	if nx+3 <= m.w-margin-m.tabsWidth() {
		m.drawTabs(c, top)
	}
	m.drawState(c, x, top+1)
	m.drawAddressLines(c, x, top+3)
	if size == markLarge && m.accessLineFits() {
		m.drawAccessLine(c, x, top+6)
	}
	return y + h
}

// headerX is where the text beside the mark starts: after the mark, lined up with the second column of panels
// when that is close by.
func (m *model) headerX(size markSize) int {
	var x, cols int
	switch size {
	case markLarge:
		x, cols = margin+largeMark.w+markGap, 2
	case markSmall:
		x, cols = margin+prismMark.w+markGap, m.panelColumns()
	default:
		return margin
	}
	if cols > 1 {
		if cx := m.columns(cols)[1][0]; cx >= x && cx <= x+8 {
			x = cx
		}
	}
	return x
}

// accessLineFits tells whether the three access switches fit on one line beside the large mark.
func (m *model) accessLineFits() bool {
	w := 0
	for i, r := range m.panels()[0].rows {
		if i > 0 {
			w += 4
		}
		w += width(r.label) + 1
		for _, sg := range r.value {
			w += width(sg.s)
		}
	}
	return m.headerX(markLarge)+w <= m.w-margin
}

// drawAccessLine draws the three access switches in one line, as the large header has room for them.
func (m *model) drawAccessLine(c *canvas, x, y int) {
	right := m.w - margin
	for i, r := range m.panels()[0].rows {
		if i > 0 {
			x += 4
		}
		need := width(r.label) + 1
		for _, sg := range r.value {
			need += width(sg.s)
		}
		if x+need > right {
			return
		}
		x = c.text(x, y, r.label, m.th.pen(m.th.ink3)) + 1
		for _, sg := range r.value {
			x = c.text(x, y, sg.s, sg.p)
		}
	}
}

// drawState draws the coloured dot and the word for Prism's state.
func (m *model) drawState(c *canvas, x, y int) {
	s := m.snap
	var dot string
	var col color.RGBA
	var word, rest string
	switch {
	case s.Phase == Starting:
		dot, col, word = m.spinner(), m.th.star, m.t.starting
		if s.Step >= 0 && s.Step < len(m.t.startSteps) {
			rest = m.t.startSteps[s.Step]
		}
	case s.Phase == Stopping:
		dot, col, word = m.spinner(), m.th.warn, m.t.stopping
		if s.Step >= 0 && s.Step < len(m.t.stopSteps) {
			rest = m.t.stopSteps[s.Step]
		}
	case s.Library.Problem != nil:
		dot, col, word = "●", m.th.warn, m.t.unavailable
	default:
		dot, col, word = "●", m.th.ok, m.t.running
		if !s.Since.IsZero() {
			rest = m.t.up(m.t.span(m.now.Sub(s.Since)))
		}
	}
	x = c.text(x, y, dot, m.th.pen(col))
	x = c.text(x+1, y, word, m.th.pen(col))
	if rest != "" {
		x = c.text(x+1, y, "·", m.th.pen(m.th.ink4))
		c.fit(x+1, y, m.w-margin-x-1, rest, m.th.pen(m.th.ink3))
	}
}

// spinner turns while Prism starts or stops.
func (m *model) spinner() string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[int(m.now.Sub(m.started)/(80*time.Millisecond))%len(frames)]
}

// drawAddressLines draws where Prism can be opened: this computer, then the local network.
func (m *model) drawAddressLines(c *canvas, x, y int) {
	a := m.snap.Access
	labelW := max(width(m.t.thisComputer), width(m.t.network)) + 3
	right := m.w - margin
	c.text(x, y, m.t.thisComputer, m.th.pen(m.th.ink3))
	if a.URL == "" {
		c.text(x+labelW, y, "—", m.th.pen(m.th.ink4))
	} else {
		ux := c.text(x+labelW, y, a.URL, m.th.pen(m.th.ink).bold().to(a.URL))
		if ux+12 < right && m.snap.Phase == Running {
			kx := c.text(ux+3, y, "o", m.th.pen(m.th.ink2))
			c.text(kx+1, y, m.t.open, m.th.pen(m.th.ink4))
		}
	}
	c.text(x, y+1, m.t.network, m.th.pen(m.th.ink3))
	vx := x + labelW
	switch {
	case a.URL == "":
		c.text(vx, y+1, "—", m.th.pen(m.th.ink4))
	case a.LAN && len(a.Addresses) > 0:
		first := a.Addresses[0]
		ux := c.text(vx, y+1, first.URL, m.th.pen(m.th.ink).to(first.URL))
		more := m.netName(first)
		if n := len(a.Addresses); n > 1 {
			more += m.t.moreAddresses(n)
		}
		c.fit(ux+3, y+1, right-ux-3, more, m.th.pen(m.th.ink3))
	case a.LAN:
		c.fit(vx, y+1, right-vx, m.t.noAddresses, m.th.pen(m.th.ink3))
	default:
		msg := m.t.lanIsOff
		if a.LANSaved {
			msg = m.t.lanPendingOn
		}
		ex := c.text(vx, y+1, msg, m.th.pen(m.th.ink3))
		if !a.LANSaved && ex+12 < right {
			c.text(ex+3, y+1, "/lan on", m.th.pen(m.th.ink4))
		}
	}
}

func (m *model) netName(a Address) string {
	if a.Name != "" {
		return a.Name
	}
	return onOff(a.Wireless, m.t.wifi, m.t.wired)
}

// panels builds the three status panels from the snapshot.
func (m *model) panels() []panel {
	s := m.snap
	t := m.t
	dim := m.th.pen(m.th.ink4)
	unknown := []seg{{"—", dim}}
	sw := func(on bool, extra string) []seg {
		if on {
			v := []seg{{"●", m.th.pen(m.th.ok)}, {" " + t.on, m.th.pen(m.th.ink)}}
			if extra != "" {
				v = append(v, seg{" · " + extra, m.th.pen(m.th.ink3)})
			}
			return v
		}
		return []seg{{"○", m.th.pen(m.th.ink4)}, {" " + t.off, m.th.pen(m.th.ink3)}}
	}
	known := s.Access.URL != "" || s.Phase != Starting

	// Access
	var acc panel
	acc.title = t.access
	if !known {
		acc.rows = []row{{label: t.serverMode, value: unknown}, {label: t.password, value: unknown}, {label: t.mcp, value: unknown}}
	} else {
		lan := sw(s.Access.LAN, "")
		if s.Access.LAN != s.Access.LANSaved {
			// what it is now, and what it becomes when Prism restarts
			now, next := onOff(s.Access.LAN, t.on, t.off), onOff(s.Access.LANSaved, t.on, t.off)
			lan = []seg{{"◐", m.th.pen(m.th.warn)}, {" " + now, m.th.pen(m.th.ink3)}, {" → " + next, m.th.pen(m.th.ink)}}
		}
		pwd := sw(s.Access.Password, "")
		if s.Access.LAN && !s.Access.Password {
			pwd[0].p = m.th.pen(m.th.warn)
		}
		mcp := sw(s.Access.MCP, "")
		if s.Access.MCP {
			mcp = sw(true, t.keys(s.Access.MCPKeys))
		}
		acc.rows = []row{{label: t.serverMode, value: lan}, {label: t.password, value: pwd}, {label: t.mcp, value: mcp}}
	}

	// Gallery
	var gal panel
	gal.title = t.gallery
	lib := s.Library
	folder := t.folder
	switch {
	case lib.Path == "":
		gal.rows = []row{{label: folder, value: unknown}, {label: t.size, value: unknown}, {label: t.filesLabel, value: unknown}}
	case s.Phase == Starting && s.Step <= StepLibrary:
		gal.rows = []row{{label: folder, value: []seg{{lib.Path, m.th.pen(m.th.ink)}}}, {label: t.size, value: unknown}, {label: t.filesLabel, value: unknown}}
	case lib.Problem != nil:
		gal.rows = []row{
			{label: folder, value: []seg{{lib.Path, m.th.pen(m.th.ink)}}},
			{label: t.size, value: []seg{{"▲", m.th.pen(m.th.warn)}, {" " + t.notOpen, m.th.pen(m.th.ink2)}}},
		}
	default:
		size := []seg{{t.counting, m.th.pen(m.th.ink3)}}
		if lib.Size >= 0 {
			size = []seg{{bytesText(lib.Size), m.th.pen(m.th.ink)}}
		}
		gal.rows = []row{
			{label: folder, value: []seg{{lib.Path, m.th.pen(m.th.ink)}}},
			{label: t.size, value: size},
			{label: t.filesLabel, value: []seg{{groupDigits(lib.Files), m.th.pen(m.th.ink)}, {" · " + t.groups(lib.Groups), m.th.pen(m.th.ink3)}}},
		}
	}
	if known {
		if s.Web.Served {
			gal.rows = append(gal.rows, row{label: t.webApp, value: []seg{{"●", m.th.pen(m.th.ok)}, {" " + t.webServed, m.th.pen(m.th.ink)}}})
		} else {
			why := t.webReasons[min(int(s.Web.Reason), len(t.webReasons)-1)]
			if s.Web.Reason == WebUnreadable && s.Web.Detail != "" {
				why += ": " + s.Web.Detail
			}
			gal.rows = append(gal.rows, row{label: t.webApp, value: []seg{{"▲", m.th.pen(m.th.warn)}, {" " + t.webAPI, m.th.pen(m.th.ink)}}},
				row{text: why, tone: m.th.ink3, under: true})
		}
	}

	// Engine
	var eng panel
	eng.title = t.engine
	if len(s.Deps) == 0 {
		for _, n := range []string{"ONNX Runtime", "llama.cpp", "ffmpeg"} {
			eng.rows = append(eng.rows, row{label: n, value: unknown})
		}
	}
	for _, d := range s.Deps {
		var v []seg
		switch d.State {
		case DepOK:
			v = []seg{{d.Version, m.th.pen(m.th.ink2)}}
		case DepMissing:
			v = []seg{{"▲", m.th.pen(m.th.warn)}, {" " + t.depMissing, m.th.pen(m.th.ink)}}
		case DepMismatch:
			v = []seg{{"▲", m.th.pen(m.th.warn)}, {" " + d.Version, m.th.pen(m.th.ink)}, {" · " + t.depNeeds(d.Detail), m.th.pen(m.th.ink3)}}
		case DepFailed:
			v = []seg{{"×", m.th.pen(m.th.danger)}, {" " + t.depFailed, m.th.pen(m.th.ink)}}
		}
		eng.rows = append(eng.rows, row{label: d.Name, value: v})
	}
	if known {
		g := s.GPU
		var v []seg
		switch {
		case g.Name == "":
			v = []seg{{t.cpuOnly, m.th.pen(m.th.ink3)}}
		case !g.Enabled:
			v = []seg{{g.Name, m.th.pen(m.th.ink2)}, {" · " + t.gpuOff, m.th.pen(m.th.ink3)}}
		case g.Provider == "":
			v = []seg{{g.Name, m.th.pen(m.th.ink2)}, {" · CPU", m.th.pen(m.th.ink3)}}
		default:
			v = []seg{{g.Name, m.th.pen(m.th.ink2)}, {" · " + g.Provider, m.th.pen(m.th.ink3)}}
		}
		eng.rows = append(eng.rows, row{label: t.gpu, value: v, card: true})
		for _, md := range s.Models {
			k := min(int(md.Kind), 1)
			state := t.inUse
			if idle := m.now.Sub(md.LastUsed); idle > 30*time.Second {
				state = t.idle(t.minutes(idle))
			}
			eng.rows = append(eng.rows, row{label: t.modelKinds[k], value: []seg{{md.Name, m.th.pen(m.th.ink)}, {" · " + state, m.th.pen(m.th.ink3)}}})
		}
	}
	return []panel{acc, gal, eng}
}

// panelColumns is how many columns the panels take; it depends on the width alone, so nothing jumps when a value
// grows or shrinks.
func (m *model) panelColumns() int {
	inner := m.w - 2*margin
	switch {
	case inner >= 104:
		return 3
	case inner >= 66:
		return 2
	}
	return 1
}

// gridLayout places panels into columns: three side by side; or Access over Gallery beside Engine; or one column
// of as many as there are.
func gridLayout(cols, n int) [][]int {
	switch {
	case cols == 3 && n == 3:
		return [][]int{{0}, {1}, {2}}
	case cols == 2 && n == 3:
		return [][]int{{0, 1}, {2}}
	case cols >= 2 && n == 2:
		return [][]int{{0}, {1}}
	}
	one := make([]int, n)
	for i := range one {
		one[i] = i
	}
	return [][]int{one}
}

// fitPanels keeps the panels, in order, that fit whole into h rows stacked one above the other.
func fitPanels(ps []panel, w, h int) []panel {
	var out []panel
	used := 0
	for _, p := range ps {
		ph := panelHeight(p, w)
		if len(out) > 0 {
			ph++
		}
		if used+ph > h {
			break
		}
		used += ph
		out = append(out, p)
	}
	return out
}

// columns gives each column's left edge and width. Three columns are not equal: Access needs the least room and
// Engine the most (library versions, a graphics card, model names).
func (m *model) columns(cols int) [][2]int {
	const gap = 4
	inner := m.w - 2*margin
	var shares []float64
	switch cols {
	case 3:
		shares = []float64{0.27, 0.33, 0.40}
	case 2:
		shares = []float64{0.46, 0.54}
	default:
		shares = []float64{1}
	}
	room := inner - gap*(cols-1)
	out := make([][2]int, cols)
	x := margin
	for i, sh := range shares {
		w := int(float64(room) * sh)
		if i == cols-1 {
			w = m.w - margin - x
		}
		out[i] = [2]int{x, w}
		x += w + gap
	}
	return out
}

func (m *model) gridHeight(ps []panel, cols int) int {
	h := 0
	geo := m.columns(cols)
	for ci, col := range gridLayout(cols, len(ps)) {
		ch := 0
		for i, pi := range col {
			if i > 0 {
				ch++
			}
			ch += panelHeight(ps[pi], geo[ci][1])
		}
		h = max(h, ch)
	}
	return h
}

func panelHeight(p panel, w int) int {
	h := 1
	lw := labelWidth(p)
	for _, r := range p.rows {
		switch {
		case r.text != "" && r.under:
			h += len(wrap(r.text, max(1, w-lw)))
		case r.text != "":
			h += len(wrap(r.text, w))
		default:
			h++
		}
	}
	return h
}

// labelWidth is the room a panel's labels take, gap included.
func labelWidth(p panel) int {
	w := 0
	for _, r := range p.rows {
		if r.text == "" {
			w = max(w, width(r.label))
		}
	}
	return w + 2
}

func (m *model) drawGrid(c *canvas, y, h int, ps []panel, cols int) {
	geo := m.columns(cols)
	for ci, col := range gridLayout(cols, len(ps)) {
		py := y
		for i, pi := range col {
			if i > 0 {
				py++
			}
			py = m.drawPanel(c, geo[ci][0], py, geo[ci][1], y+h, ps[pi])
		}
	}
}

// drawPanel draws a panel's title over a hairline and its rows, stopping at row limit.
func (m *model) drawPanel(c *canvas, x, y, w, limit int, p panel) int {
	if y >= limit {
		return y
	}
	tx := c.text(x, y, p.title, m.th.pen(m.th.ink2).bold())
	m.drawRule(c, tx+1, y, x+w-tx-1)
	y++
	labelW := labelWidth(p)
	for _, r := range p.rows {
		if y >= limit {
			break
		}
		if r.text != "" {
			px, pw := x, w
			if r.under {
				px, pw = x+labelW, max(1, w-labelW)
			}
			for _, line := range wrap(r.text, pw) {
				if y >= limit {
					break
				}
				c.text(px, y, line, m.th.pen(r.tone))
				y++
			}
			continue
		}
		c.fit(x, y, labelW-1, r.label, m.th.pen(m.th.ink3))
		vx := x + labelW
		right := x + w
		if r.card && len(r.value) > 1 {
			r.value[0].s = shortCard(r.value[0].s, right-vx-width(r.value[1].s))
		}
		for i, sg := range r.value {
			s := sg.s
			if i == 0 && strings.ContainsAny(s, `\/`) && len(r.value) == 1 {
				s = truncateMiddle(s, right-vx) // a path keeps its drive and its last folder
			}
			if vx >= right {
				break
			}
			// a detail after the main value goes whole or not at all
			if i > 0 && strings.HasPrefix(s, " ") && vx+width(s) > right {
				break
			}
			vx = c.text(vx, y, truncate(s, right-vx), sg.p)
		}
		y++
	}
	return y
}

// wrap breaks prose into lines of at most w columns, at spaces when it has them (and anywhere in Chinese).
func wrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range splitWords(para) {
			if width(line)+width(word) > w && line != "" {
				lines = append(lines, strings.TrimRight(line, " "))
				line = strings.TrimLeft(word, " ")
				for width(line) > w {
					cut := truncate(line, w)
					cut = strings.TrimSuffix(cut, "…")
					lines = append(lines, cut)
					line = line[len(cut):]
				}
				continue
			}
			line += word
		}
		lines = append(lines, strings.TrimRight(line, " "))
	}
	return lines
}

// splitWords splits at spaces (keeping each space with the word before it) and around every wide character, so
// Chinese breaks between any two characters.
func splitWords(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		ch := string(r)
		if width(ch) > 1 {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			out = append(out, ch)
			continue
		}
		cur += ch
		if r == ' ' {
			out = append(out, cur)
			cur = ""
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// drawSteps draws the startup or shutdown checklist in place of the tasks.
func (m *model) drawSteps(c *canvas, y, limit int, title string, steps []string) {
	if y >= limit {
		return
	}
	tx := c.text(margin, y, title, m.th.pen(m.th.ink2).bold())
	c.repeat(tx+1, y, m.w-margin-tx-1, "─", m.th.pen(m.th.rule))
	y++
	for i, s := range steps {
		if y >= limit {
			return
		}
		var mark string
		var p pen
		switch {
		case i < m.snap.Step:
			mark, p = "●", m.th.pen(m.th.ok)
		case i == m.snap.Step:
			mark, p = m.spinner(), m.th.pen(m.th.star)
		default:
			mark, p = "○", m.th.pen(m.th.ink4)
		}
		c.text(margin, y, mark, p)
		tp := m.th.pen(m.th.ink3)
		if i == m.snap.Step {
			tp = m.th.pen(m.th.ink)
		} else if i < m.snap.Step {
			tp = m.th.pen(m.th.ink2)
		}
		x := c.text(margin+3, y, s, tp)
		if i == m.snap.Step {
			if detail := m.stepDetail(i); detail != "" {
				c.fit(x+3, y, m.w-margin-x-3, detail, m.th.pen(m.th.ink3))
			}
		}
		y++
	}
}

func (m *model) stepDetail(i int) string {
	s := m.snap
	if s.Phase == Starting && i == StepLibrary {
		return s.Library.Path
	}
	if s.Phase == Stopping && i == StepTasks {
		if n := m.activeTasks(); n > 0 {
			return m.t.nTasks(n)
		}
	}
	return ""
}

// drawHomeTasks draws the running and queued tasks, and returns the row after them.
func (m *model) drawHomeTasks(c *canvas, y, limit int) int {
	if y >= limit {
		return y
	}
	var active []Task
	running, queued := 0, 0
	for _, t := range m.snap.Tasks {
		switch t.State {
		case "running":
			running++
			active = append(active, t)
		case "queued":
			queued++
			active = append(active, t)
		}
	}
	tx := c.text(margin, y, m.t.tasks, m.th.pen(m.th.ink2).bold())
	sum := ""
	if running > 0 {
		sum = m.t.nRunning(running)
	}
	if queued > 0 {
		if sum != "" {
			sum += " · "
		}
		sum += m.t.nQueued(queued)
	}
	if sum != "" {
		tx = c.text(tx+2, y, sum, m.th.pen(m.th.ink3))
	}
	c.repeat(tx+1, y, m.w-margin-tx-1, "─", m.th.pen(m.th.rule))
	y++
	if len(active) == 0 {
		c.text(margin, y, m.t.nothingRunning, m.th.pen(m.th.ink3))
		if last := m.lastFinished(); last != nil {
			x := margin + width(m.t.nothingRunning) + 2
			c.text(x, y, "·", m.th.pen(m.th.ink4))
			m.drawFinishedInline(c, x+2, y, *last)
		}
		return y + 1
	}
	rows := limit - y
	shown := len(active)
	if shown > rows {
		shown = rows - 1 // the last row says how many more there are
		if shown < 1 {
			shown = min(rows, 1)
		}
	}
	cols := m.taskColumns(active)
	for i := 0; i < shown; i++ {
		m.drawTaskRow(c, y, active[i], cols)
		y++
	}
	if shown < len(active) {
		c.text(margin+3, y, m.t.moreTasks(len(active)-shown), m.th.pen(m.th.ink3))
		c.text(margin+3+width(m.t.moreTasks(len(active)-shown))+2, y, "/tasks", m.th.pen(m.th.ink4))
		y++
	}
	return y
}

func (m *model) lastFinished() *Task {
	for i := range m.snap.Tasks {
		t := m.snap.Tasks[i]
		if t.State == "done" || t.State == "failed" || t.State == "canceled" {
			return &m.snap.Tasks[i]
		}
	}
	return nil
}

// taskCols are the column positions shared by every task row on screen, so the bars line up.
type taskCols struct {
	typeX, subjX, barX, barW, numX int
}

func (m *model) taskColumns(ts []Task) taskCols {
	typeW := 0
	for _, t := range ts {
		typeW = max(typeW, width(m.taskType(t)))
	}
	var tc taskCols
	tc.typeX = margin + 3
	tc.subjX = tc.typeX + typeW + 3
	inner := m.w - margin - tc.subjX
	// the counts take 20 columns at the right; the bar takes what the subject leaves, within reason
	tc.numX = m.w - margin - 20
	tc.barW = min(36, max(10, inner/3))
	tc.barX = tc.numX - 2 - tc.barW
	if tc.barX-tc.subjX < 14 {
		tc.barW = max(0, tc.numX-2-(tc.subjX+14))
		tc.barX = tc.numX - 2 - tc.barW
	}
	return tc
}

func (m *model) taskType(t Task) string {
	if s, ok := m.t.taskTypes[t.Type]; ok {
		return s
	}
	return t.Type
}

func (m *model) taskSubject(t Task) string {
	var parts []string
	if len(t.Groups) > 0 {
		g := t.Groups[0]
		if len(t.Groups) > 1 {
			g += m.t.moreGroups(len(t.Groups))
		}
		parts = append(parts, g)
	}
	if t.Label != "" {
		parts = append(parts, t.Label)
	}
	return strings.Join(parts, " · ")
}

func (m *model) drawTaskRow(c *canvas, y int, t Task, tc taskCols) {
	m.drawTaskRowStage(c, y, t, tc, true)
}

func (m *model) drawTaskRowStage(c *canvas, y int, t Task, tc taskCols, withStage bool) {
	if t.State == "running" {
		c.text(margin, y, m.spinner(), m.th.pen(m.th.star))
	} else {
		c.text(margin, y, "○", m.th.pen(m.th.ink4))
	}
	c.text(tc.typeX, y, m.taskType(t), m.th.pen(m.th.ink))
	subj := m.taskSubject(t)
	stage := m.t.stages[t.Stage]
	if !withStage {
		stage = ""
	}
	limit := tc.barX - 2
	if t.State == "queued" {
		limit = m.w - margin
	}
	x := c.fit(tc.subjX, y, limit-tc.subjX, subj, m.th.pen(m.th.ink2))
	if stage != "" && t.State == "running" && x+5+width(stage) <= limit {
		x = c.text(x+2, y, "·", m.th.pen(m.th.ink4))
		c.text(x+2, y, stage, m.th.pen(m.th.ink3))
	}
	if t.State == "queued" {
		qx := max(x+3, tc.barX)
		c.text(qx, y, m.t.inLine(max(1, t.Queue)), m.th.pen(m.th.ink3))
		return
	}
	m.drawBar(c, tc.barX, y, tc.barW, t)
	m.drawCounts(c, tc.numX, y, m.w-margin, t)
}

// drawBar draws a thin progress bar: heavy line for what is done, a hairline for the rest, with a half step at
// the edge. A task whose size is not known yet shows a short run of light moving along the hairline.
func (m *model) drawBar(c *canvas, x, y, w int, t Task) {
	if w <= 0 {
		return
	}
	c.repeat(x, y, w, "─", m.th.pen(m.th.track))
	if t.Total <= 0 {
		phase := m.now.Sub(m.started).Seconds() * 0.7
		pos := (phase - math.Floor(phase)) * float64(w+6)
		for i := 0; i < w; i++ {
			d := math.Abs(float64(i) - pos + 3)
			if d < 3 {
				c.cell(x+i, y, "━", m.th.pen(mix(m.th.track, m.th.star, 1-d/3)))
			}
		}
		return
	}
	f := float64(t.Done) / float64(t.Total)
	halves := int(math.Round(clamp01(f) * float64(w*2)))
	for i := 0; i < halves/2; i++ {
		c.cell(x+i, y, "━", m.th.pen(m.th.star))
	}
	if halves%2 == 1 {
		c.cell(x+halves/2, y, "╸", m.th.pen(m.th.star))
	}
}

func (m *model) drawCounts(c *canvas, x, y, right int, t Task) {
	if t.Total <= 0 {
		return
	}
	p := percent(t.Done, t.Total)
	pct := groupDigits(p) + "%"
	px := right - width(pct)
	c.text(px, y, pct, m.th.pen(m.th.ink))
	var nums string
	if t.Bytes {
		nums = bytesText(t.Done) + " / " + bytesText(t.Total)
	} else {
		nums = groupDigits(t.Done) + " / " + groupDigits(t.Total)
	}
	if px-2-width(nums) >= x {
		c.right(px-2, y, nums, m.th.pen(m.th.ink3))
	}
}

// drawFinishedInline draws the last finished task in one quiet line: what it was and how it ended.
func (m *model) drawFinishedInline(c *canvas, x, y int, t Task) {
	mark, col := "●", m.th.ok
	switch t.State {
	case "failed":
		mark, col = "×", m.th.danger
	case "canceled":
		mark, col = "·", m.th.ink3
	}
	x = c.text(x, y, mark, m.th.pen(col))
	x = c.text(x+1, y, m.taskType(t), m.th.pen(m.th.ink3))
	if s := m.taskSubject(t); s != "" {
		x = c.fit(x+1, y, m.w-margin-x-12, s, m.th.pen(m.th.ink4))
	}
	if !t.Finished.IsZero() {
		c.text(x+2, y, m.t.ago(t.Finished, m.now), m.th.pen(m.th.ink4))
	}
}

// drawRule draws the hairline after a section title.
func (m *model) drawRule(c *canvas, x, y, w int) {
	c.repeat(x, y, w, "─", m.th.pen(m.th.rule))
}

// shortCard drops a graphics card's maker words (NVIDIA, GeForce, AMD, Radeon, Intel(R)) until it fits w.
func shortCard(name string, w int) string {
	for _, word := range []string{"NVIDIA ", "GeForce ", "AMD ", "Radeon(TM) ", "Intel(R) ", "Graphics "} {
		if width(name) <= w {
			break
		}
		name = strings.Replace(name, word, "", 1)
	}
	return name
}
