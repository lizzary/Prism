package tui

import (
	"image/color"
	"math"
)

// The Prism mark in the terminal: a thread of starlight comes in from the lower left, a prism catches it, and it
// leaves as three rays — starlight, rose and cobalt — that thin out as they go.
//
// The prism is drawn on a grid of half cells (two across and two down per terminal cell), so each of its cells is
// one of the quadrant characters ▘▝▖▗▌▐▀▄▛▜▙▟█ in at most two colours; its sides step one half cell per half row,
// the 62° of the logo. P is the prism, F its lit facet.
var prismRows = []string{
	".....................PF",
	"....................PPFF",
	"...................PPPFFF",
	"..................PPPPPFFF",
	".................PPPPPPFFFF",
	"................PPPPPPPFFFFF",
	"...............PPPPPPPPPFFFFF",
	"..............PPPPPPPPPPFFFFFF",
}

// The light is drawn with one-eighth lines (▔ 🭶 🭷 🭸 🭹 🭺 🭻 ▁), eight heights to a row, so a ray climbs smoothly
// where blocks would stair-step. Each ray leaves the prism's face in its own row, so no two share a cell.
var markLight = []lightLine{
	{key: 'y', x0: 0.5, y0: 4.55, x1: 7.5, y1: 2.62, f0: 0.1, f1: 1, a0: 0, a1: 0.4},     // the beam
	{key: 'g', x0: 13.5, y0: 1.25, x1: 25.5, y1: 0.12, f0: 1, f1: 0.16, a0: 0.45, a1: 1}, // starlight
	{key: 'r', x0: 14.5, y0: 2.27, x1: 25.5, y1: 2.08, f0: 1, f1: 0.16, a0: 0.47, a1: 1}, // rose
	{key: 'b', x0: 15.5, y0: 3.27, x1: 25.5, y1: 4.78, f0: 1, f1: 0.16, a0: 0.49, a1: 1}, // cobalt
}

type lightLine struct {
	key            byte
	x0, y0, x1, y1 float64 // from the centre of the first cell to the centre of the last, in cells and rows
	f0, f1         float64 // strength at each end
	a0, a1         float64 // where each end sits on the light's path
}

var eighths = [8]string{"▔", "🭶", "🭷", "🭸", "🭹", "🭺", "🭻", "▁"}

// markCell is one terminal cell of the mark.
type markCell struct {
	x, y   int
	glyph  string
	fg, bg byte    // what shows as the glyph and behind it; bg 0 is the terminal's own background
	along  float64 // where the cell sits on the light's path: 0 the beam's tail … 1 the rays' tips; -1 the prism
	fade   float64 // the light's strength here, before any animation
}

type mark struct {
	cells []markCell
	w, h  int
}

var quadrants = [16]string{" ", "▘", "▝", "▀", "▖", "▌", "▞", "▛", "▗", "▚", "▐", "▜", "▄", "▙", "▟", "█"}

func buildMark(rows []string, light []lightLine) mark {
	var m mark
	m.h = (len(rows) + 1) / 2
	for _, l := range light {
		m.h = max(m.h, int(math.Max(l.y0, l.y1))+1)
	}
	at := func(x, y int) byte {
		if y < 0 || y >= len(rows) || x < 0 || x >= len(rows[y]) || rows[y][x] == '.' {
			return 0
		}
		return rows[y][x]
	}
	taken := map[[2]int]bool{}
	for cy := 0; cy < m.h; cy++ {
		for cx := 0; cx*2 < len(rows[min(cy*2, len(rows)-1)])+2; cx++ {
			var keys [4]byte
			var fg, bg byte
			for i := range keys {
				k := at(cx*2+i%2, cy*2+i/2)
				keys[i] = k
				switch {
				case k == 0:
				case fg == 0 || fg == k:
					fg = k
				default:
					bg = k
				}
			}
			if fg == 0 {
				continue
			}
			mask := 0
			for i, k := range keys {
				if k == fg {
					mask |= 1 << i
				}
			}
			m.cells = append(m.cells, markCell{x: cx, y: cy, glyph: quadrants[mask], fg: fg, bg: bg, along: -1, fade: 1})
			taken[[2]int{cx, cy}] = true
			m.w = max(m.w, cx+1)
		}
	}
	for _, l := range light {
		for x := int(l.x0); x <= int(l.x1); x++ {
			t := clamp01((float64(x) + 0.5 - l.x0) / (l.x1 - l.x0))
			yc := l.y0 + (l.y1-l.y0)*t
			e := int(math.Floor(yc * 8))
			row, slot := e/8, e%8
			if row < 0 || row >= m.h || taken[[2]int{x, row}] {
				continue
			}
			taken[[2]int{x, row}] = true
			m.cells = append(m.cells, markCell{
				x: x, y: row, glyph: eighths[slot], fg: l.key,
				along: l.a0 + (l.a1-l.a0)*t, fade: l.f0 + (l.f1-l.f0)*t,
			})
			m.w = max(m.w, x+1)
		}
	}
	return m
}

var prismMark = buildMark(prismRows, markLight)

// markLook is the state of the mark's light.
type markLook struct {
	reveal float64 // how much of the light's path is lit: 0 nothing (before it starts) … 1 all of it
	pulse  float64 // a brighter band travelling along the path (0 … 1); below zero for none
	dim    float64 // 0 full light … 1 the light gone (the gallery is unavailable, Prism is stopping)
}

// draw paints the mark with its top-left cell at x, y.
func (m mark) draw(c *canvas, x, y int, th theme, look markLook) {
	for _, mc := range m.cells {
		fg, ok := m.colour(mc, mc.fg, th, look)
		if !ok {
			continue
		}
		p := pen{fg: fg}
		if mc.bg != 0 {
			if bg, ok := m.colour(mc, mc.bg, th, look); ok {
				p.bg = bg
			}
		}
		c.cell(x+mc.x, y+mc.y, mc.glyph, p)
	}
}

func (m mark) colour(mc markCell, k byte, th theme, look markLook) (color.RGBA, bool) {
	var base color.RGBA
	switch k {
	case 'P':
		return th.body, true
	case 'F':
		return th.facet, true
	case 'y':
		base = th.beam
	case 'g':
		base = th.star
	case 'r':
		base = th.rose
	case 'b':
		base = th.cobalt
	default:
		return color.RGBA{}, false
	}
	if mc.along > look.reveal {
		return color.RGBA{}, false
	}
	a := mc.fade * (1 - look.dim)
	if head := look.reveal - mc.along; head < 0.08 && look.reveal < 1 {
		// the front of the light as it arrives is a touch brighter
		base = mix(base, th.ink, 0.35*(1-head/0.08))
	}
	if look.pulse >= 0 {
		d := math.Abs(mc.along - look.pulse)
		if d < 0.12 {
			lift := 0.5 * (1 - d/0.12)
			base = mix(base, th.ink, lift*0.45)
			a = math.Min(1, a+lift*0.5)
		}
	}
	return mix(th.bg, base, a), true
}
