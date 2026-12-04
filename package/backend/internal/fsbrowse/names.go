package fsbrowse

import (
	"strings"
	"unicode"
)

func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune("<>:\"/\\|?*", r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	base, rest, hasExt := strings.Cut(name, ".")
	upper := strings.ToUpper(strings.TrimRight(base, " "))
	device := upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL" || upper == "CONIN$" || upper == "CONOUT$"
	for _, prefix := range []string{"COM", "LPT"} {
		suffix, ok := strings.CutPrefix(upper, prefix)
		if ok && len([]rune(suffix)) == 1 && strings.Contains("123456789¹²³", suffix) {
			device = true
		}
	}
	if device {
		name = base + "_"
		if hasExt {
			name += "." + rest
		}
	}
	return name
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }
func digits(s string) (run, rest string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return strings.TrimLeft(s[:i], "0"), s[i:]
}

// Compare digit runs by magnitude without converting them to bounded integers.
func naturalOrder(a, b string) int {
	x, y := strings.ToLower(a), strings.ToLower(b)
	for len(x) > 0 && len(y) > 0 {
		if isDigit(x[0]) && isDigit(y[0]) {
			var left, right string
			left, x = digits(x)
			right, y = digits(y)
			if len(left) != len(right) {
				return len(left) - len(right)
			}
			if cmp := strings.Compare(left, right); cmp != 0 {
				return cmp
			}
			continue
		}
		if x[0] != y[0] {
			return int(x[0]) - int(y[0])
		}
		x, y = x[1:], y[1:]
	}
	if len(x) != len(y) {
		return len(x) - len(y)
	}
	return strings.Compare(a, b)
}
