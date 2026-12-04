package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// command is one slash command. Arguments, when a command takes them, are a fixed choice.
type command struct {
	name     string
	args     []string
	optional bool // the command also runs without an argument
}

// commands, in the order the menu lists them: pages first, then what changes something.
var commands = []command{
	{name: "help"},
	{name: "log", args: []string{"debug", "info", "warn", "error"}, optional: true},
	{name: "tasks"},
	{name: "access"},
	{name: "home"},
	{name: "open"},
	{name: "lan", args: []string{"on", "off"}},
	{name: "mcp", args: []string{"on", "off"}},
	{name: "reset_pwd"},
	{name: "quit"},
}

// suggestion is one line of the command menu.
type suggestion struct {
	text    string // what the command line becomes
	syntax  string // how the menu shows it ("/lan on|off")
	desc    string
	match   int  // how many leading characters of syntax match what was typed
	current bool // the argument names the state things are already in
	ready   bool // Enter runs it as it is
}

// prompt is the command line at the bottom of every page. It only takes text after a slash: single keys on an
// empty line are shortcuts.
type prompt struct {
	text    []rune
	cur     int
	menu    bool // the menu is open (typing opens it; Esc and history close it)
	sel     int
	top     int // first menu row shown
	history []string
	hist    int // position while browsing the history (== len(history) when not browsing)
	draft   string
}

func (p *prompt) typing() bool { return len(p.text) > 0 }

func (p *prompt) menuOpen() bool { return p.menu && p.typing() }

func (p *prompt) start() {
	p.set("/")
	p.menu = true
	p.sel, p.top = 0, 0
	p.hist = len(p.history)
}

func (p *prompt) set(s string) {
	p.text = []rune(s)
	p.cur = len(p.text)
}

func (p *prompt) clear() {
	p.text, p.cur, p.menu, p.sel, p.top = nil, 0, false, 0, 0
	p.hist = len(p.history)
}

func (p *prompt) paste(s string) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if s == "" {
		return
	}
	if !p.typing() && !strings.HasPrefix(s, "/") {
		return // pasting outside a command means nothing
	}
	p.insert([]rune(s))
}

func (p *prompt) insert(r []rune) {
	t := append([]rune{}, p.text[:p.cur]...)
	t = append(t, r...)
	t = append(t, p.text[p.cur:]...)
	p.text = t
	p.cur += len(r)
	p.menu = true
	p.sel, p.top = 0, 0
}

// recall steps through earlier commands: -1 older, +1 newer.
func (p *prompt) recall(d int) {
	if len(p.history) == 0 {
		return
	}
	if p.hist == len(p.history) {
		p.draft = string(p.text)
	}
	p.hist = min(max(p.hist+d, 0), len(p.history))
	if p.hist == len(p.history) {
		p.set(p.draft)
	} else {
		p.set(p.history[p.hist])
	}
	p.menu = false
}

func (p *prompt) remember(s string) {
	if n := len(p.history); n > 0 && p.history[n-1] == s {
		p.hist = n
		return
	}
	p.history = append(p.history, s)
	if len(p.history) > 100 {
		p.history = p.history[1:]
	}
	p.hist = len(p.history)
}

// key edits the command line.
func (p *prompt) key(m *model, k tea.KeyPressMsg) tea.Cmd {
	sugg := m.suggestions()
	switch k.String() {
	case "esc":
		if p.menuOpen() && len(p.text) > 1 {
			p.menu = false
			return nil
		}
		p.clear()
		return nil
	case "enter":
		line := string(p.text)
		if p.menuOpen() && p.sel < len(sugg) {
			s := sugg[p.sel]
			if !s.ready {
				p.set(s.text)
				p.sel, p.top = 0, 0
				return nil
			}
			line = s.text
		}
		p.clear()
		return m.run(line)
	case "tab":
		if p.menuOpen() && p.sel < len(sugg) {
			p.set(sugg[p.sel].text)
			p.sel, p.top = 0, 0
		}
		return nil
	case "up":
		if p.menuOpen() && len(sugg) > 0 {
			p.sel = (p.sel + len(sugg) - 1) % len(sugg)
			return nil
		}
		p.recall(-1)
	case "down":
		if p.menuOpen() && len(sugg) > 0 {
			p.sel = (p.sel + 1) % len(sugg)
			return nil
		}
		p.recall(1)
	case "left":
		p.cur = max(0, p.cur-1)
	case "right":
		if p.cur == len(p.text) && p.menuOpen() && p.sel < len(sugg) {
			p.set(sugg[p.sel].text) // at the end, → takes the suggestion
			return nil
		}
		p.cur = min(len(p.text), p.cur+1)
	case "home", "ctrl+a":
		p.cur = 0
	case "end", "ctrl+e":
		p.cur = len(p.text)
	case "backspace":
		if p.cur > 0 {
			p.text = append(p.text[:p.cur-1], p.text[p.cur:]...)
			p.cur--
			p.menu, p.sel, p.top = true, 0, 0
		}
		if len(p.text) == 0 {
			p.clear()
		}
	case "delete":
		if p.cur < len(p.text) {
			p.text = append(p.text[:p.cur], p.text[p.cur+1:]...)
			p.menu, p.sel, p.top = true, 0, 0
		}
	case "ctrl+u":
		p.clear()
	case "ctrl+w":
		i := p.cur
		for i > 1 && p.text[i-1] == ' ' {
			i--
		}
		for i > 1 && p.text[i-1] != ' ' {
			i--
		}
		p.text = append(p.text[:i], p.text[p.cur:]...)
		p.cur = i
		p.menu, p.sel, p.top = true, 0, 0
	default:
		if k.Text != "" && k.Mod&^tea.ModShift == 0 {
			p.insert([]rune(k.Text))
		}
	}
	return nil
}

// suggestions lists what the command line could become, best first.
func (m *model) suggestions() []suggestion {
	line := strings.ToLower(strings.TrimLeft(string(m.prompt.text), " "))
	if !strings.HasPrefix(line, "/") {
		return nil
	}
	body := line[1:]
	name, arg, hasArg := strings.Cut(body, " ")
	arg = strings.TrimSpace(arg)
	var out []suggestion
	if !hasArg {
		for _, c := range commands {
			if strings.HasPrefix(c.name, name) {
				out = append(out, m.commandSuggestion(c, len(name)))
			}
		}
		// then commands that merely contain what was typed
		if name != "" {
			for _, c := range commands {
				if !strings.HasPrefix(c.name, name) && strings.Contains(c.name, name) {
					out = append(out, m.commandSuggestion(c, 0))
				}
			}
		}
		return out
	}
	c, ok := findCommand(name)
	if !ok {
		return nil
	}
	if c.optional && arg == "" {
		s := m.commandSuggestion(c, len(c.name)+1)
		s.text, s.syntax, s.ready = "/"+c.name, "/"+c.name, true
		out = append(out, s)
	}
	for _, a := range c.args {
		if strings.HasPrefix(a, arg) {
			full := "/" + c.name + " " + a
			out = append(out, suggestion{
				text: full, syntax: full, desc: m.t.argDesc[c.name+" "+a],
				match: len(c.name) + 2 + len(arg), current: m.isCurrent(c.name, a), ready: true,
			})
		}
	}
	return out
}

func (m *model) commandSuggestion(c command, match int) suggestion {
	s := suggestion{text: "/" + c.name, syntax: "/" + c.name, desc: m.t.cmdDesc[c.name], match: match + 1, ready: len(c.args) == 0 || c.optional}
	if len(c.args) > 0 {
		if c.optional {
			s.syntax += " [" + strings.Join(c.args, "|") + "]"
		} else {
			s.syntax += " " + strings.Join(c.args, "|")
			s.text += " "
		}
	}
	return s
}

func findCommand(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	// a unique beginning is enough: /ta means /tasks
	var found []command
	for _, c := range commands {
		if strings.HasPrefix(c.name, name) {
			found = append(found, c)
		}
	}
	if len(found) == 1 && name != "" {
		return found[0], true
	}
	return command{}, false
}

// isCurrent tells whether /name arg would leave things as they are.
func (m *model) isCurrent(name, arg string) bool {
	a := m.snap.Access
	switch name {
	case "lan":
		return (arg == "on") == a.LANSaved
	case "mcp":
		return (arg == "on") == a.MCP
	case "log":
		return levelNames[m.logView.level] == arg
	}
	return false
}

// run carries out a command line.
func (m *model) run(line string) tea.Cmd {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	m.prompt.remember(line)
	name, arg, _ := strings.Cut(strings.TrimPrefix(strings.ToLower(line), "/"), " ")
	arg = strings.TrimSpace(arg)
	c, ok := findCommand(name)
	if !ok || !strings.HasPrefix(line, "/") {
		m.say(m.t.unknownCmd(strings.Fields(line)[0]), toastWarn)
		return nil
	}
	if len(c.args) > 0 && !(c.optional && arg == "") && !contains(c.args, arg) {
		m.say(m.t.needsArg("/"+c.name, strings.Join(c.args, " | ")), toastWarn)
		return nil
	}
	switch c.name {
	case "help":
		m.page = pageHelp
	case "home":
		m.page = pageHome
	case "tasks":
		m.page = pageTasks
	case "access":
		m.page = pageAccess
	case "log":
		m.page = pageLog
		if arg != "" {
			m.logView.setLevel(m, levelOf(arg))
			m.say(m.t.levelSet(m.t.levels[m.logView.level]), toastInfo)
		}
	case "open":
		if m.snap.Phase != Running || m.snap.Access.URL == "" {
			m.say(m.t.notYet, toastInfo)
			return nil
		}
		app, done := m.app, m.t.opened(m.snap.Access.URL)
		return m.act(func() (string, error) { return done, app.OpenBrowser() })
	case "lan":
		on := arg == "on"
		a := m.snap.Access
		if a.LANSaved == on {
			m.say(m.t.lanAlready(on), toastInfo)
			return nil
		}
		app, done := m.app, onOff(on, m.t.lanOn, m.t.lanOff)
		if on == a.LAN {
			done = m.t.lanKept(on) // back to what is running now: nothing waits for a restart
		}
		return m.act(func() (string, error) { return done, app.SetLAN(on) })
	case "mcp":
		on := arg == "on"
		if m.snap.Access.MCP == on {
			m.say(m.t.mcpAlready(on), toastInfo)
			return nil
		}
		app, done := m.app, onOff(on, m.t.mcpOn(m.snap.Access.MCPURL), m.t.mcpOffDone)
		return m.act(func() (string, error) { return done, app.SetMCP(on) })
	case "reset_pwd":
		if !m.snap.Access.Password {
			m.say(m.t.pwdAlready, toastInfo)
			return nil
		}
		m.confirm = confirmPassword
	case "quit":
		return m.quit()
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
