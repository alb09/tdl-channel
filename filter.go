package main

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// post is one message of the source channel, with what the filters need.
type post struct {
	id        int
	group     int64 // album id, 0 for a single post
	date      int64 // unix seconds
	kind      string
	mime      string // of an attached file, lowercase
	ext       string // file name extension without the dot, lowercase
	name      string // file name, or "Artist – Title" for songs
	size      int64  // file size in bytes
	text      string
	views     int
	reactions int
	forwards  int
}

const (
	batchMax   = 100 // messages per forward call, Telegram's limit
	maxPattern = 10
)

// File extensions per category, for files sent as documents.
var (
	musicExts    = set("mp3 flac wav ogg oga opus m4a aac alac aif aiff wma ape")
	pictureExts  = set("jpg jpeg png webp heic heif avif bmp tif tiff svg")
	videoExts    = set("mp4 mkv mov avi webm m4v wmv flv 3gp mpg mpeg ts")
	documentExts = set("pdf doc docx odt rtf txt md epub mobi azw3 djvu xls xlsx ods csv ppt pptx odp")
	archiveExts  = set("zip rar 7z tar gz tgz bz2 xz zst iso cab")
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// types maps every type name to what it matches in one message. Plurals are
// accepted too; "album" and "any" are handled for whole posts in match.
var types = map[string]func(p post) bool{
	"text":    func(p post) bool { return p.kind == "text" },
	"photo":   func(p post) bool { return p.kind == "photo" },
	"gif":     func(p post) bool { return p.kind == "gif" },
	"sticker": func(p post) bool { return p.kind == "sticker" },
	"poll":    func(p post) bool { return p.kind == "poll" },
	"round":   func(p post) bool { return p.kind == "round" },
	"voice":   func(p post) bool { return p.kind == "voice" },
	"other":   func(p post) bool { return p.kind == "other" },
	"file":    func(p post) bool { return p.kind == "file" },
	"video": func(p post) bool {
		return p.kind == "video" || isFile(p) && (strings.HasPrefix(p.mime, "video/") || videoExts[p.ext])
	},
	"music": isMusic,
	"audio": func(p post) bool { return p.kind == "voice" || isMusic(p) },
	"picture": func(p post) bool {
		return p.kind == "photo" || isFile(p) && (strings.HasPrefix(p.mime, "image/") || pictureExts[p.ext])
	},
	"document": func(p post) bool { return isFile(p) && documentExts[p.ext] },
	"archive":  func(p post) bool { return isFile(p) && archiveExts[p.ext] },
}

func isMusic(p post) bool {
	return p.kind == "audio" || isFile(p) && (strings.HasPrefix(p.mime, "audio/") || musicExts[p.ext])
}

// isFile reports whether p carries a document a user would see as a file.
func isFile(p post) bool {
	switch p.kind {
	case "file", "video", "audio":
		return true
	}
	return false
}

var aliases = map[string]string{
	"photos": "photo", "videos": "video", "gifs": "gif", "stickers": "sticker", "polls": "poll",
	"voices": "voice", "files": "file", "pictures": "picture", "image": "picture", "images": "picture",
	"documents": "document", "doc": "document", "docs": "document", "archives": "archive", "albums": "album",
	"song": "music", "songs": "music",
}

func typeNames() string {
	names := []string{"any", "album"}
	for n := range types {
		names = append(names, n)
	}
	sort.Strings(names[2:])
	return strings.Join(names, ", ") + " or a file extension like .zip"
}

// alt is one alternative of a step: a type name or ".ext", optionally with
// "+text" (has a caption or text) or "-text" (has none).
type alt struct {
	name string // type name, or ".ext"
	text int    // 0 either, 1 required, -1 forbidden
}

// spec is one step of --pattern or one entry of --only: it matches a post
// when any of its alternatives does.
type spec []alt

// parseSpecs reads "photo|picture, video+text, .zip": commas separate
// steps, "|" separates alternatives within a step.
func parseSpecs(s string) ([]spec, error) {
	var out []spec
	for _, step := range strings.Split(s, ",") {
		if strings.TrimSpace(step) == "" {
			continue
		}
		var sp spec
		for _, part := range strings.Split(step, "|") {
			a, err := parseAlt(part)
			if err != nil {
				return nil, err
			}
			sp = append(sp, a)
		}
		out = append(out, sp)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty post type list %q", s)
	}
	return out, nil
}

func parseAlt(part string) (alt, error) {
	part = strings.ToLower(strings.TrimSpace(part))
	a := alt{name: part}
	if n, ok := strings.CutSuffix(part, "+text"); ok {
		a = alt{name: n, text: 1}
	} else if n, ok := strings.CutSuffix(part, "-text"); ok {
		a = alt{name: n, text: -1}
	}
	if real, ok := aliases[a.name]; ok {
		a.name = real
	}
	switch {
	case len(a.name) > 1 && a.name[0] == '.' && !strings.ContainsAny(a.name[1:], ". /"):
	case a.name == "any", a.name == "album", types[a.name] != nil:
	default:
		return a, fmt.Errorf("unknown post type %q; use %s, with +text or -text if you like", part, typeNames())
	}
	return a, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// unit is what a reader sees as one post: a single message or a whole album.
type unit []post

func toUnits(posts []post) []unit {
	var out []unit
	for _, p := range posts {
		n := len(out)
		if n > 0 && p.group != 0 && out[n-1][0].group == p.group {
			out[n-1] = append(out[n-1], p)
			continue
		}
		out = append(out, unit{p})
	}
	return out
}

func (u unit) hasText() bool {
	for _, p := range u {
		if strings.TrimSpace(p.text) != "" {
			return true
		}
	}
	return false
}

func (sp spec) match(u unit) bool {
	for _, a := range sp {
		if a.match(u) {
			return true
		}
	}
	return false
}

func (a alt) match(u unit) bool {
	switch {
	case a.text == 1 && !u.hasText(), a.text == -1 && u.hasText():
		return false
	case a.name == "any":
		return true
	case a.name == "album":
		return len(u) > 1
	}
	// an album matches a type when every item does
	for _, p := range u {
		if a.name[0] == '.' {
			if p.ext != a.name[1:] {
				return false
			}
		} else if !types[a.name](p) {
			return false
		}
	}
	return true
}

// filters select and order what clone copies. The zero value from
// newFilters with no options copies every post, oldest first.
type filters struct {
	only     []spec
	pattern  []spec
	since    time.Time // first day included, zero for no limit
	until    time.Time // last day included, zero for no limit
	match    *regexp.Regexp
	minViews int
	sort     string // oldest, newest, views, reactions, forwards
	raw      string // the options as given; empty when none are set
}

var sorts = []string{"oldest", "newest", "views", "reactions", "forwards"}

// newFilters checks the clone options; empty strings and 0 mean "not set".
func newFilters(only, pattern, since, until, match string, minViews int, order string) (filters, error) {
	f := filters{minViews: minViews, sort: order}
	var err error
	if only != "" {
		if f.only, err = parseSpecs(only); err != nil {
			return f, fmt.Errorf("--only: %w", err)
		}
	}
	if pattern != "" {
		if f.pattern, err = parseSpecs(pattern); err != nil {
			return f, fmt.Errorf("--pattern: %w", err)
		}
		if len(f.pattern) > maxPattern {
			return f, fmt.Errorf("--pattern: at most %d posts", maxPattern)
		}
	}
	for _, d := range []struct {
		flag, val string
		dst       *time.Time
	}{{"--since", since, &f.since}, {"--until", until, &f.until}} {
		if d.val == "" {
			continue
		}
		if *d.dst, err = time.ParseInLocation(time.DateOnly, d.val, time.Local); err != nil {
			return f, fmt.Errorf("%s: want a date like 2024-01-31, got %q", d.flag, d.val)
		}
	}
	if !f.since.IsZero() && !f.until.IsZero() && f.until.Before(f.since) {
		return f, fmt.Errorf("--until %s is before --since %s", until, since)
	}
	if match != "" {
		if f.match, err = regexp.Compile("(?i)" + match); err != nil {
			return f, fmt.Errorf("--match: %w", err)
		}
	}
	if minViews < 0 {
		return f, fmt.Errorf("--min-views must not be negative")
	}
	if f.sort == "" {
		f.sort = "oldest"
	}
	if !contains(sorts, f.sort) {
		return f, fmt.Errorf("--sort: use one of %s", strings.Join(sorts, ", "))
	}
	if only != "" || pattern != "" || since != "" || until != "" || match != "" || minViews != 0 || f.sort != "oldest" {
		f.raw = fmt.Sprintf("only=%s\npattern=%s\nsince=%s\nuntil=%s\nmatch=%s\nmin-views=%d\nsort=%s",
			only, pattern, since, until, match, minViews, f.sort)
	}
	return f, nil
}

// stateName is the progress file for a source: one per filter set, so a
// filtered clone and a full clone of the same channel never mix.
func (f filters) stateName(sourceID int64) string {
	if f.raw == "" {
		return fmt.Sprintf("%d.json", sourceID)
	}
	sum := sha256.Sum256([]byte(f.raw))
	return fmt.Sprintf("%d-%x.json", sourceID, sum[:4])
}

// plan turns the source posts (oldest first) into groups to copy, each
// forwarded together, in copy order. Date range and --only pick posts,
// --pattern joins consecutive posts into groups, then --match and
// --min-views test each group and --sort orders them.
func (f filters) plan(posts []post) [][]post {
	var units []unit
	for _, u := range toUnits(posts) {
		if f.inRange(u[0].date) && f.wanted(u) {
			units = append(units, u)
		}
	}

	groups := units
	if len(f.pattern) > 0 {
		groups = nil
		for i := 0; i+len(f.pattern) <= len(units); {
			if !f.patternAt(units, i) {
				i++
				continue
			}
			var g unit
			for _, u := range units[i : i+len(f.pattern)] {
				g = append(g, u...)
			}
			groups = append(groups, g)
			i += len(f.pattern)
		}
	}

	var out [][]post
	for _, g := range groups {
		if f.match != nil && !f.match.MatchString(allText(g)) {
			continue
		}
		if views, _, _ := stats(g); views < f.minViews {
			continue
		}
		out = append(out, g)
	}

	switch f.sort {
	case "newest":
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	case "views", "reactions", "forwards":
		key := func(g []post) int {
			v, r, fw := stats(g)
			return map[string]int{"views": v, "reactions": r, "forwards": fw}[f.sort]
		}
		sort.SliceStable(out, func(i, j int) bool { return key(out[i]) > key(out[j]) })
	}
	return out
}

func (f filters) inRange(date int64) bool {
	if !f.since.IsZero() && date < f.since.Unix() {
		return false
	}
	return f.until.IsZero() || date < f.until.AddDate(0, 0, 1).Unix()
}

func (f filters) wanted(u unit) bool {
	if len(f.only) == 0 {
		return true
	}
	for _, sp := range f.only {
		if sp.match(u) {
			return true
		}
	}
	return false
}

func (f filters) patternAt(units []unit, i int) bool {
	for k, sp := range f.pattern {
		if !sp.match(units[i+k]) {
			return false
		}
	}
	return true
}

func allText(g []post) string {
	var b strings.Builder
	for _, p := range g {
		b.WriteString(p.text)
		b.WriteByte('\n')
	}
	return b.String()
}

// stats of a group: the highest view and forward count of its messages (an
// album's messages share them), and all reactions added up.
func stats(g []post) (views, reactions, forwards int) {
	for _, p := range g {
		views = max(views, p.views)
		forwards = max(forwards, p.forwards)
		reactions += p.reactions
	}
	return views, reactions, forwards
}

// batches packs groups, in order, into forward calls of at most 100
// messages, never splitting a group.
func batches(groups [][]post) [][]post {
	var out [][]post
	var cur []post
	for _, g := range groups {
		if len(cur) > 0 && len(cur)+len(g) > batchMax {
			out = append(out, cur)
			cur = nil
		}
		cur = append(cur, g...)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// describe summarizes a group for --dry-run: date, post types, ids, numbers.
func describe(g []post) string {
	var parts []string
	for _, u := range toUnits(g) {
		k := u[0].kind
		if u[0].ext != "" {
			k += " ." + u[0].ext
		}
		if len(u) > 1 {
			k = fmt.Sprintf("album(%d)", len(u))
		}
		if u.hasText() {
			k += "+text"
		}
		parts = append(parts, k)
	}
	views, reactions, forwards := stats(g)
	ids := fmt.Sprint(g[0].id)
	if len(g) > 1 {
		ids += fmt.Sprintf("-%d", g[len(g)-1].id)
	}
	return fmt.Sprintf("%s  %-28s ids %-12s %s views, %s reactions, %s forwards",
		time.Unix(g[0].date, 0).Local().Format(time.DateOnly), strings.Join(parts, ", "), ids,
		humanCount(views), humanCount(reactions), humanCount(forwards))
}
