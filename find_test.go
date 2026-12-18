package main

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestServerFilters(t *testing.T) {
	for _, c := range []struct {
		only string
		want []string
	}{
		{"", []string{"empty"}},
		{"photo", []string{"photos"}},
		{"music", []string{"document", "music"}}, // songs, and audio sent as plain files
		{".wav, .flac", []string{"document"}},
		{"audio", []string{"document", "music", "voice"}},
		{"voice|round", []string{"round", "voice"}},
		{"picture", []string{"document", "photos"}},
		{"music, text", []string{"empty"}}, // text posts need the unfiltered search
		{"any", []string{"empty"}},
	} {
		var only []spec
		if c.only != "" {
			var err error
			if only, err = parseSpecs(c.only); err != nil {
				t.Fatal(err)
			}
		}
		if got := serverFilters(only); !reflect.DeepEqual(got, c.want) {
			t.Errorf("serverFilters(%q) = %v, want %v", c.only, got, c.want)
		}
	}
}

func TestFoundLink(t *testing.T) {
	pub := found{p: post{id: 7}, chID: 123, chUser: "music_archive"}
	priv := found{p: post{id: 7}, chID: 123}
	if got := pub.link(); got != "https://t.me/music_archive/7" {
		t.Errorf("public link = %q", got)
	}
	if got := priv.link(); got != "https://t.me/c/123/7" {
		t.Errorf("private link = %q", got)
	}
}

func TestSortFound(t *testing.T) {
	list := func() []found {
		return []found{
			{p: post{id: 1, date: 100, views: 5}},
			{p: post{id: 2, date: 300, views: 1, reactions: 9}},
			{p: post{id: 3, date: 200, views: 50, forwards: 4}},
		}
	}
	for order, want := range map[string]string{
		"newest": "2 3 1", "oldest": "1 3 2", "views": "3 1 2", "reactions": "2 3 1", "forwards": "3 2 1",
	} {
		l := list()
		sortFound(l, filters{sort: order})
		var got []string
		for _, x := range l {
			got = append(got, strconv.Itoa(x.p.id))
		}
		if g := strings.Join(got, " "); g != want {
			t.Errorf("sort %s: got %q, want %q", order, g, want)
		}
	}
}

func TestDateRange(t *testing.T) {
	f := mustFilters(t, "", "", "2024-03-01", "2024-03-31", "", 0, "")
	minDate, maxDate := f.dateRange()
	if want := time.Date(2024, 3, 1, 0, 0, 0, 0, time.Local).Unix(); int64(minDate) != want {
		t.Errorf("min = %d, want %d", minDate, want)
	}
	if want := time.Date(2024, 4, 1, 0, 0, 0, 0, time.Local).Unix() - 1; int64(maxDate) != want {
		t.Errorf("max = %d, want %d (end of --until day)", maxDate, want)
	}
	if a, b := mustFilters(t, "", "", "", "", "", 0, "").dateRange(); a != 0 || b != 0 {
		t.Errorf("no dates: %d, %d", a, b)
	}
}

func TestLabelsAndSizes(t *testing.T) {
	if got := label(post{name: "Artist – Song", text: "caption"}); got != "Artist – Song" {
		t.Errorf("label prefers the file name, got %q", got)
	}
	if got := label(post{text: "multi\nline   text"}); got != "multi line text" {
		t.Errorf("label = %q", got)
	}
	if got := label(post{kind: "photo"}); got != "-" {
		t.Errorf("an uncaptioned photo should show -, got %q", got)
	}
	if got := typeLabel(post{kind: "file", ext: "zip"}); got != "file .zip" {
		t.Errorf("typeLabel = %q", got)
	}
	for n, want := range map[int64]string{0: "-", 512: "512B", 2048: "2K", 34_200_000: "32.6M", 3 << 30: "3G"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestClock(t *testing.T) {
	for sec, want := range map[int]string{0: "-", 5: "0:05", 245: "4:05", 3723: "1:02:03"} {
		if got := clock(sec); got != want {
			t.Errorf("clock(%d) = %q, want %q", sec, got, want)
		}
	}
}

func TestQueries(t *testing.T) {
	tags := map[string]bool{"howto": true, "recipes": true}
	for _, c := range []struct {
		words []string
		tags  map[string]bool
		want  string
	}{
		{nil, nil, ""},
		{[]string{"cake"}, nil, "cake"},
		{nil, tags, "#howto|#recipes"},   // tags go to Telegram when there are no words
		{[]string{"cake"}, tags, "cake"}, // words win; tags are checked locally
	} {
		if got := strings.Join(queries(c.words, c.tags), "|"); got != c.want {
			t.Errorf("queries(%v, %v) = %q, want %q", c.words, c.tags, got, c.want)
		}
	}
}

func TestSortFoundByTag(t *testing.T) {
	list := []found{
		{p: post{id: 1, date: 100, text: "#zeta"}},
		{p: post{id: 2, date: 300}},
		{p: post{id: 3, date: 200, text: "#alpha"}},
		{p: post{id: 4, date: 400, text: "#alpha again"}},
	}
	sortFound(list, filters{sort: "tag"})
	var got []string
	for _, x := range list {
		got = append(got, strconv.Itoa(x.p.id))
	}
	if g := strings.Join(got, " "); g != "4 3 1 2" { // alpha newest first, then zeta, untagged last
		t.Errorf("tag sort = %q", g)
	}
}

func TestSortFoundByChosenTag(t *testing.T) {
	list := []found{
		{p: post{id: 1, date: 100, text: "#alpha #mid"}},
		{p: post{id: 2, date: 200, text: "#zulu"}},
	}
	sortFound(list, filters{sort: "tag", tags: map[string]bool{"mid": true, "zulu": true}})
	if list[0].p.id != 1 || list[1].p.id != 2 {
		t.Errorf("want 1 under #mid before 2 under #zulu, got %d %d", list[0].p.id, list[1].p.id)
	}
	sortFound(list, filters{sort: "tag", tags: map[string]bool{"zulu": true, "zz": true}})
	if list[0].p.id != 2 {
		t.Errorf("post 1 has no chosen tag and should sort last, got %d first", list[0].p.id)
	}
}

func TestNeighbors(t *testing.T) {
	var posts []post
	for _, id := range []int{12, 8, 10, 11, 7, 9, 13} { // any order, as Telegram may return
		posts = append(posts, post{id: id})
	}
	before, after := neighbors(posts, 10, 2)
	if ids([][]post{before}) != "8-9" || ids([][]post{after}) != "11-12" {
		t.Errorf("neighbors = %q / %q, want 8-9 / 11-12", ids([][]post{before}), ids([][]post{after}))
	}
	before, after = neighbors([]post{{id: 10}, {id: 11}}, 10, 3) // at the channel's start
	if len(before) != 0 || ids([][]post{after}) != "11" {
		t.Errorf("edge: %v / %v", before, after)
	}
}

func TestBlock(t *testing.T) {
	x := found{
		p:    post{id: 5, kind: "audio", ext: "flac", name: "Artist – Song", size: 3 << 20, duration: 245, text: "#live"},
		chID: 1, chTitle: "Music", chUser: "music",
		before: []post{{id: 4, kind: "text", text: "Tonight's set:"}},
		after:  []post{{id: 6, kind: "photo"}},
	}
	got := block(x)
	for _, want := range []string{"── Music · https://t.me/music/5", "   ", "Tonight's set:", " > ", "audio .flac", "Artist – Song", "3M", "4:05", "photo"} {
		if !strings.Contains(got, want) {
			t.Errorf("block missing %q:\n%s", want, got)
		}
	}
	if i, j := strings.Index(got, "Tonight"), strings.Index(got, " > "); i > j {
		t.Errorf("context before the result should come first:\n%s", got)
	}
}
