package main

import (
	"reflect"
	"sort"
	"testing"

	"github.com/gotd/td/tg"
)

func TestNormWords(t *testing.T) {
	for in, want := range map[string][]string{
		"Família Fotos 📸 2024": {"familia", "fotos", "2024"},
		"  ÜBER-Café!  ":       {"uber", "cafe"},
		"fam_archive":          {"fam", "archive"},
		"🔥🔥":                   {},
	} {
		if got := normWords(in); !reflect.DeepEqual(got, want) {
			t.Errorf("normWords(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScoreMatches(t *testing.T) {
	cases := []struct {
		query, title, user string
		match              bool
	}{
		{"family", "Family Photos", "", true},
		{"fam pho", "Family Photos", "", true},        // prefixes
		{"famly", "Family Photos", "", true},          // typo
		{"photso", "Family Photos", "", true},         // swapped letters
		{"familia", "Família Fotos", "", true},        // accents
		{"cafe", "☕ Café Berlin", "", true},           // emoji and accent
		{"archive", "Backup", "fam_archive", true},    // username word
		{"famarchive", "Backup", "fam_archive", true}, // username without underscore
		{"amil", "Family Photos", "", true},           // substring
		{"family videos", "Family Photos", "", false},
		{"cat", "Family Photos", "", false},
		{"ab", "Abc", "", true},  // short prefix
		{"xb", "Abc", "", false}, // short words get no typo slack
	}
	for _, c := range cases {
		got := score(normWords(c.query), c.title, c.user) > 0
		if got != c.match {
			t.Errorf("score(%q, %q, %q) match = %v, want %v", c.query, c.title, c.user, got, c.match)
		}
	}
}

func TestScoreRanking(t *testing.T) {
	titles := []string{
		"Photos of family trips",
		"Famly Photos", // typo in the title
		"Family Photos Archive",
		"Family Photos",
		"Grandfamily photoshop",
	}
	q := normWords("family photos")
	sort.SliceStable(titles, func(i, j int) bool {
		return score(q, titles[i], "") > score(q, titles[j], "")
	})
	want := []string{
		"Family Photos",         // exact title
		"Family Photos Archive", // whole phrase
		"Photos of family trips",
		"Grandfamily photoshop", // substring and prefix
		"Famly Photos",          // typo
	}
	if !reflect.DeepEqual(titles, want) {
		t.Errorf("ranking:\n got %q\nwant %q", titles, want)
	}
}

func TestTypoDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"", "", 0}, {"abc", "", 3}, {"famly", "family", 1}, {"photso", "photos", 1}, {"ab", "ba", 1}, {"kitten", "sitting", 3},
	} {
		if got := typoDistance([]rune(c.a), []rune(c.b)); got != c.want {
			t.Errorf("typoDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestHumanCount(t *testing.T) {
	for n, want := range map[int]string{-1: "?", 0: "0", 999: "999", 1000: "1k", 1234: "1.2k", 999_949: "999.9k", 3_400_000: "3.4M"} {
		if got := humanCount(n); got != want {
			t.Errorf("humanCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestRole(t *testing.T) {
	admin := tg.ChatAdminRights{PostMessages: true}
	for _, c := range []struct {
		h    hit
		want string
	}{
		{hit{ch: &tg.Channel{Creator: true}, member: true}, "owner"},
		{hit{ch: &tg.Channel{AdminRights: admin}, member: true}, "admin"},
		{hit{ch: &tg.Channel{}, member: true}, "member"},
		{hit{ch: &tg.Channel{Left: true}}, "public"},
	} {
		if got := role(c.h); got != c.want {
			t.Errorf("role(%+v) = %q, want %q", c.h.ch, got, c.want)
		}
	}
}
