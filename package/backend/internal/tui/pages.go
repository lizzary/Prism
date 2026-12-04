package tui

import (
	"image/color"
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"
	"rsc.io/qr"
)

// ── log ──────────────────────────────────────────────────────────────────────────────────────────────────────────

type level int

const (
	levelDebug level = iota
	levelInfo
	levelWarn
	levelError
)

var levelNames = [4]string{"debug", "info", "warn", "error"}
var levelTags = [4]string{"DEBUG", "INFO", "WARN", "ERROR"}

func levelFor(l slog.Level) level {
	switch {
	case l >= slog.LevelError:
		return levelError
	case l >= slog.LevelWarn:
		return levelWarn
	case l >= slog.LevelInfo:
		return levelInfo
	}
	return levelDebug
}

func levelOf(s string) level {
	for i, n := range levelNames {
		if n == s {
			return level(i)
		}
	}
	return levelInfo
}

// logView is the state of the log page: the lowest level shown, how far back it is scrolled (counted in lines
// of the log; 0 follows new lines), and the filter text.
type logView struct {
	level   level
	back    int
	unseen  int
	finding bool
	query   []rune
	findX   int // where the cursor blinks in the find field
	findY   int
}

func (v *logView) match(r Record) bool {
	if levelFor(r.Level) < v.level {
		return false
	}
	if len(v.query) == 0 {
		return true
	}
	q := strings.ToLower(string(v.query))
	if strings.Contains(strings.ToLower(r.Msg), q) || strings.Contains(strings.ToLower(r.Module), q) {
		return true
	}
	for _, a := range r.Attrs {
		if strings.Contains(strings.ToLower(a.Key+"="+a.Value), q) {
			return true
		}
	}
	return false
}

// arrived keeps a scrolled-back view where it is when new lines come in, and counts them.
func (v *logView) arrived(m *model, fresh []Record) {
	if v.back == 0 {
		return
	}
	for _, r := range fresh {
		if v.match(r) {
			v.back++
			v.unseen++
		}
	}
	v.back = min(v.back, v.maxBack(m))
}

func (v *logView) visible(m *model) []Record {
	out := make([]Record, 0, len(m.records))
	for _, r := range m.records {
		if v.match(r) {
			out = append(out, r)
		}
	}
	return out
}

// scroll moves by d lines of the log: negative goes back in time. It stops where the oldest line is at the top.
func (v *logView) scroll(m *model, d int) {
	v.back = min(max(v.back-d, 0), v.maxBack(m))
	if v.back == 0 {
		v.unseen = 0
	}
}

// maxBack is how far back the log can scroll: until the lines from the oldest one fill the page.
func (v *logView) maxBack(m *model) int {
	lines := v.visible(m)
	rows := m.logRowsOnPage()
	w := m.w - 2*margin
	used, fit := 0, 0
	for _, r := range lines {
		used += len(m.logRows(r, w, true))
		if used > rows {
			break
		}
		fit++
	}
	return max(0, len(lines)-fit)
}

// logRowsOnPage is how many rows the log page has for lines.
func (m *model) logRowsOnPage() int { return max(1, m.h-2-1-5) }

func (v *logView) setLevel(m *model, l level) {
	v.level = l
	v.back, v.unseen = 0, 0
}

func (v *logView) findKey(m *model, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		v.finding, v.query = false, nil
		v.back, v.unseen = 0, 0
	case "enter":
		v.finding = false
	case "backspace":
		if len(v.query) > 0 {
			v.query = v.query[:len(v.query)-1]
		} else {
			v.finding = false
		}
		v.back, v.unseen = 0, 0
	case "ctrl+c":
		return m.quit()
	default:
		if k.Text != "" && k.Mod&^tea.ModShift == 0 {
			v.query = append(v.query, []rune(k.Text)...)
			v.back, v.unseen = 0, 0
		}
	}
	return nil
}

// pageKey handles the keys that belong to the page on screen. It reports false for keys it leaves alone.
func (m *model) pageKey(s string) (tea.Cmd, bool) {
	page := m.bodyHeight()
	switch m.page {
	case pageLog:
		v := &m.logView
		switch s {
		case "l":
			v.setLevel(m, (v.level+1)%4)
			m.say(m.t.levelSet(m.t.levels[v.level]), toastInfo)
		case "f", "ctrl+f":
			v.finding = true
		case "up", "k":
			v.scroll(m, -1)
		case "down", "j":
			v.scroll(m, 1)
		case "pgup", "b":
			v.scroll(m, -page/2)
		case "pgdown", "space":
			v.scroll(m, page/2)
		case "home", "g":
			v.scroll(m, -len(m.records))
		case "end", "G":
			v.back, v.unseen = 0, 0
		default:
			return nil, false
		}
		return nil, true
	case pageTasks:
		switch s {
		case "up", "k":
			m.taskTop = max(0, m.taskTop-1)
		case "down", "j":
			m.taskTop++
		case "pgup":
			m.taskTop = max(0, m.taskTop-page/2)
		case "pgdown":
			m.taskTop += page / 2
		case "home", "g":
			m.taskTop = 0
		default:
			return nil, false
		}
		return nil, true
	case pageAccess:
		n := len(m.snap.Access.Addresses)
		switch s {
		case "left", "up":
			if n > 0 {
				m.address = (m.address + n) % (n + 1)
				m.addressChosen = true
			}
		case "right", "down":
			if n > 0 {
				m.address = (m.address + 1) % (n + 1)
				m.addressChosen = true
			}
		default:
			return nil, false
		}
		return nil, true
	}
	return nil, false
}

// bodyHeight is the number of rows a page has between its header and the command line.
func (m *model) bodyHeight() int { return max(1, m.h-2-1-3) }

func (m *model) drawLog(c *canvas, bottom int) {
	y := m.drawPageHeader(c, m.t.pages[pageLog])
	v := &m.logView
	// the level control and the find field under the header
	x := margin
	for i, name := range m.t.levels {
		if i > 0 {
			x = c.text(x, y, "  ", pen{})
		}
		p := m.th.pen(m.th.ink4)
		switch {
		case level(i) == v.level:
			p = m.th.pen(m.th.ink).bold()
		case level(i) > v.level:
			p = m.th.pen(m.th.ink3)
		}
		if level(i) == v.level {
			c.repeat(x, y+1, width(name), "▔", m.th.pen(levelColour(m.th, level(i))))
		}
		x = c.text(x, y, name, p)
	}
	fx := x + 5
	if v.finding || len(v.query) > 0 {
		fx = c.text(fx, y, m.t.find, m.th.pen(m.th.ink3))
		q := string(v.query)
		end := c.text(fx+1, y, q, m.th.pen(m.th.star))
		v.findX, v.findY = 0, y
		if v.finding {
			v.findX = end
		}
	}
	// following, or how many lines arrived below
	var status string
	var sp pen
	if v.back == 0 {
		status, sp = "● "+m.t.following, m.th.pen(m.th.ink3)
	} else {
		status, sp = "↓ "+m.t.newLines(v.unseen)+" · End "+m.t.latest, m.th.pen(m.th.star)
		if v.unseen == 0 {
			status, sp = "End "+m.t.latest, m.th.pen(m.th.ink3)
		}
	}
	c.right(m.w-margin, y, status, sp)
	y += 2

	lines := v.visible(m)
	limit := bottom - 1
	if len(lines) == 0 {
		msg := m.t.noLogs
		if len(m.records) > 0 {
			msg = m.t.noLogsLevel
			if len(v.query) > 0 {
				msg = m.t.noMatch(string(v.query))
			}
		}
		c.text(margin, y, msg, m.th.pen(m.th.ink3))
		return
	}
	w := m.w - 2*margin
	rows := limit - y
	// lay out lines from the newest in view backwards until the screen is full
	var blocks [][][]seg
	used := 0
	for i := len(lines) - 1 - v.back; i >= 0 && used < rows; i-- {
		b := m.logRows(lines[i], w, true)
		blocks = append(blocks, b)
		used += len(b)
	}
	// when it all fits it starts at the top, like any page; otherwise the newest line sits at the bottom
	yy := y
	if used > rows {
		yy = limit - used
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		for _, r := range blocks[i] {
			if yy >= y && yy < limit {
				m.drawSegs(c, margin, yy, margin+w, r)
			}
			yy++
		}
	}
}

func levelColour(th theme, l level) color.RGBA {
	switch l {
	case levelDebug:
		return th.ink4
	case levelWarn:
		return th.warn
	case levelError:
		return th.danger
	}
	return th.cobalt
}

// logRows lays a record out as rows of coloured runs: time, level, module, then the message and its attributes,
// wrapped under the message.
func (m *model) logRows(r Record, w int, full bool) [][]seg {
	th := m.th
	l := levelFor(r.Level)
	var head []seg
	head = append(head, seg{r.Time.Format("15:04:05"), th.pen(th.ink4)}, seg{"  ", pen{}})
	if full {
		head = append(head, seg{pad(levelTags[l], 5), th.pen(levelColour(th, l))}, seg{"  ", pen{}})
		head = append(head, seg{pad(truncate(r.Module, 9), 9), th.pen(th.ink3)}, seg{"  ", pen{}})
	} else if l >= levelWarn {
		head = append(head, seg{levelTags[l], th.pen(levelColour(th, l))}, seg{"  ", pen{}})
	}
	indent := 0
	for _, s := range head {
		indent += width(s.s)
	}
	msgPen := th.pen(th.ink)
	if l == levelDebug {
		msgPen = th.pen(th.ink3)
	}
	if !full {
		msgPen = th.pen(th.ink2)
	}
	body := []seg{{r.Msg, msgPen}}
	for _, a := range r.Attrs {
		body = append(body, seg{"  " + a.Key + "=", th.pen(th.ink4)}, seg{quoteValue(a.Value), th.pen(th.ink3)})
	}
	if full && len(m.logView.query) > 0 {
		body = litMatches(body, string(m.logView.query), th.pen(th.star).bold())
	}
	if !full || w-indent < 20 {
		return [][]seg{append(head, body...)}
	}
	rows := wrapSegs(body, w-indent)
	out := make([][]seg, len(rows))
	for i, rw := range rows {
		if i == 0 {
			out[i] = append(append([]seg{}, head...), rw...)
		} else {
			out[i] = append([]seg{{strings.Repeat(" ", indent), pen{}}}, rw...)
		}
	}
	return out
}

// litMatches splits runs where they contain q (ignoring case) and gives the matches pen lit.
func litMatches(in []seg, q string, lit pen) []seg {
	var out []seg
	lq := strings.ToLower(q)
	for _, s := range in {
		text, low := s.s, strings.ToLower(s.s)
		if len(low) != len(text) {
			low, lq = text, q // lowering changed the length: match exactly instead
		}
		for {
			i := strings.Index(low, lq)
			if i < 0 || lq == "" {
				out = append(out, seg{text, s.p})
				break
			}
			if i > 0 {
				out = append(out, seg{text[:i], s.p})
			}
			out = append(out, seg{text[i : i+len(lq)], lit})
			text, low = text[i+len(lq):], low[i+len(lq):]
			if text == "" {
				break
			}
		}
	}
	return out
}

// drawLogLine draws a record on one row, cut at the right edge.
func (m *model) drawLogLine(c *canvas, x, y, w int, r Record, full bool) {
	m.drawSegs(c, x, y, x+w, m.logRows(r, w, full)[0])
}

func (m *model) drawSegs(c *canvas, x, y, right int, segs []seg) {
	for _, s := range segs {
		if x >= right {
			return
		}
		if width(s.s) > right-x {
			c.text(x, y, truncate(s.s, right-x), s.p)
			return
		}
		x = c.text(x, y, s.s, s.p)
	}
}

// wrapSegs wraps coloured runs to width w, breaking at spaces (and anywhere in Chinese).
func wrapSegs(in []seg, w int) [][]seg {
	var rows [][]seg
	var cur []seg
	cw := 0
	push := func(s string, p pen) {
		if len(cur) > 0 && cur[len(cur)-1].p == p {
			cur[len(cur)-1].s += s
		} else {
			cur = append(cur, seg{s, p})
		}
		cw += width(s)
	}
	for _, sg := range in {
		for _, word := range splitWords(sg.s) {
			ww := width(word)
			if cw+width(strings.TrimRight(word, " ")) > w && cw > 0 {
				rows = append(rows, cur)
				cur, cw = nil, 0
				word = strings.TrimLeft(word, " ")
				ww = width(word)
			}
			for ww > w {
				part := strings.TrimSuffix(truncate(word, w), "…")
				push(part, sg.p)
				rows = append(rows, cur)
				cur, cw = nil, 0
				word = word[len(part):]
				ww = width(word)
			}
			if word != "" {
				push(word, sg.p)
			}
		}
	}
	if len(cur) > 0 || len(rows) == 0 {
		rows = append(rows, cur)
	}
	return rows
}

// ── tasks ────────────────────────────────────────────────────────────────────────────────────────────────────────

// taskLine is one row of the tasks page: a section title, a task, or the quiet line under a task.
type taskLine struct {
	title  string
	task   *Task
	detail *Task
}

func (m *model) taskLines() []taskLine {
	var running, queued, finished []*Task
	for i := range m.snap.Tasks {
		t := &m.snap.Tasks[i]
		switch t.State {
		case "running":
			running = append(running, t)
		case "queued":
			queued = append(queued, t)
		default:
			finished = append(finished, t)
		}
	}
	var out []taskLine
	add := func(title string, ts []*Task, details bool) {
		if len(ts) == 0 {
			return
		}
		if len(out) > 0 {
			out = append(out, taskLine{})
		}
		out = append(out, taskLine{title: title})
		for _, t := range ts {
			out = append(out, taskLine{task: t})
			if details {
				out = append(out, taskLine{detail: t})
			}
		}
	}
	add(m.t.runningTitle, running, true)
	add(m.t.queuedTitle, queued, false)
	add(m.t.finished, finished, false)
	return out
}

func (m *model) drawTasks(c *canvas, bottom int) {
	y := m.drawPageHeader(c, m.t.pages[pageTasks])
	lines := m.taskLines()
	if len(lines) == 0 {
		c.text(margin, y, m.t.nothingRunning, m.th.pen(m.th.ink3))
		return
	}
	tc := m.taskColumns(m.snap.Tasks)
	rows := bottom - 1 - y
	m.taskTop = min(m.taskTop, max(0, len(lines)-rows))
	for i := m.taskTop; i < len(lines) && y < bottom-1; i++ {
		l := lines[i]
		switch {
		case l.title != "":
			tx := c.text(margin, y, l.title, m.th.pen(m.th.ink2).bold())
			c.repeat(tx+1, y, m.w-margin-tx-1, "─", m.th.pen(m.th.rule))
		case l.task != nil && (l.task.State == "running" || l.task.State == "queued"):
			m.drawTaskRowStage(c, y, *l.task, tc, false)
		case l.task != nil:
			m.drawFinishedRow(c, y, *l.task, tc)
		case l.detail != nil:
			m.drawTaskDetail(c, y, *l.detail, tc)
		}
		y++
	}
	if m.taskTop+rows < len(lines) {
		c.right(m.w-margin, bottom-1, "↓ "+m.t.moreTasks(len(lines)-m.taskTop-rows), m.th.pen(m.th.ink4))
	}
}

func (m *model) drawTaskDetail(c *canvas, y int, t Task, tc taskCols) {
	var parts []string
	if s := m.t.stages[t.Stage]; s != "" {
		parts = append(parts, s)
	}
	if !t.Started.IsZero() {
		parts = append(parts, m.t.started(t.Started.Format("15:04")))
	}
	if left, ok := m.timeLeft(t); ok {
		parts = append(parts, m.t.left(left))
	}
	c.fit(tc.subjX, y, m.w-margin-tc.subjX, strings.Join(parts, " · "), m.th.pen(m.th.ink3))
}

func (m *model) drawFinishedRow(c *canvas, y int, t Task, tc taskCols) {
	mark, col, word := "●", m.th.ok, ""
	switch t.State {
	case "failed":
		mark, col, word = "×", m.th.danger, m.t.taskFailed
	case "canceled":
		mark, col, word = "·", m.th.ink3, m.t.taskCanceled
	}
	c.text(margin, y, mark, m.th.pen(col))
	c.text(tc.typeX, y, m.taskType(t), m.th.pen(m.th.ink2))
	when := ""
	if !t.Finished.IsZero() {
		when = m.t.ago(t.Finished, m.now)
	}
	right := m.w - margin
	if when != "" {
		right = c.right(right, y, when, m.th.pen(m.th.ink4)) - 2
	}
	subj := m.taskSubject(t)
	if t.State == "done" && t.Total > 0 {
		amount := m.t.files(int(t.Total))
		if t.Bytes {
			amount = bytesText(t.Total)
		}
		if subj != "" {
			subj += " · "
		}
		subj += amount
	}
	if word != "" {
		e := word
		if t.Error != "" {
			e += " · " + t.Error
		}
		right = c.right(right, y, e, m.th.pen(col)) - 2
	}
	c.fit(tc.subjX, y, right-tc.subjX, subj, m.th.pen(m.th.ink3))
}

// ── access ───────────────────────────────────────────────────────────────────────────────────────────────────────

func (m *model) drawAccess(c *canvas, bottom int) {
	y := m.drawPageHeader(c, m.t.pages[pageAccess])
	a := m.snap.Access
	t := m.t
	labelW := 0
	for _, l := range []string{t.thisComputer, t.network, t.serverMode, t.password, t.mcp} {
		labelW = max(labelW, width(l))
	}
	labelW += 3
	// the QR code is for a phone, so it shows a local network address (never this computer's own)
	if a.LAN && len(a.Addresses) > 0 && m.address == 0 && !m.addressChosen {
		m.address = 1
	}
	var code *qr.Code
	url := ""
	if m.address > 0 && m.address <= len(a.Addresses) {
		url = a.Addresses[m.address-1].URL
		code, _ = qr.Encode(url, qr.L)
	}
	qrW := 0
	if code != nil {
		qrW = code.Size + 4
	}
	right := m.w - margin
	showQR := code != nil && m.w-2*margin >= labelW+44+qrW+4 && bottom-1-y >= (qrW+1)/2+2
	if showQR {
		right = m.w - margin - qrW - 4
	}
	// addresses
	tx := c.text(margin, y, t.addresses, m.th.pen(m.th.ink2).bold())
	c.repeat(tx+1, y, right-tx-1, "─", m.th.pen(m.th.rule))
	y++
	choice := a.LAN && len(a.Addresses) > 0
	addrRow := func(i int, label, url string) {
		sel := m.address == i && choice
		m.clickable(margin, right, y, func(m *model) tea.Cmd {
			m.address, m.addressChosen = i, true
			return nil
		})
		if sel {
			c.text(margin, y, "›", m.th.pen(m.th.star).bold())
		}
		c.text(margin+2, y, label, m.th.pen(onOffPen(sel, m.th.ink, m.th.ink3)))
		p := m.th.pen(m.th.ink).to(url)
		if sel || !choice {
			p = p.bold()
		}
		c.fit(margin+2+labelW, y, right-margin-2-labelW, url, p)
		y++
	}
	if a.URL == "" {
		c.text(margin+2, y, "—", m.th.pen(m.th.ink4))
		y++
	} else {
		addrRow(0, t.thisComputer, a.URL)
	}
	if a.LAN {
		for i, ad := range a.Addresses {
			addrRow(i+1, m.netName(ad), ad.URL)
		}
		if len(a.Addresses) == 0 {
			c.text(margin+2, y, t.noAddresses, m.th.pen(m.th.ink3))
			y++
		}
	}
	if a.Wanted > 0 && a.Wanted != a.Port {
		y = m.drawProse(c, margin+2, y, right, t.portMoved(a.Wanted, a.Port), m.th.ink3)
	}
	if !a.LAN {
		y++
		msg := t.lanTurnOn
		if a.LANSaved {
			msg = t.lanPendingOn
		}
		y = m.drawProse(c, margin+2, y, right, msg, m.th.ink3)
	} else if !a.LANSaved {
		y++
		y = m.drawProse(c, margin+2, y, right, t.lanPendingOff, m.th.warn)
	}
	y++
	// switches
	tx = c.text(margin, y, t.access, m.th.pen(m.th.ink2).bold())
	c.repeat(tx+1, y, right-tx-1, "─", m.th.pen(m.th.rule))
	y++
	sw := func(label string, on bool, extra, note string, warn bool) {
		if y >= bottom-1 {
			return
		}
		c.text(margin+2, y, label, m.th.pen(m.th.ink3))
		x := margin + 2 + labelW
		dot, dp := "○", m.th.pen(m.th.ink4)
		word := t.off
		if on {
			dot, dp, word = "●", m.th.pen(m.th.ok), t.on
		}
		if warn {
			dp = m.th.pen(m.th.warn)
		}
		x = c.text(x, y, dot, dp)
		x = c.text(x+1, y, word, m.th.pen(onOffPen(on, m.th.ink, m.th.ink3)))
		if extra != "" {
			x = c.text(x, y, " · "+extra, m.th.pen(m.th.ink3))
		}
		nx := margin + 2 + labelW + 18
		if nx < x+3 {
			nx = x + 3
		}
		c.fit(nx, y, right-nx, note, m.th.pen(m.th.ink4))
		y++
	}
	lanWord := ""
	if a.LAN != a.LANSaved {
		lanWord = onOff(a.LANSaved, t.onAfterRestart, t.offAfterRestart)
	}
	sw(t.serverMode, a.LAN, lanWord, onOff(a.LAN, "/lan off", "/lan on"), a.LAN != a.LANSaved)
	sw(t.password, a.Password, "", onOff(a.Password, t.pwdOnNote, t.pwdOffNote), a.LAN && !a.Password)
	mcpExtra := ""
	if a.MCP {
		mcpExtra = t.keys(a.MCPKeys)
	}
	sw(t.mcp, a.MCP, mcpExtra, onOff(a.MCP, a.MCPURL, t.mcpOffNote), false)
	if a.LAN && !a.Password && y < bottom-2 {
		y++
		m.drawProse(c, margin+2, y, right, t.suggestPassword, m.th.warn)
	}
	if showQR {
		m.drawQR(c, m.w-margin-qrW, 3, code, url)
	}
}

func onOffPen(on bool, a, b color.RGBA) color.RGBA {
	if on {
		return a
	}
	return b
}

// drawProse draws wrapped text and returns the row after it.
func (m *model) drawProse(c *canvas, x, y, right int, s string, col color.RGBA) int {
	for _, line := range wrap(s, right-x) {
		c.text(x, y, line, m.th.pen(col))
		y++
	}
	return y
}

// drawQR draws a QR code two modules to a cell. On a dark terminal it paints the light modules (and the quiet zone
// around them) so the code reads dark-on-light for the phone's camera; on a light terminal it paints the dark ones.
func (m *model) drawQR(c *canvas, x, y int, code *qr.Code, url string) {
	size := code.Size + 4 // two modules of quiet zone at each side
	dark := func(mx, my int) bool {
		mx, my = mx-2, my-2
		if mx < 0 || my < 0 || mx >= code.Size || my >= code.Size {
			return false
		}
		return code.Black(mx, my)
	}
	p := pen{fg: m.th.ink}
	if !m.th.dark {
		p = pen{fg: rgb(0x10141c)}
	}
	// paint the light modules on a dark terminal, the dark ones on a light terminal
	painted := func(mx, my int) bool {
		if my >= size {
			return false
		}
		return dark(mx, my) != m.th.dark
	}
	for row := 0; row < (size+1)/2; row++ {
		for col := 0; col < size; col++ {
			pt, pb := painted(col, row*2), painted(col, row*2+1)
			switch {
			case pt && pb:
				c.cell(x+col, y+row, "█", p)
			case pt:
				c.cell(x+col, y+row, "▀", p)
			case pb:
				c.cell(x+col, y+row, "▄", p)
			}
		}
	}
	cy := y + (size+1)/2 + 1
	cx := x + (size-width(m.t.scan))/2
	c.text(cx, cy, m.t.scan, m.th.pen(m.th.ink2))
	c.fit(x+(size-min(size, width(url)))/2, cy+1, size, url, m.th.pen(m.th.ink4))
}

// ── help ─────────────────────────────────────────────────────────────────────────────────────────────────────────

func (m *model) drawHelp(c *canvas, bottom int) {
	y := m.drawPageHeader(c, m.t.pages[pageHelp])
	t := m.t
	two := m.w >= 110
	colW := m.w - 2*margin
	if two {
		colW = (m.w - 2*margin - 6) / 2
	}
	// commands
	syntax := func(cmd command) string {
		if cmd.name == "log" {
			return "/log [" + t.levelArg + "]"
		}
		return m.commandSuggestion(cmd, 0).syntax
	}
	synW := 0
	for _, cmd := range commands {
		synW = max(synW, width(syntax(cmd)))
	}
	x := margin
	cy := y
	tx := c.text(x, cy, t.helpCommands, m.th.pen(m.th.ink2).bold())
	c.repeat(tx+1, cy, x+colW-tx-1, "─", m.th.pen(m.th.rule))
	cy++
	for _, cmd := range commands {
		if cy >= bottom-1 {
			break
		}
		s := m.commandSuggestion(cmd, 0)
		name, args, _ := strings.Cut(syntax(cmd), " ")
		nx := c.text(x, cy, name, m.th.pen(m.th.ink))
		if args != "" {
			c.text(nx+1, cy, args, m.th.pen(m.th.ink3))
		}
		desc := s.desc
		if cmd.name == "log" {
			desc += t.levelList
		}
		for _, line := range wrap(desc, colW-synW-3) {
			if cy >= bottom-1 {
				break
			}
			c.text(x+synW+3, cy, line, m.th.pen(m.th.ink3))
			cy++
		}
	}
	// keys
	ky := cy + 1
	kx := margin
	if two {
		ky, kx = y, margin+colW+6
	}
	if ky >= bottom-1 {
		return
	}
	tx = c.text(kx, ky, t.helpKeys, m.th.pen(m.th.ink2).bold())
	c.repeat(tx+1, ky, kx+colW-tx-1, "─", m.th.pen(m.th.rule))
	ky++
	keyW := 0
	for _, k := range t.keyHelp {
		keyW = max(keyW, width(k[0]))
	}
	for _, k := range t.keyHelp {
		if ky >= bottom-1 {
			break
		}
		c.text(kx, ky, k[0], m.th.pen(m.th.ink))
		for _, line := range wrap(k[1], colW-keyW-3) {
			if ky >= bottom-1 {
				break
			}
			c.text(kx+keyW+3, ky, line, m.th.pen(m.th.ink3))
			ky++
		}
	}
}
