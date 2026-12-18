package main

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// channel is a small synthetic source: ids 1-9, oldest first.
func channel() []post {
	day := func(d int) int64 { return time.Date(2024, 1, d, 12, 0, 0, 0, time.Local).Unix() }
	return []post{
		{id: 1, kind: "text", text: "hello", date: day(1), views: 10},
		{id: 2, kind: "photo", date: day(2), views: 50},                                      // thumbnail
		{id: 3, kind: "video", text: "Tutorial one", date: day(2), views: 900, reactions: 5}, // video + description
		{id: 4, kind: "photo", date: day(3), views: 40},                                      // thumbnail without video
		{id: 5, kind: "photo", group: 77, date: day(4), views: 300},                          // album of two photos
		{id: 6, kind: "photo", group: 77, text: "album", date: day(4), views: 300, reactions: 2},
		{id: 7, kind: "photo", date: day(5), views: 70},
		{id: 8, kind: "video", text: "Tutorial two", date: day(5), views: 1500, forwards: 9},
		{id: 9, kind: "video", date: day(6), views: 20}, // video without description
	}
}

func mustFilters(t *testing.T, only, pattern, since, until, match string, minViews int, order string) filters {
	t.Helper()
	f, err := newFilters(options{only: only, pattern: pattern, since: since, until: until, match: match, minViews: minViews, order: order})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// ids renders groups as "1 2-3 5-6" for compact comparison.
func ids(groups [][]post) string {
	var parts []string
	for _, g := range groups {
		var nums []string
		for _, p := range g {
			nums = append(nums, strconv.Itoa(p.id))
		}
		parts = append(parts, strings.Join(nums, "-"))
	}
	return strings.Join(parts, " ")
}

func TestPlan(t *testing.T) {
	cases := []struct {
		name                               string
		only, pattern, since, until, match string
		minViews                           int
		order                              string
		want                               string
	}{
		{name: "default copies all, albums together", want: "1 2 3 4 5-6 7 8 9"},
		{name: "thumbnail then video with description", pattern: "photo, video+text", want: "2-3 7-8"},
		{name: "pattern skips a photo without video", pattern: "photo,video", want: "2-3 7-8"},
		{name: "only videos with text", only: "video+text", want: "3 8"},
		{name: "only without text", only: "photo-text", want: "2 4 7"},
		{name: "album type", only: "album", want: "5-6"},
		{name: "album of photos counts as photo", only: "photo", want: "2 4 5-6 7"},
		{name: "only then pattern on what remains", only: "photo,video", pattern: "photo,photo", want: "4-5-6"},
		{name: "any wildcard", pattern: "any,video+text", want: "2-3 7-8"},
		{name: "date range inclusive", since: "2024-01-02", until: "2024-01-04", want: "2 3 4 5-6"},
		{name: "text match, case-insensitive", match: "tutorial", want: "3 8"},
		{name: "text match on a pattern group", pattern: "photo,video", match: "two", want: "7-8"},
		{name: "min views", minViews: 300, want: "3 5-6 8"},
		{name: "newest first", only: "video", order: "newest", want: "9 8 3"},
		{name: "most viewed first", pattern: "photo,video+text", order: "views", want: "7-8 2-3"},
		{name: "most reactions first", order: "reactions", minViews: 300, want: "3 5-6 8"},
		{name: "most forwards first", only: "video", order: "forwards", want: "8 3 9"},
	}
	for _, c := range cases {
		f := mustFilters(t, c.only, c.pattern, c.since, c.until, c.match, c.minViews, c.order)
		if got := ids(f.plan(channel())); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNewFiltersRejects(t *testing.T) {
	for _, c := range []struct{ only, pattern, since, until, match, order string }{
		{only: "picturez"},
		{pattern: "photo,vidoes"},
		{only: "photo|"},
		{only: ".tar.gz"},
		{only: "."},
		{pattern: strings.Repeat("any,", maxPattern+1)},
		{since: "01.02.2024"},
		{since: "2024-02-01", until: "2024-01-01"},
		{match: "("},
		{order: "likes"},
	} {
		if _, err := newFilters(options{only: c.only, pattern: c.pattern, since: c.since, until: c.until, match: c.match, order: c.order}); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	for _, o := range []options{
		{minViews: -1},
		{minDuration: "ten minutes"},
		{maxDuration: "-5s"},
		{minDuration: "10:00", maxDuration: "5:00"},
		{minSize: "10X"},
		{maxSize: "-1M"},
		{minSize: "2G", maxSize: "1G"},
		{tags: "how-to"},
		{tags: " , #"},
	} {
		if _, err := newFilters(o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}

func TestStateNameKeepsFilterSetsApart(t *testing.T) {
	plain := mustFilters(t, "", "", "", "", "", 0, "")
	if got := plain.stateName(42); got != "42.json" {
		t.Errorf("no filters: %q, want 42.json (the name earlier versions used)", got)
	}
	a := mustFilters(t, "video", "", "", "", "", 0, "").stateName(42)
	b := mustFilters(t, "photo", "", "", "", "", 0, "").stateName(42)
	if a == b || a == "42.json" || !strings.HasPrefix(a, "42-") {
		t.Errorf("filter sets share progress: %q and %q", a, b)
	}
	if a != mustFilters(t, "video", "", "", "", "", 0, "").stateName(42) {
		t.Error("same filters give different progress files")
	}
}

func TestDescribe(t *testing.T) {
	got := describe(channel()[4:6]) // the album
	for _, want := range []string{"2024-01-04", "album(2)+text", "ids 5-6", "300 views", "2 reactions"} {
		if !strings.Contains(got, want) {
			t.Errorf("describe = %q, missing %q", got, want)
		}
	}
}

// files is a synthetic channel of documents and media for the type tests.
func files() []post {
	return []post{
		{id: 1, kind: "audio", mime: "audio/flac", ext: "flac"},                // song with audio attribute
		{id: 2, kind: "file", mime: "audio/x-wav", ext: "wav"},                 // wav sent as plain file
		{id: 3, kind: "voice", mime: "audio/ogg"},                              // voice message
		{id: 4, kind: "file", mime: "application/zip", ext: "zip"},             // archive
		{id: 5, kind: "file", mime: "application/pdf", ext: "pdf"},             // document
		{id: 6, kind: "photo"},                                                 // compressed photo
		{id: 7, kind: "file", mime: "image/png", ext: "png"},                   // picture sent as file
		{id: 8, kind: "video", mime: "video/mp4", ext: "mp4", text: "trailer"}, // video with caption
		{id: 9, kind: "file", mime: "video/x-matroska", ext: "mkv"},            // video sent as file
		{id: 10, kind: "sticker", mime: "image/webp", ext: "webp"},             // stickers are not pictures
	}
}

func TestTypes(t *testing.T) {
	for _, c := range []struct{ only, want string }{
		{"music", "1 2"},
		{"songs", "1 2"},
		{"audio", "1 2 3"},
		{"voice", "3"},
		{"archive", "4"},
		{"documents", "5"},
		{"docs", "5"},
		{"photo", "6"},
		{"picture", "6 7"},
		{"images", "6 7"},
		{"video", "8 9"},
		{"file", "2 4 5 7 9"},
		{".zip", "4"},
		{".WAV", "2"},
		{".flac, .mp4", "1 8"},
		{"video+text", "8"},
		{"music|archive", "1 2 4"},
		{"sticker", "10"},
	} {
		f := mustFilters(t, c.only, "", "", "", "", 0, "")
		if got := ids(f.plan(files())); got != c.want {
			t.Errorf("--only %q: got %q, want %q", c.only, got, c.want)
		}
	}
}

func TestPatternAlternatives(t *testing.T) {
	posts := []post{
		{id: 1, kind: "photo"},
		{id: 2, kind: "video", text: "a"},
		{id: 3, kind: "file", mime: "image/png", ext: "png"},
		{id: 4, kind: "audio", ext: "mp3", text: "b"},
		{id: 5, kind: "photo"},
		{id: 6, kind: "text", text: "c"},
	}
	f := mustFilters(t, "", "picture, video+text|music+text", "", "", "", 0, "")
	if got := ids(f.plan(posts)); got != "1-2 3-4" {
		t.Errorf("got %q, want %q", got, "1-2 3-4")
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int{
		"90": 90, "1:30": 90, "1:02:03": 3723, "90s": 90, "1m30s": 90, "2h": 7200, " 45 ": 45, "1.5s": 2,
	} {
		if got, err := parseDuration(in); err != nil || got != want {
			t.Errorf("parseDuration(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"1000": 1000, "500K": 500 << 10, "500kb": 500 << 10, "10M": 10 << 20, "10MiB": 10 << 20,
		"1.5G": 3 << 29, "2gb": 2 << 30, "1T": 1 << 40, "12B": 12,
	} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestDurationAndSizeFilters(t *testing.T) {
	posts := []post{
		{id: 1, kind: "video", duration: 30, size: 5 << 20},
		{id: 2, kind: "video", duration: 600, size: 200 << 20},
		{id: 3, kind: "audio", duration: 240, size: 9 << 20},
		{id: 4, kind: "photo", size: 300 << 10},
		{id: 5, kind: "text"},
		{id: 6, kind: "video", group: 9, duration: 120, size: 20 << 20}, // album: both items must fit
		{id: 7, kind: "video", group: 9, duration: 20, size: 2 << 20},
	}
	for _, c := range []struct {
		o    options
		want string
	}{
		{options{minDuration: "1m"}, "2 3"},
		{options{maxDuration: "5:00"}, "1 3 6-7"},
		{options{minDuration: "100", maxDuration: "300"}, "3"},
		{options{minSize: "10M"}, "2"},
		{options{maxSize: "10M"}, "1 3 4"},
		{options{maxSize: "25M"}, "1 3 4 6-7"},
		{options{only: "video", maxDuration: "1:00", maxSize: "10M"}, "1"},
	} {
		f, err := newFilters(c.o)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(f.plan(posts)); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.o, got, c.want)
		}
	}
}

func TestTagsOf(t *testing.T) {
	got := tagsOf("New #Tutorial on #go_lang, see #tutorial again and #Ünïcode2024! not a tag: # or C#")
	want := []string{"tutorial", "go_lang", "ünïcode2024"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("tagsOf = %q, want %q", got, want)
	}
}

func TestTagFilterAndSort(t *testing.T) {
	posts := []post{
		{id: 1, kind: "video", text: "intro #howto"},
		{id: 2, kind: "text", text: "news without tags"},
		{id: 3, kind: "photo", group: 5, text: "#Recipes album"},
		{id: 4, kind: "photo", group: 5}, // album: tagged through its caption
		{id: 5, kind: "video", text: "#tutorial part 1 #howto"},
		{id: 6, kind: "text", text: "#zebra facts"},
	}
	for _, c := range []struct {
		o    options
		want string
	}{
		{options{tags: "howto"}, "1 5"},
		{options{tags: "#recipes, tutorial"}, "3-4 5"},
		{options{tags: "HOWTO", only: "video+text"}, "1 5"},
		{options{order: "tag"}, "1 3-4 5 6 2"},                // howto, recipes, tutorial, zebra, untagged last
		{options{tags: "howto,zebra", order: "tag"}, "1 5 6"}, // 5 is #tutorial #howto: sorted under howto
	} {
		f, err := newFilters(c.o)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(f.plan(posts)); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.o, got, c.want)
		}
	}
}
