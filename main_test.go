package main

import (
	"path/filepath"
	"testing"
)

func TestBatchesKeepOrderAndAlbums(t *testing.T) {
	var posts []post
	id := 1
	for i := 0; i < 300; i++ {
		var group int64
		if i%25 >= 15 { // posts 15-24 of every 25 form a 10-item album
			group = int64(1000 + i/25)
		}
		posts = append(posts, post{id: id, group: group})
		id++
	}

	got := batches(posts)
	next := 1
	for bi, b := range got {
		if len(b) > 100 {
			t.Fatalf("batch %d has %d posts, Telegram allows 100", bi, len(b))
		}
		for _, p := range b {
			if p.id != next {
				t.Fatalf("order broken: want id %d, got %d", next, p.id)
			}
			next++
		}
		if bi > 0 {
			prev := got[bi-1][len(got[bi-1])-1]
			if b[0].group != 0 && b[0].group == prev.group {
				t.Fatalf("album %d split across batches %d and %d", b[0].group, bi-1, bi)
			}
		}
	}
	if next != 301 {
		t.Fatalf("lost posts: copied up to %d", next-1)
	}
}

func TestAlbums(t *testing.T) {
	units := albums([]post{{1, 0}, {2, 7}, {3, 7}, {4, 0}, {5, 8}})
	want := []int{1, 2, 1, 1}
	if len(units) != len(want) {
		t.Fatalf("got %d units, want %d", len(units), len(want))
	}
	for i, u := range units {
		if len(u) != want[i] {
			t.Fatalf("unit %d has %d posts, want %d", i, len(u), want[i])
		}
	}
}

func TestBareChannelID(t *testing.T) {
	for in, want := range map[int64]int64{-1001234567890: 1234567890, 1234567890: 1234567890} {
		if got := bareChannelID(in); got != want {
			t.Errorf("bareChannelID(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clones", "1.json")
	if st, err := loadState(path); err != nil || st.DestID != 0 {
		t.Fatalf("missing state should be empty, got %+v, %v", st, err)
	}
	want := state{SourceID: 1, SourceTitle: "Example", DestID: 2, DestAccessHash: 3, PhotoDone: true, LastCopiedID: 42}
	if err := saveState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadState(path)
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestLinkTarget(t *testing.T) {
	for in, want := range map[string]string{
		"family photos":  "family photos",
		"name":           "name",
		"name/":          "name",
		"name/123":       "name",
		"c/1234567890/5": "1234567890",
		"c/1234567890":   "1234567890",
		"-1001234567890": "-1001234567890",
	} {
		if got := linkTarget(in); got != want {
			t.Errorf("linkTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
