package main

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"\U000E013FTitel: Film\n\nOriginaltitel": "Titel: Film Originaltitel", // invisible tag char from a real channel
		"a\u200bb\tc":                            "ab c",                      // zero-width space, tab
		"⚠️ Filme ⚠️":                            "⚠️ Filme ⚠️",               // emoji style kept
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDisplayWidth(t *testing.T) {
	for in, want := range map[string]int{
		"abc": 3, "🎬Filme": 7, "⚠️ x": 4, "Ünï": 3, "映画": 4,
	} {
		if got := displayWidth(in); got != want {
			t.Errorf("displayWidth(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestClipAndPad(t *testing.T) {
	if got := clip("Family Photos Archive", 10); got != "Family Ph…" {
		t.Errorf("clip = %q", got)
	}
	if got := clip("🎬Filme in Full-HD", 8); got != "🎬Filme…" || displayWidth(got) != 8 {
		t.Errorf("clip emoji = %q (%d cols)", got, displayWidth(got))
	}
	if got := clip("🎬🎬🎬", 4); displayWidth(got) > 4 { // a wide rune never splits past the limit
		t.Errorf("clip wide = %q (%d cols)", got, displayWidth(got))
	}
	for _, s := range []string{"short", "🎬Filme in Full-HD 1080p als zip oder RAR🎥", "⚠️ Filme ab: 2020 ⚠️", ""} {
		if got := pad(s, 22); displayWidth(got) != 22 {
			t.Errorf("pad(%q) is %d cols wide: %q", s, displayWidth(got), got)
		}
	}
}

func TestIsID(t *testing.T) {
	for _, c := range []struct {
		q    []string
		want bool
	}{
		{[]string{"1304344028"}, true},
		{[]string{"1001304344028"}, true}, // -1001304344028 after normWords
		{[]string{"130434402"}, false},
		{[]string{"1304344028", "x"}, false},
	} {
		if got := isID(c.q, 1304344028); got != c.want {
			t.Errorf("isID(%v) = %v", c.q, got)
		}
	}
	if q := normWords("-1001304344028"); !isID(q, 1304344028) {
		t.Errorf("normWords gives %v", q)
	}
}
