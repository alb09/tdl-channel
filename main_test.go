package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gotd/td/tg"
)

func TestBatchesKeepOrderAndGroups(t *testing.T) {
	var groups [][]post
	id := 1
	for i := 0; i < 300; i++ {
		size := 1
		if i%25 == 15 { // every 25th group is a 10-message album or pattern run
			size = 10
		}
		var g []post
		for k := 0; k < size; k++ {
			g = append(g, post{id: id, group: int64(i)})
			id++
		}
		groups = append(groups, g)
	}

	got := batches(groups)
	next := 1
	for bi, b := range got {
		if len(b) > batchMax {
			t.Fatalf("batch %d has %d posts, Telegram allows %d", bi, len(b), batchMax)
		}
		for _, p := range b {
			if p.id != next {
				t.Fatalf("order broken: want id %d, got %d", next, p.id)
			}
			next++
		}
		if bi > 0 && b[0].group == got[bi-1][len(got[bi-1])-1].group {
			t.Fatalf("group %d split across batches %d and %d", b[0].group, bi-1, bi)
		}
	}
	if next != id {
		t.Fatalf("lost posts: copied up to %d of %d", next-1, id-1)
	}
}

func TestAlbums(t *testing.T) {
	units := albums([]post{{id: 1}, {id: 2, group: 7}, {id: 3, group: 7}, {id: 4}, {id: 5, group: 8}})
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
	want := state{SourceID: 1, SourceTitle: "Example", DestID: 2, DestAccessHash: 3, PhotoDone: true, LastCopiedID: 42, Copied: []int{7, 9}}
	if err := saveState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadState(path)
	if err != nil || !reflect.DeepEqual(got, want) {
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

func TestMediaKind(t *testing.T) {
	doc := func(attrs ...tg.DocumentAttributeClass) tg.MessageMediaClass {
		return &tg.MessageMediaDocument{Document: &tg.Document{Attributes: attrs}}
	}
	for _, c := range []struct {
		media tg.MessageMediaClass
		want  string
	}{
		{nil, "text"},
		{&tg.MessageMediaWebPage{}, "text"},
		{&tg.MessageMediaPhoto{}, "photo"},
		{&tg.MessageMediaPoll{}, "poll"},
		{doc(&tg.DocumentAttributeVideo{}), "video"},
		{doc(&tg.DocumentAttributeAudio{}, &tg.DocumentAttributeVideo{}), "video"},
		{doc(&tg.DocumentAttributeVideo{RoundMessage: true}), "round"},
		{doc(&tg.DocumentAttributeVideo{}, &tg.DocumentAttributeAnimated{}), "gif"},
		{doc(&tg.DocumentAttributeAudio{}), "audio"},
		{doc(&tg.DocumentAttributeAudio{Voice: true}), "voice"},
		{doc(&tg.DocumentAttributeSticker{}), "sticker"},
		{doc(&tg.DocumentAttributeFilename{FileName: "a.pdf"}), "file"},
		{&tg.MessageMediaGeo{}, "other"},
	} {
		if got := mediaKind(c.media); got != c.want {
			t.Errorf("mediaKind(%T) = %q, want %q", c.media, got, c.want)
		}
	}
}

func TestNotCopied(t *testing.T) {
	groups := [][]post{{{id: 1}}, {{id: 2}, {id: 3}}, {{id: 4}}}
	got := notCopied(groups, []int{2})
	if len(got) != 2 || got[0][0].id != 1 || got[1][0].id != 4 {
		t.Errorf("notCopied = %v", got)
	}
}

func TestFileInfo(t *testing.T) {
	media := &tg.MessageMediaDocument{Document: &tg.Document{
		MimeType: "Audio/FLAC",
		Size:     12_345_678,
		Attributes: []tg.DocumentAttributeClass{
			&tg.DocumentAttributeFilename{FileName: "Song.Live.FLAC"},
			&tg.DocumentAttributeAudio{Performer: "Artist", Title: "Song", Duration: 245},
		},
	}}
	want := file{mime: "audio/flac", ext: "flac", name: "Artist – Song", size: 12_345_678, duration: 245}
	if got := fileInfo(media); got != want {
		t.Errorf("fileInfo = %+v, want %+v", got, want)
	}
	zip := &tg.MessageMediaDocument{Document: &tg.Document{
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "backup.zip"}},
	}}
	if got := fileInfo(zip); got.name != "backup.zip" || got.ext != "zip" {
		t.Errorf("zip fileInfo = %+v", got)
	}
	video := &tg.MessageMediaDocument{Document: &tg.Document{
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{Duration: 89.6}},
	}}
	if got := fileInfo(video); got.duration != 90 {
		t.Errorf("video duration = %d, want 90 (rounded)", got.duration)
	}
	if got := fileInfo(&tg.MessageMediaPhoto{}); got != (file{}) {
		t.Errorf("photo fileInfo = %+v", got)
	}
}
