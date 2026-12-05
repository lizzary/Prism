package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
)

// RunPlain is the terminal without the interface, for --no_tui or when the output is not a terminal: log lines
// one after another, a block with the addresses once Prism is serving, and the same slash commands typed as lines
// on standard input. It returns when ctx ends.
func RunPlain(ctx context.Context, app App, logs *Logs, in io.Reader, out io.Writer) error {
	pl := &plain{app: app, logs: logs, minLevel: levelInfo}
	pl.tty = colorprofile.Detect(out, os.Environ()) > colorprofile.NoTTY
	pl.out = colorprofile.NewWriter(out, os.Environ())
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	pl.observe()
	for {
		select {
		case <-ctx.Done():
			pl.printLogs()
			return nil
		case <-logs.Updated():
			pl.printLogs()
		case <-app.Changed():
			pl.observe()
		case <-tick.C:
			pl.observe()
		case line := <-lines:
			pl.command(strings.TrimSpace(line))
		}
	}
}

type plain struct {
	app      App
	logs     *Logs
	out      io.Writer
	tty      bool
	seq      uint64
	minLevel level
	snap     Snapshot
	served   bool // the block with the addresses was printed
	problem  bool
	confirm  string // a command waiting for "yes"
}

func (pl *plain) t() *copy { return textFor(pl.snap.Language) }

func (pl *plain) printf(format string, args ...any) { fmt.Fprintf(pl.out, format, args...) }

// plainStyle is how plain mode marks text up. It never asks the terminal for its colours, so it keeps to the
// terminal's own foreground (made faint or bold) and a few mid tones that read on dark and light backgrounds.
type plainStyle int

const (
	plainFaint plainStyle = iota
	plainBold
	plainLink
	plainDebug
	plainInfo
	plainWarn
	plainError
	plainStar
)

func (pl *plain) paint(s string, st plainStyle) string {
	if !pl.tty || s == "" {
		return s
	}
	var u uv.Style
	switch st {
	case plainFaint:
		u.Attrs = uv.AttrFaint
	case plainBold:
		u.Attrs = uv.AttrBold
	case plainLink:
		u.Attrs = uv.AttrBold
		u.Underline = uv.UnderlineSingle
	case plainDebug:
		u.Attrs = uv.AttrFaint
	case plainInfo:
		u.Fg = rgb(0x5a7cc0)
	case plainWarn:
		u.Fg = rgb(0xb5741f)
	case plainError:
		u.Fg = rgb(0xc0574a)
	case plainStar:
		u.Fg = rgb(0xc99a2e)
	}
	return u.Styled(s)
}

var plainLevels = [4]plainStyle{plainDebug, plainInfo, plainWarn, plainError}

// printLogs prints the records that arrived since the last call.
func (pl *plain) printLogs() {
	for _, r := range pl.logs.After(pl.seq) {
		pl.seq = r.Seq
		l := levelFor(r.Level)
		if l < pl.minLevel {
			continue
		}
		var b strings.Builder
		b.WriteString(pl.paint(r.Time.Format("2006-01-02 15:04:05"), plainFaint))
		b.WriteString("  ")
		b.WriteString(pl.paint(pad(levelTags[l], 5), plainLevels[l]))
		b.WriteString("  ")
		b.WriteString(pl.paint(pad(r.Module, 9), plainFaint))
		b.WriteString("  ")
		if l == levelDebug {
			b.WriteString(pl.paint(r.Msg, plainFaint))
		} else {
			b.WriteString(r.Msg)
		}
		for _, a := range r.Attrs {
			b.WriteString("  ")
			b.WriteString(pl.paint(a.Key+"=", plainFaint))
			b.WriteString(quoteValue(a.Value))
		}
		pl.printf("%s\n", b.String())
	}
}

// observe takes a snapshot and prints what changed that matters: Prism serving, the gallery's problem, the stop.
func (pl *plain) observe() {
	pl.printLogs()
	s := pl.app.Snapshot()
	pl.snap = s
	if s.Phase == Running && !pl.served {
		pl.served = true
		pl.banner()
	}
	if s.Phase == Running && s.Library.Problem != nil && !pl.problem {
		pl.problem = true
		t := pl.t()
		k := min(int(s.Library.Problem.Kind), len(t.problems)-1)
		reason := t.problems[k]
		if s.Library.Problem.Kind == ProblemOther && s.Library.Problem.Detail != "" {
			reason = s.Library.Problem.Detail
		}
		pl.printf("\n  %s %s  %s\n    %s\n    %s\n\n",
			pl.paint("▲", plainWarn), pl.paint(t.unavailable, plainBold), s.Library.Path, reason, pl.paint(t.fix[k], plainFaint))
	}
	if s.Library.Problem == nil {
		pl.problem = false
	}
}

// banner prints, once Prism serves, where it can be opened: a block that stands out from the log around it.
func (pl *plain) banner() {
	s := pl.snap
	t := pl.t()
	a := s.Access
	label := max(width(t.thisComputer), width(t.network)) + 3
	var b strings.Builder
	b.WriteString("\n  " + pl.paint("▟▙", plainBold) + " " + pl.paint("Prism "+s.Version, plainBold) + "  " + pl.paint("· "+t.running, plainFaint) + "\n\n")
	b.WriteString("     " + pl.paint(pad(t.thisComputer, label), plainFaint) + pl.paint(a.URL, plainLink) + "\n")
	switch {
	case a.LAN && len(a.Addresses) > 0:
		for i, ad := range a.Addresses {
			l := t.network
			if i > 0 {
				l = ""
			}
			b.WriteString("     " + pl.paint(pad(l, label), plainFaint) + pl.paint(ad.URL, plainLink) + "   " + pl.paint(netName(t, ad), plainFaint) + "\n")
		}
	case a.LAN:
		b.WriteString("     " + pl.paint(pad(t.network, label), plainFaint) + pl.paint(t.noAddresses, plainFaint) + "\n")
	default:
		b.WriteString("     " + pl.paint(pad(t.network, label), plainFaint) + pl.paint(t.lanIsOff, plainFaint) + "\n")
	}
	b.WriteString("\n     " + pl.paint(t.helpLine, plainFaint) + "\n\n")
	pl.printf("%s", b.String())
}

func netName(t *copy, a Address) string {
	if a.Name != "" {
		return a.Name
	}
	return onOff(a.Wireless, t.wifi, t.wired)
}

// command carries out a line typed on standard input.
func (pl *plain) command(line string) {
	pl.snap = pl.app.Snapshot()
	t := pl.t()
	if pl.confirm != "" {
		c := pl.confirm
		pl.confirm = ""
		if strings.EqualFold(line, "yes") {
			pl.confirmed(c)
		}
		return
	}
	if line == "" {
		return
	}
	if !strings.HasPrefix(line, "/") {
		pl.printf("%s\n", t.unknownCmd(strings.Fields(line)[0]))
		return
	}
	name, arg, _ := strings.Cut(strings.TrimPrefix(strings.ToLower(line), "/"), " ")
	arg = strings.TrimSpace(arg)
	cmd, ok := findCommand(name)
	if !ok {
		pl.printf("%s\n", t.unknownCmd("/"+name))
		return
	}
	if len(cmd.args) > 0 && !(cmd.optional && arg == "") && !contains(cmd.args, arg) {
		pl.printf("%s\n", t.needsArg("/"+cmd.name, strings.Join(cmd.args, " | ")))
		return
	}
	s := pl.snap
	report := func(ok string, err error) {
		if err != nil {
			pl.printf("%s\n", t.failed(err.Error()))
			return
		}
		pl.printf("%s\n", ok)
	}
	switch cmd.name {
	case "home":
		pl.banner()
	case "help":
		for _, c := range commands {
			if c.name == "home" {
				continue // there are no pages here; /home prints the addresses again
			}
			syn := "/" + c.name
			if len(c.args) > 0 {
				if c.optional {
					syn += " [" + strings.Join(c.args, "|") + "]"
				} else {
					syn += " " + strings.Join(c.args, "|")
				}
			}
			pl.printf("  %s  %s\n", pad(syn, 30), t.cmdDesc[c.name])
		}
	case "log":
		if arg != "" {
			pl.minLevel = levelOf(arg)
		}
		pl.printf("%s\n", t.levelSet(t.levels[pl.minLevel]))
	case "tasks":
		any := false
		for _, tk := range s.Tasks {
			if tk.State != "running" && tk.State != "queued" {
				continue
			}
			any = true
			line := pad(onOff(tk.State == "running", "▸", "·"), 2) + pad(taskTypeOf(t, tk), 18) + subjectOf(t, tk)
			if tk.State == "queued" {
				line += "   " + t.inLine(max(1, tk.Queue))
			} else if tk.Total > 0 {
				line += fmt.Sprintf("   %d%%", percent(tk.Done, tk.Total))
			}
			pl.printf("  %s\n", line)
		}
		if !any {
			pl.printf("  %s\n", t.nothingRunning)
		}
	case "access":
		a := s.Access
		pl.printf("  %s%s\n", pad(t.thisComputer, 16), a.URL)
		if a.LAN {
			for _, ad := range a.Addresses {
				pl.printf("  %s%s   %s\n", pad(t.network, 16), ad.URL, netName(t, ad))
			}
			if len(a.Addresses) == 0 {
				pl.printf("  %s%s\n", pad(t.network, 16), t.noAddresses)
			}
		}
		lan := onOff(a.LAN, t.on, t.off)
		if a.LAN != a.LANSaved {
			lan += " · " + onOff(a.LANSaved, t.onAfterRestart, t.offAfterRestart)
		}
		mcp := onOff(a.MCP, t.on, t.off)
		if a.MCP {
			mcp += " · " + t.keys(a.MCPKeys) + " · " + a.MCPURL
		}
		pl.printf("  %s%s\n  %s%s\n  %s%s\n", pad(t.serverMode, 16), lan, pad(t.password, 16), onOff(a.Password, t.on, t.off), pad(t.mcp, 16), mcp)
		if a.LAN && !a.Password {
			pl.printf("  %s\n", t.suggestPassword)
		}
	case "open":
		if s.Phase != Running || s.Access.URL == "" {
			pl.printf("%s\n", t.notYet)
			return
		}
		report(t.opened(s.Access.URL), pl.app.OpenBrowser())
	case "lan":
		on := arg == "on"
		if s.Access.LANSaved == on {
			pl.printf("%s\n", t.lanAlready(on))
			return
		}
		msg := onOff(on, t.lanOn, t.lanOff)
		if on == s.Access.LAN {
			msg = t.lanKept(on)
		}
		report(msg, pl.app.SetLAN(on))
	case "mcp":
		on := arg == "on"
		if s.Access.MCP == on {
			pl.printf("%s\n", t.mcpAlready(on))
			return
		}
		report(onOff(on, t.mcpOn(s.Access.MCPURL), t.mcpOffDone), pl.app.SetMCP(on))
	case "reset_pwd":
		if !s.Access.Password {
			pl.printf("%s\n", t.pwdAlready)
			return
		}
		pl.confirm = "/reset_pwd"
		pl.printf("%s %s %s\n", t.pwdTitle, t.pwdBody, t.confirmYes)
	case "quit":
		running, queued := 0, 0
		for _, tk := range s.Tasks {
			switch tk.State {
			case "running":
				running++
			case "queued":
				queued++
			}
		}
		if running+queued > 0 && s.Phase != Stopping {
			pl.confirm = "/quit"
			pl.printf("%s %s %s\n", t.quitTitle, t.quitBody(running, queued), t.confirmYes)
			return
		}
		pl.app.Quit()
	}
}

func (pl *plain) confirmed(cmd string) {
	t := pl.t()
	switch cmd {
	case "/reset_pwd":
		if err := pl.app.ResetPassword(); err != nil {
			pl.printf("%s\n", t.failed(err.Error()))
			return
		}
		pl.printf("%s\n", t.pwdDone)
	case "/quit":
		pl.app.Quit()
	}
}

func taskTypeOf(t *copy, tk Task) string {
	if s, ok := t.taskTypes[tk.Type]; ok {
		return s
	}
	return tk.Type
}

func subjectOf(t *copy, tk Task) string {
	var parts []string
	if len(tk.Groups) > 0 {
		parts = append(parts, strings.Join(tk.Groups, ", "))
	}
	if tk.Label != "" {
		parts = append(parts, tk.Label)
	}
	return strings.Join(parts, " · ")
}
