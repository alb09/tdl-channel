package main

import (
	"strings"
	"testing"
)

func TestTagCounter(t *testing.T) {
	c := &tagCounter{stats: map[string]*tagStat{}}
	c.add(1, post{date: 100, text: "#howto #Go"})
	c.add(1, post{date: 300, text: "#howto again"})
	c.add(2, post{date: 200, text: "#howto and #zebra #zebra"})
	c.add(2, post{date: 400, text: "no tags"})

	h := c.stats["howto"]
	if h.posts != 3 || len(h.chans) != 2 || h.last != 300 {
		t.Errorf("howto = %d posts, %d channels, last %d; want 3, 2, 300", h.posts, len(h.chans), h.last)
	}
	if z := c.stats["zebra"]; z.posts != 1 {
		t.Errorf("a tag twice in one post counts once, got %d", z.posts)
	}
	names := func(order string) string {
		var out []string
		for _, s := range c.sorted(order) {
			out = append(out, s.tag)
		}
		return strings.Join(out, " ")
	}
	for order, want := range map[string]string{
		"":       "howto go zebra", // most used, then by name
		"tag":    "go howto zebra",
		"newest": "howto zebra go",
	} {
		if got := names(order); got != want {
			t.Errorf("sorted(%q) = %q, want %q", order, got, want)
		}
	}
}
