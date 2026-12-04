package tui

import (
	"image/color"
	"math"
)

// theme is Prism's palette for the terminal's background. The colours are the web app's: ink on paper for light
// terminals, cream on night for dark ones, and the three rays of the mark (starlight, rose, cobalt). Nothing paints
// the terminal's own background; fields and highlights are a shade off whatever the terminal shows.
type theme struct {
	dark bool
	bg   color.RGBA // the terminal's background, as it reported it (or the usual one when it did not)

	ink, ink2, ink3, ink4 color.RGBA // text, from strongest to faintest
	rule                  color.RGBA // hairlines
	track                 color.RGBA // the unfilled part of a progress bar
	field                 color.RGBA // the command line and the selected row
	select_               color.RGBA // the selected row in a list over a field

	star, rose, cobalt color.RGBA // the three rays
	beam               color.RGBA // the thread of starlight that enters the prism
	body, facet        color.RGBA // the prism
	ok, warn, danger   color.RGBA
}

func rgb(hex uint32) color.RGBA {
	return color.RGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 0xff}
}

// mix blends a towards b by t (0 = a, 1 = b).
func mix(a, b color.RGBA, t float64) color.RGBA {
	t = clamp01(t)
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.RGBA{R: l(a.R, b.R), G: l(a.G, b.G), B: l(a.B, b.B), A: 0xff}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// luminance is the relative luminance of c (0 black … 1 white).
func luminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// defaultBackground is what Windows Terminal and the console show when the terminal does not say.
var defaultBackground = rgb(0x0c0c0c)

func newTheme(bg color.Color) theme {
	b := defaultBackground
	if bg != nil {
		r, g, bl, _ := bg.RGBA()
		b = color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(bl >> 8), A: 0xff}
	}
	if luminance(b) > 0.4 {
		t := theme{
			dark: false, bg: b,
			ink: rgb(0x232a37), ink2: rgb(0x535b6a), ink3: rgb(0x888d97), ink4: rgb(0xb3b5ba),
			star: rgb(0xb8861f), rose: rgb(0xc26f62), cobalt: rgb(0x5a7cc0),
			beam: rgb(0xc99a2e), body: rgb(0x283759), facet: rgb(0x4a5774),
			ok: rgb(0x4c8760), warn: rgb(0xb5741f), danger: rgb(0xb2564a),
		}
		t.rule = mix(b, t.ink, 0.13)
		t.track = mix(b, t.ink, 0.2)
		t.field = mix(b, rgb(0x5e4b2a), 0.07)
		t.select_ = mix(b, rgb(0x5e4b2a), 0.14)
		return t
	}
	t := theme{
		dark: true, bg: b,
		ink: rgb(0xe8e3d6), ink2: rgb(0xadb0b8), ink3: rgb(0x797e88), ink4: rgb(0x4c515b),
		star: rgb(0xe3c066), rose: rgb(0xdc8f84), cobalt: rgb(0x86a5da),
		beam: rgb(0xe9c460), body: rgb(0xece5d3), facet: rgb(0xbdb7aa),
		ok: rgb(0x82b490), warn: rgb(0xdda85d), danger: rgb(0xdd8a7d),
	}
	t.rule = mix(b, t.ink, 0.14)
	t.track = mix(b, t.ink, 0.22)
	t.field = mix(b, rgb(0xc8d2e6), 0.075)
	t.select_ = mix(b, rgb(0xc8d2e6), 0.15)
	return t
}

func (t theme) pen(c color.RGBA) pen { return pen{fg: c} }
