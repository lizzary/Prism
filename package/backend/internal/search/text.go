package search

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"prism/internal/gallery"
)

func split(text string) []string {
	terms := []string{}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '，' || r == '、' }) {
		if t := gallery.Normalize(word); t != "" {
			terms = append(terms, t)
		}
	}
	return terms
}

func rank(key, term string) int {
	switch {
	case key == term:
		return 6
	case strings.HasPrefix(key, term):
		return 4
	case strings.Contains(key, term):
		return 3
	default:
		return 0
	}
}

type interval [2]int

// Visit normalized runes with their byte spans in the source text. NFKC may
// compose several runes or expand a ligature; a collapsed separator represents
// its entire run. Returning false stops before visiting the rest of a prompt.
func walkFolded(text string, visit func(rune, interval) bool) {
	var pending interval
	wrote := false
	for at := 0; at < len(text); {
		end := at + norm.NFKC.NextBoundaryInString(text[at:], true)
		for _, r := range strings.ToLower(norm.NFKC.String(text[at:end])) {
			if r == '_' || unicode.IsSpace(r) {
				if pending[1] == 0 {
					pending[0] = at
				}
				pending[1] = end
				continue
			}
			if pending[1] != 0 && wrote && !visit(' ', pending) {
				return
			}
			pending = interval{}
			if !visit(r, interval{at, end}) {
				return
			}
			wrote = true
		}
		at = end
	}
}

func sourceHits(text string, terms []string) []interval {
	var normalized strings.Builder
	var positions []interval
	walkFolded(text, func(r rune, span interval) bool {
		n, _ := normalized.WriteRune(r)
		for range n {
			positions = append(positions, span)
		}
		return true
	})
	folded := normalized.String()
	hits := []interval{}
	for _, term := range terms {
		for pos := 0; pos < len(folded); {
			i := strings.Index(folded[pos:], term)
			if i < 0 {
				break
			}
			start := pos + i
			pos = start + len(term)
			hits = append(hits, interval{positions[start][0], positions[pos-1][1]})
		}
	}
	slices.SortFunc(hits, func(a, b interval) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(b[1], a[1])) })
	return hits
}

// Keep memory proportional to the displayed window even when the prompt
// contains millions of repetitions of a matched term.
func promptWindow(text string, terms []string) (int, int) {
	if len(text) <= 92 {
		return 0, len(text)
	}
	folded := gallery.Normalize(text)
	first, last := len(folded), 0
	for _, term := range terms {
		if at := strings.Index(folded, term); at >= 0 && (at < first || at == first && at+len(term) > last) {
			first, last = at, at+len(term)
		}
	}
	if last == 0 {
		return 0, 0
	}
	pos, matchStart, matchEnd := 0, 0, 0
	walkFolded(text, func(r rune, span interval) bool {
		next := pos + utf8.RuneLen(r)
		if pos <= first && first < next {
			matchStart = span[0]
		}
		if next >= last {
			matchEnd = span[1]
			return false
		}
		pos = next
		return true
	})
	start, end := matchStart, matchStart
	for i := 0; i < 46 && start > 0; i++ {
		_, n := utf8.DecodeLastRuneInString(text[:start])
		start -= n
	}
	for i := 0; i < 92 && end < len(text); i++ {
		_, n := utf8.DecodeRuneInString(text[end:])
		end += n
	}
	return start, max(end, matchEnd)
}

type Excerpt struct {
	Text   string     `json:"text"`
	Ranges []interval `json:"ranges"`
}

func excerpt(text string, terms []string, window bool) Excerpt {
	start, end := 0, len(text)
	if window {
		start, end = promptWindow(text, terms)
	}
	shown := text[start:end]
	out := Excerpt{Text: shown, Ranges: []interval{}}
	lead := 0
	if start > 0 {
		out.Text = "…" + out.Text
		lead = 1
	}
	if end < len(text) {
		out.Text += "…"
	}
	// The browser slices strings at UTF-16 offsets.
	offsets := make([]int, len(shown)+1)
	pos := lead
	for i, r := range shown {
		offsets[i] = pos
		pos += utf16.RuneLen(r)
	}
	offsets[len(shown)] = pos
	for _, h := range sourceHits(shown, terms) {
		span := interval{offsets[h[0]], offsets[h[1]]}
		i := len(out.Ranges)
		if i > 0 && out.Ranges[i-1][1] > span[0] {
			out.Ranges[i-1][1] = max(out.Ranges[i-1][1], span[1])
			continue
		}
		out.Ranges = append(out.Ranges, span)
	}
	return out
}
