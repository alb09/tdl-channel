package main

import (
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// clean drops what a terminal cannot show in one line: control and format
// characters, invisible tag and variation characters that some channels put
// in their posts, and line breaks (which become spaces).
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case r == '\u200d' || r == '\ufe0f': // emoji joiner and emoji style: keep
			b.WriteRune(r)
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r),
			r >= 0xe0000 && r <= 0xe01ef, // tags and variation selectors supplement
			r >= 0xfe00 && r <= 0xfe0e:
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// cells is how many terminal columns r takes after a rune of width prev.
func cells(r rune, prev int) int {
	switch {
	case r == '\ufe0f': // turns a narrow symbol like ⚠ into a wide emoji
		if prev == 1 {
			return 1
		}
		return 0
	case r == '\u200d', unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

// clip cleans s and cuts it to at most n terminal columns, ending in "…"
// when it was cut.
func clip(s string, n int) string {
	s = clean(s)
	if displayWidth(s) <= n {
		return s
	}
	var b strings.Builder
	used, prev := 0, 0
	for _, r := range s {
		w := cells(r, prev)
		if used+w > n-1 {
			break
		}
		b.WriteRune(r)
		used += w
		if w > 0 {
			prev = w
		}
	}
	return b.String() + "…"
}

// pad clips s to n columns and fills it up with spaces to exactly n.
func pad(s string, n int) string {
	s = clip(s, n)
	return s + strings.Repeat(" ", max(0, n-displayWidth(s)))
}

func displayWidth(s string) int {
	total, prev := 0, 0
	for _, r := range s {
		w := cells(r, prev)
		total += w
		if w > 0 {
			prev = w
		}
	}
	return total
}
