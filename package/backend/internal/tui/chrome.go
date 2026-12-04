package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The parts every page shares: the page tabs at the top right, the command line and the line of hints at the
// bottom, the command menu that opens above the command line, and the questions and messages that take its place.

const margin = 2 // columns left free at each side

// draw renders the whole screen.
func (m *model) draw(c *canvas) {
	if m.w < 30 || m.h < 8 {
		c.fit(0, 0, m.w, "Prism", m.th.pen(m.th.ink).bold())
		return
	}
	bottom := m.h - 2 // the command line
	switch m.page {
	case pageHome:
		m.drawHome(c, bottom)
	case pageLog:
		m.drawLog(c, bottom)
	case pageTasks:
		m.drawTasks(c, bottom)
	case pageAccess:
		m.drawAccess(c, bottom)
	case pageHelp:
		m.drawHelp(c, bottom)
	}
	m.drawCommandLine(c, bottom)
	m.drawHints(c, m.h-1)
	if m.prompt.menuOpen() && m.confirm == confirmNone {
		m.drawMenu(c, bottom)
	}
}

// tabsWidth is how wide the page tabs are drawn at this width.
func (m *model) tabsWidth() int {
	w := 0
	for i, name := range m.t.pages {
		if i > 0 {
			w += 3
		}
		w += width(name)
		if m.w >= 110 {
			w += 2
		}
	}
	return w
}

// drawTabs draws the page tabs ending at the right margin; the current page is bright with a small bar of
// starlight under it.
func (m *model) drawTabs(c *canvas, y int) {
	x := m.w - margin - m.tabsWidth()
	for i, name := range m.t.pages {
		if i > 0 {
			x += 3
		}
		start := x
		cur := page(i) == m.page
		if m.w >= 110 {
			x = c.text(x, y, string(rune('1'+i)), m.th.pen(m.th.ink4))
			x++
		}
		p := m.th.pen(m.th.ink3)
		if cur {
			p = m.th.pen(m.th.ink).bold()
			c.repeat(x, y+1, width(name), "▔", m.th.pen(m.th.star))
		}
		x = c.text(x, y, name, p)
		pg := page(i)
		m.clickable(start, x, y, func(m *model) tea.Cmd { m.page = pg; return nil })
	}
}

// drawPageHeader is the top of every page but the home page: a small prism, Prism's name and the page's, and the
// tabs. It returns the first row below it.
func (m *model) drawPageHeader(c *canvas, title string) int {
	x := margin
	c.cell(x, 1, "▟", pen{fg: m.th.body})
	c.cell(x+1, 1, "▙", pen{fg: m.th.facet})
	x = c.text(x+3, 1, "Prism", m.th.pen(m.th.ink).bold())
	x = c.text(x+2, 1, "·", m.th.pen(m.th.ink4))
	c.text(x+2, 1, title, m.th.pen(m.th.ink2))
	m.drawTabs(c, 1)
	return 3
}

// drawCommandLine draws the command line, or the question waiting there.
func (m *model) drawCommandLine(c *canvas, y int) {
	x0, w := margin-1, m.w-2*(margin-1)
	if m.confirm != confirmNone {
		bg := mix(m.th.bg, m.th.warn, 0.13)
		c.fill(x0, y, w, 1, pen{bg: bg})
		c.cell(x0, y, "▌", pen{fg: m.th.warn, bg: bg})
		running, queued := m.taskCounts()
		title, body := m.t.quitTitle, m.t.quitBody(running, queued)
		if m.confirm == confirmPassword {
			title, body = m.t.pwdTitle, m.t.pwdBody
		}
		x := c.text(x0+2, y, title, pen{fg: m.th.ink, bg: bg}.bold())
		c.textIn(x+2, y, x0+w-1, truncate(body, x0+w-1-(x+2)), pen{fg: m.th.ink2, bg: bg})
		return
	}
	bg := m.th.field
	c.fill(x0, y, w, 1, pen{bg: bg})
	c.text(x0+1, y, "›", pen{fg: m.th.star, bg: bg}.bold())
	tx := x0 + 3
	if !m.prompt.typing() {
		c.text(tx, y, m.t.typeSlash, pen{fg: m.th.ink4, bg: bg})
		return
	}
	text := string(m.prompt.text)
	end := c.textIn(tx, y, x0+w-1, text, pen{fg: m.th.ink, bg: bg})
	// the rest of the best suggestion, faint, after what was typed (→ or Tab takes it)
	if m.prompt.menuOpen() && m.prompt.cur == len(m.prompt.text) {
		if s := m.suggestions(); len(s) > 0 && m.prompt.sel < len(s) {
			full := s[m.prompt.sel].text
			if rest, ok := strings.CutPrefix(full, strings.ToLower(text)); ok && rest != "" {
				c.textIn(end, y, x0+w-1, rest, pen{fg: m.th.ink4, bg: bg})
			}
		}
	}
}

// cursor is where the terminal's cursor blinks: in the command line while a command is typed.
func (m *model) cursor() (int, int, bool) {
	if m.confirm != confirmNone || m.w < 30 || m.h < 8 {
		return 0, 0, false
	}
	if m.page == pageLog && m.logView.finding {
		return m.logView.findX, m.logView.findY, m.logView.findX > 0
	}
	if !m.prompt.typing() {
		return 0, 0, false
	}
	return margin + 2 + width(string(m.prompt.text[:m.prompt.cur])), m.h - 2, true
}

// drawHints draws the bottom line: a message when there is one, otherwise the keys that matter here.
func (m *model) drawHints(c *canvas, y int) {
	x := margin
	if m.confirm != confirmNone {
		keys := m.t.quitKeys
		if m.confirm == confirmPassword {
			keys = m.t.pwdKeys
		}
		m.drawKeys(c, x, y, keys)
		return
	}
	if m.toast.text != "" && m.now.Before(m.toast.until) {
		mark, col := "●", m.th.ok
		switch m.toast.kind {
		case toastInfo:
			mark, col = "·", m.th.ink3
		case toastWarn:
			mark, col = "!", m.th.warn
		case toastError:
			mark, col = "×", m.th.danger
		}
		x = c.text(x, y, mark, m.th.pen(col).bold())
		c.fit(x+1, y, m.w-margin-x-1, m.toast.text, m.th.pen(m.th.ink2))
		return
	}
	if m.snap.Phase == Stopping && m.quitAsked {
		c.fit(x, y, m.w-2*margin, m.t.forceAgain, m.th.pen(m.th.ink3))
		return
	}
	if m.prompt.typing() {
		m.drawKeys(c, x, y, m.t.typingHints)
		return
	}
	var hints string
	switch m.page {
	case pageLog:
		if m.logView.finding {
			hints = m.t.findHint
		} else {
			hints = m.t.logHints
		}
	case pageTasks:
		hints = m.t.taskHints
	case pageAccess:
		if m.snap.Access.LAN && len(m.snap.Access.Addresses) > 0 {
			hints = m.t.accessHints
		}
	}
	general := m.generalHints()
	if m.page == pageLog && m.logView.finding {
		m.drawKeys(c, x, y, hints)
		return
	}
	if hints != "" {
		x = m.drawKeys(c, x, y, hints)
		if x+3+width(general) <= m.w-margin {
			c.text(x+1, y, "·", m.th.pen(m.th.ink4))
			m.drawKeys(c, x+3, y, general)
		}
		return
	}
	m.drawKeys(c, x, y, general)
}

func (m *model) generalHints() string {
	t := m.t
	if m.page == pageHome {
		return "o " + t.open + " · c " + t.copyKey + " · l " + t.logKey + " · / " + t.commands + " · ? " + t.help + " · q " + t.quit
	}
	return "Esc " + t.back + " · / " + t.commands + " · q " + t.quit
}

// drawKeys draws "key description · key description": keys brighter than what they do. It stops before the
// right margin and returns where it ended.
func (m *model) drawKeys(c *canvas, x, y int, s string) int {
	right := m.w - margin
	parts := strings.Split(s, " · ")
	for i, part := range parts {
		if i > 0 {
			if x+3 > right {
				break
			}
			x = c.textIn(x, y, right, " · ", m.th.pen(m.th.ink4))
		}
		key, desc, _ := strings.Cut(part, " ")
		if x+width(part) > right {
			break
		}
		x = c.textIn(x, y, right, key, m.th.pen(m.th.ink2))
		if desc != "" {
			x = c.textIn(x+1, y, right, desc, m.th.pen(m.th.ink3))
		}
	}
	return x
}

// drawMenu draws the command menu just above the command line, on the same field colour so the two read as one.
func (m *model) drawMenu(c *canvas, bottom int) {
	sugg := m.suggestions()
	if len(sugg) == 0 {
		return
	}
	rows := min(len(sugg), 8, bottom-2)
	if rows <= 0 {
		return
	}
	p := &m.prompt
	p.sel = min(p.sel, len(sugg)-1)
	if p.sel < p.top {
		p.top = p.sel
	}
	if p.sel >= p.top+rows {
		p.top = p.sel - rows + 1
	}
	p.top = min(p.top, len(sugg)-rows)
	synW := 0
	for _, s := range sugg {
		synW = max(synW, width(s.syntax))
	}
	x0, w := margin-1, m.w-2*(margin-1)
	top := bottom - rows - 1
	c.fill(x0, top, w, rows+1, pen{bg: m.th.field})
	for i := 0; i < rows; i++ {
		s := sugg[p.top+i]
		y := top + i
		idx := p.top + i
		m.clickable(x0, x0+w, y, func(m *model) tea.Cmd {
			m.prompt.sel = idx
			return m.prompt.key(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		})
		bg := m.th.field
		if p.top+i == p.sel {
			bg = m.th.select_
			c.fill(x0, y, w, 1, pen{bg: bg})
			c.text(x0+1, y, "›", pen{fg: m.th.star, bg: bg}.bold())
		}
		x := x0 + 3
		matched := min(s.match, len(s.syntax))
		c.text(x, y, s.syntax[:matched], pen{fg: m.th.star, bg: bg})
		c.text(x+width(s.syntax[:matched]), y, s.syntax[matched:], pen{fg: m.th.ink, bg: bg})
		dx := x + synW + 3
		right := x0 + w - 1
		if s.current {
			tag := m.t.current
			right -= width(tag) + 1
			c.text(right+1, y, tag, pen{fg: m.th.ok, bg: bg})
		}
		if dx < right-4 {
			c.textIn(dx, y, right, truncate(s.desc, right-dx), pen{fg: m.th.ink3, bg: bg})
		}
	}
	if len(sugg) > rows {
		c.right(x0+w-1, top+rows, m.t.shown(p.sel+1, len(sugg)), pen{fg: m.th.ink4, bg: m.th.field})
	}
}

// hostPort strips the scheme from a URL for the window title.
func hostPort(url string) string {
	if i := strings.Index(url, "://"); i >= 0 {
		return url[i+3:]
	}
	return url
}
