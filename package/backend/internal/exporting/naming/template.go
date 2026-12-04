package naming

import (
	"slices"
	"strings"
	"unicode"
)

type Problem struct {
	field string
	codes []string
}

func (p Problem) Error() string      { return p.field + ": " + strings.Join(p.codes, ", ") }
func (p Problem) Code() string       { return "invalid" }
func (p Problem) Field() string      { return p.field }
func (p Problem) Problems() []string { return p.codes }

func Validate(parts []Segment, pathless bool, field string) error {
	p := Problem{field: field}
	add := func(code string) {
		if !slices.Contains(p.codes, code) {
			p.codes = append(p.codes, code)
		}
	}
	const placeholder = "\x01"
	var shape strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "key":
			if part.Text != "" || !known[part.Kind][part.ID] || (pathless && part.Kind != "data") {
				add("invalidKey")
			}
			shape.WriteString(placeholder)
		case "text":
			if part.Kind != "" || part.ID != "" || strings.ContainsAny(part.Text, `<>:"|?*`) || strings.IndexFunc(part.Text, unicode.IsControl) >= 0 || (pathless && strings.ContainsAny(part.Text, `/\`)) {
				add("invalidText")
			}
			shape.WriteString(strings.ReplaceAll(part.Text, `\`, "/"))
		default:
			add("invalidSegment")
		}
	}
	path := shape.String()
	if strings.TrimSpace(path) == "" {
		add("empty")
	} else {
		if strings.HasPrefix(path, "/") {
			add("absolute")
		}
		parts := strings.Split(path, "/")
		for i, part := range parts {
			s := strings.TrimSpace(part)
			switch {
			case s == "":
				if i == 0 && strings.HasPrefix(path, "/") {
					continue
				}
				if i == len(parts)-1 {
					add("noFileName")
				} else {
					add("emptySegment")
				}
			case s == "." || s == "..":
				add("dotSegment")
			case Reserved(s):
				add("reserved")
			case i < len(parts)-1 && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")):
				add("trailingDot")
			}
		}
	}
	if len(p.codes) > 0 {
		return p
	}
	return nil
}

func Reserved(s string) bool {
	stem, _, _ := strings.Cut(s, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	prefix := strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")
	if !prefix {
		return false
	}
	switch stem[3:] {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
		return true
	}
	return false
}

// Insert the suffix before any extension: Windows also reserves CON.txt.
func Finish(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if Reserved(s) {
		stem, ext, ok := strings.Cut(s, ".")
		s = stem + "_"
		if ok {
			s += "." + ext
		}
	}
	return s
}

func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		switch r {
		case '<', '>', ':', '"', '|', '?', '*', '/', '\\':
			return r + 0xfee0
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
