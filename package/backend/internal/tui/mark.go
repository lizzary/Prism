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
	shade  float64 // the prism: lighter towards its tip, darker towards its base (-1 … 1)
	glow   byte    // the prism: the light entering or leaving warms this cell's colour
	star   float64 // a star: how bright it gets; its phase is its position
}

type mark struct {
	cells []markCell
	w, h  int
}

var quadrants = [16]string{" ", "▘", "▝", "▀", "▖", "▌", "▞", "▛", "▗", "▚", "▐", "▜", "▄", "▙", "▟", "█"}

func buildMark(rows []string, light []lightLine, stars [][3]float64) mark {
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
	// the prism is a touch lighter towards its tip; where light meets it, it takes on the light's colour
	top, bottom := m.h, 0
	for _, c := range m.cells {
		if c.along < 0 {
			top, bottom = min(top, c.y), max(bottom, c.y)
		}
	}
	index := map[[2]int]int{}
	for i, c := range m.cells {
		index[[2]int{c.x, c.y}] = i
	}
	for i := range m.cells {
		c := &m.cells[i]
		if c.along < 0 && bottom > top {
			c.shade = 0.5 - float64(c.y-top)/float64(bottom-top)
		}
	}
	for _, l := range light {
		x, row := int(l.x0), int(l.y0)
		if l.key == 'y' {
			x, row = int(l.x1)+1, int(l.y1)
		} else {
			x--
		}
		if i, ok := index[[2]int{x, row}]; ok && m.cells[i].along < 0 {
			m.cells[i].glow = l.key
		}
	}
	for _, st := range stars {
		k := [2]int{int(st[0]), int(st[1])}
		if taken[k] {
			continue
		}
		taken[k] = true
		m.cells = append(m.cells, markCell{x: k[0], y: k[1], glyph: "·", fg: 's', along: -1, star: st[2]})
	}
	return m
}

// prismMark is the compact mark, for terminals too small for the large one.
var prismMark = buildMark(prismRows, markLight, nil)

// The large mark, eight rows tall, for the home page of a roomy terminal: the same picture with a taller prism,
// longer rays that fan wider, and a few stars in the night around it.
var largeRows = []string{
	"",
	"",
	".................................PF",
	"................................PPFF",
	"...............................PPPPFF",
	"..............................PPPPPFFF",
	".............................PPPPPPFFFF",
	"............................PPPPPPPPFFFF",
	"...........................PPPPPPPPPFFFFF",
	"..........................PPPPPPPPPPPFFFFF",
	".........................PPPPPPPPPPPPFFFFFF",
	"........................PPPPPPPPPPPPPFFFFFFF",
	".......................PPPPPPPPPPPPPPPFFFFFFF",
	"......................PPPPPPPPPPPPPPPPFFFFFFFF",
	".....................PPPPPPPPPPPPPPPPPPFFFFFFFF",
	"....................PPPPPPPPPPPPPPPPPPPFFFFFFFFF",
}

var largeLight = []lightLine{
	{key: 'y', x0: 1.5, y0: 7.55, x1: 11.5, y1: 5.3, f0: 0.08, f1: 1, a0: 0, a1: 0.4},
	{key: 'g', x0: 20.5, y0: 3.27, x1: 41.5, y1: 0.15, f0: 1, f1: 0.14, a0: 0.45, a1: 1},
	{key: 'r', x0: 21.5, y0: 4.27, x1: 41.5, y1: 3.92, f0: 1, f1: 0.14, a0: 0.47, a1: 1},
	{key: 'b', x0: 22.5, y0: 5.27, x1: 41.5, y1: 7.8, f0: 1, f1: 0.14, a0: 0.49, a1: 1},
}

// largeStars are the faint stars around the large mark: cell, and how bright each is at its brightest.
var largeStars = [][3]float64{{2, 1, 0.75}, {8, 0, 0.5}, {13, 2, 0.62}, {5, 4, 0.42}, {26, 1, 0.55}, {39, 2, 0.48}, {33, 5, 0.4}}

var largeMark = buildMark(largeRows, largeLight, largeStars)

// markLook is the state of the mark's light.
type markLook struct {
	reveal float64 // how much of the light's path is lit: 0 nothing (before it starts) … 1 all of it
	pulse  float64 // a brighter band travelling along the path (0 … 1); below zero for none
	dim    float64 // 0 full light … 1 the light gone (the gallery is unavailable, Prism is stopping)
	time   float64 // seconds, for the stars' slow twinkle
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
	case 'P', 'F':
		c := th.body
		if k == 'F' {
			c = th.facet
		}
		if mc.shade > 0 {
			c = mix(c, th.ink, mc.shade*0.14)
		} else {
			c = mix(c, th.bg, -mc.shade*0.09)
		}
		if mc.glow != 0 && look.dim < 1 && look.reveal >= 0.4 {
			ray := map[byte]color.RGBA{'y': th.beam, 'g': th.star, 'r': th.rose, 'b': th.cobalt}[mc.glow]
			c = mix(c, ray, 0.3*(1-look.dim))
		}
		return c, true
	case 's':
		tw := 0.65 + 0.35*math.Sin(look.time*0.9+float64(mc.x)*1.7+float64(mc.y)*2.3)
		return mix(th.bg, th.ink2, mc.star*tw*(1-0.6*look.dim)), true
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
