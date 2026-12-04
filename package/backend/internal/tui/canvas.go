package tui

import (
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// canvas is the frame the terminal is drawn on: every page places its text and art at exact cells, overlays
// draw over what is beneath, and anything past the edge is clipped. It is rendered to one styled string.
type canvas struct {
	buf  *uv.Buffer
	w, h int
}

func newCanvas(w, h int) *canvas {
	return &canvas{buf: uv.NewBuffer(w, h), w: w, h: h}
}

// reset empties the canvas for the next frame, keeping its cells when the size has not changed.
func (c *canvas) reset(w, h int) *canvas {
	if c == nil || c.w != w || c.h != h {
		return newCanvas(w, h)
	}
	c.buf.Clear()
	return c
}

// pen is the look of drawn text.
type pen struct {
	fg, bg color.Color
	attrs  uint8
	link   string
}

func (p pen) bold() pen         { p.attrs |= uv.AttrBold; return p }
func (p pen) to(url string) pen { p.link = url; return p }

func (p pen) style() uv.Style { return uv.Style{Fg: p.fg, Bg: p.bg, Attrs: p.attrs} }

// cell sets one cell to a single-width glyph.
func (c *canvas) cell(x, y int, glyph string, p pen) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	c.buf.SetCell(x, y, &uv.Cell{Content: glyph, Width: 1, Style: p.style(), Link: uv.Link{URL: p.link}})
}

// text draws s from x and returns the column after it. Wide characters that would cross the edge are dropped.
func (c *canvas) text(x, y int, s string, p pen) int {
	return c.textIn(x, y, c.w, s, p)
}

// textIn draws s from x, never past column right.
func (c *canvas) textIn(x, y, right int, s string, p pen) int {
	if y < 0 || y >= c.h {
		return x + width(s)
	}
	right = min(right, c.w)
	st := p.style()
	link := uv.Link{URL: p.link}
	if isASCII(s) {
		// most of what is drawn is plain ASCII: one byte, one cell
		for i := 0; i < len(s); i++ {
			if x+1 > right {
				return right
			}
			if x >= 0 && s[i] >= 0x20 {
				c.buf.SetCell(x, y, &uv.Cell{Content: s[i : i+1], Width: 1, Style: st, Link: link})
			}
			x++
		}
		return x
	}
	for s != "" {
		gr, w := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		s = s[len(gr):]
		if w == 0 {
			continue
		}
		if x+w > right {
			return right
		}
		if x >= 0 {
			c.buf.SetCell(x, y, &uv.Cell{Content: gr, Width: w, Style: st, Link: link})
		}
		x += w
	}
	return x
}

// fit draws s cut to at most w columns, ending in an ellipsis when cut.
func (c *canvas) fit(x, y, w int, s string, p pen) int {
	return c.text(x, y, truncate(s, w), p)
}

// right draws s so that it ends just before column end.
func (c *canvas) right(end, y int, s string, p pen) int {
	x := end - width(s)
	c.text(x, y, s, p)
	return x
}

// fill paints w×h cells with spaces in the pen's background.
func (c *canvas) fill(x, y, w, h int, p pen) {
	cell := &uv.Cell{Content: " ", Width: 1, Style: p.style()}
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			if i >= 0 && j >= 0 && i < c.w && j < c.h {
				c.buf.SetCell(i, j, cell)
			}
		}
	}
}

// repeat draws glyph n times from x.
func (c *canvas) repeat(x, y, n int, glyph string, p pen) {
	for i := 0; i < n; i++ {
		c.cell(x+i, y, glyph, p)
	}
}

func (c *canvas) render() string { return c.buf.Render() }

// width is the number of columns s takes.
func width(s string) int {
	if isASCII(s) {
		return len(s)
	}
	return ansi.StringWidth(s)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] < 0x20 {
			return false
		}
	}
	return true
}

// truncate cuts s to w columns, ending in an ellipsis when anything was cut.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// truncateMiddle keeps both ends of s (a path keeps its drive and its last folder).
func truncateMiddle(s string, w int) string {
	if width(s) <= w {
		return s
	}
	if w <= 1 {
		return truncate(s, w)
	}
	keep := w - 1
	head := keep / 2
	tail := keep - head
	return ansi.Truncate(s, head, "") + "…" + ansi.TruncateLeft(s, width(s)-tail, "")
}

// pad fills s with spaces on the right up to w columns.
func pad(s string, w int) string {
	if d := w - width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}
