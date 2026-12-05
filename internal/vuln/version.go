// Package vuln matches installed WordPress software against a vulnerability feed.
package vuln

import (
	"strconv"
	"strings"
	"unicode"
)

// Compare orders two version strings the way PHP's version_compare does
// (numeric parts numerically, then dev < alpha < beta < rc < release < pl).
// It returns -1, 0 or 1.
func Compare(a, b string) int {
	pa, pb := canon(a), canon(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y string
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if c := cmpPart(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// canon splits a version into parts at separators and at digit/letter boundaries.
func canon(v string) []string {
	v = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(v), "v"))
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}
	var last rune
	for _, r := range v {
		switch {
		case r == '.' || r == '-' || r == '_' || r == '+':
			flush()
			last = 0
		case unicode.IsDigit(r) != unicode.IsDigit(last) && last != 0:
			flush()
			cur = append(cur, r)
			last = r
		default:
			cur = append(cur, r)
			last = r
		}
	}
	flush()
	return parts
}

func isNum(s string) bool { _, err := strconv.Atoi(s); return err == nil && s != "" }

// order of special forms; a missing part counts as "#" (release) when compared to text,
// and as 0 when compared to a number.
func special(s string) int {
	switch {
	case strings.HasPrefix(s, "dev"):
		return 0
	case strings.HasPrefix(s, "alpha"), s == "a":
		return 1
	case strings.HasPrefix(s, "beta"), s == "b":
		return 2
	case strings.HasPrefix(s, "rc"), s == "c":
		return 3
	case s == "#":
		return 4
	case strings.HasPrefix(s, "pl"), s == "p":
		return 5
	}
	return -1 // unknown text sorts before everything
}

func cmpPart(x, y string) int {
	switch {
	case x == "" && y == "":
		return 0
	case x == "":
		if isNum(y) {
			return cmpInt(0, atoi(y))
		}
		return cmpInt(special("#"), special(y))
	case y == "":
		if isNum(x) {
			return cmpInt(atoi(x), 0)
		}
		return cmpInt(special(x), special("#"))
	case isNum(x) && isNum(y):
		return cmpInt(atoi(x), atoi(y))
	case isNum(x):
		return cmpInt(special("#"), special(y))
	case isNum(y):
		return cmpInt(special(x), special("#"))
	}
	return cmpInt(special(x), special(y))
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
