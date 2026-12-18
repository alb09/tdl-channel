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
		sortFound(l, order)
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
	if got := clip("Family Photos Archive", 10); got != "Family Ph…" {
		t.Errorf("clip = %q", got)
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
