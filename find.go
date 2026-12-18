package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"golang.org/x/sync/errgroup"
)

const findParallel = 3 // channels searched at once; more only invites flood waits

// found is one search result.
type found struct {
	p             post
	chID          int64
	chHash        int64 // access hash, to read the channel again for --context
	chTitle       string
	chUser        string
	before, after []post // --context: neighbors in the channel, oldest first
}

// link opens the message in Telegram and works with `tdl dl -u`.
func (r found) link() string {
	if r.chUser != "" {
		return fmt.Sprintf("https://t.me/%s/%d", r.chUser, r.p.id)
	}
	return fmt.Sprintf("https://t.me/c/%d/%d", r.chID, r.p.id)
}

// find searches messages in many channels at once: the ones named in, or
// all channels you are in. Telegram does the text, date and media-type
// filtering on its servers; each result is then checked against the exact types.
func find(ctx context.Context, api *tg.Client, words []string, in []string, f filters, limit, around, depth int) error {
	keep := f.keepPost
	r := &results{seen: map[[2]int64]bool{}, depth: depth}
	r.minDate, _ = f.dateRange()

	var chans []*tg.Channel
	if len(in) > 0 {
		var err error
		if chans, err = channelsFor(ctx, api, in); err != nil {
			return err
		}
	}
	for _, q := range queries(words, f.tags) {
		var err error
		switch {
		case len(in) > 0:
			err = findIn(ctx, api, chans, q, f, limit, keep, r)
		default:
			// Telegram's global search needs words or a media type; without
			// either it refuses, and we read channel by channel instead
			err = findGlobal(ctx, api, q, f, limit, keep, r)
			if tgerr.Is(err, "SEARCH_QUERY_EMPTY", "QUERY_EMPTY") {
				err = findInMine(ctx, api, q, f, limit, keep, r)
			}
		}
		if err != nil {
			return err
		}
	}

	if r.capped > 0 {
		logf("searches stopped after reading %d messages: %d; raise --depth to look further back", depth, r.capped)
	}
	list := r.list
	sortFound(list, f)
	if len(list) == 0 {
		logf("nothing found")
		return nil
	}
	shown := list
	if len(shown) > limit {
		shown = shown[:limit]
	}
	if around > 0 {
		if err := withContext(ctx, api, shown, around); err != nil {
			return err
		}
		for _, x := range shown {
			fmt.Print(block(x))
		}
	} else {
		printTable(shown)
	}
	if more := len(list) - len(shown); more > 0 {
		fmt.Printf("... and %d more; narrow the search or raise --limit\n", more)
	}
	fmt.Println("download one with: tdl dl -u LINK")
	return nil
}

func printTable(shown []found) {
	fmt.Printf("%-10s  %-22s  %-12s  %6s  %8s  %-40s  %s\n", "DATE", "CHANNEL", "TYPE", "SIZE", "LENGTH", "NAME / TEXT", "LINK")
	for _, x := range shown {
		fmt.Printf("%-10s  %s  %-12s  %6s  %8s  %s  %s\n",
			time.Unix(x.p.date, 0).Local().Format(time.DateOnly), pad(x.chTitle, 22), typeLabel(x.p),
			humanBytes(x.p.size), clock(x.p.duration), pad(label(x.p), 40), x.link())
	}
}

// withContext fetches n messages before and after each result, three
// channels at a time.
func withContext(ctx context.Context, api *tg.Client, shown []found, n int) error {
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(findParallel)
	for i := range shown {
		g.Go(func() error {
			x := &shown[i]
			res, err := api.MessagesGetHistory(gctx, &tg.MessagesGetHistoryRequest{
				Peer:      &tg.InputPeerChannel{ChannelID: x.chID, AccessHash: x.chHash},
				OffsetID:  x.p.id,
				AddOffset: -(n + 1), // start n messages newer than the result
				Limit:     2*n + 2,  // one spare: neighbors picks exactly n each side
			})
			if err != nil {
				logf("no context for %s: %v", x.link(), err)
				return nil
			}
			mod, ok := res.AsModified()
			if !ok {
				return nil
			}
			var posts []post
			for _, m := range mod.GetMessages() {
				if msg, ok := m.(*tg.Message); ok {
					posts = append(posts, newPost(msg))
				}
			}
			x.before, x.after = neighbors(posts, x.p.id, n)
			return nil
		})
	}
	return g.Wait()
}

// neighbors picks the n posts before and after id, both oldest first, from
// posts in any order; the window Telegram returns may be off by one.
func neighbors(posts []post, id, n int) (before, after []post) {
	sort.Slice(posts, func(i, j int) bool { return posts[i].id < posts[j].id })
	for _, p := range posts {
		switch {
		case p.id < id:
			before = append(before, p)
		case p.id > id && len(after) < n:
			after = append(after, p)
		}
	}
	if len(before) > n {
		before = before[len(before)-n:]
	}
	return before, after
}

// block shows a result with its neighbors, the result marked with ">".
func block(x found) string {
	var b strings.Builder
	fmt.Fprintf(&b, "── %s · %s\n", x.chTitle, x.link())
	for _, p := range x.before {
		b.WriteString("   " + line(p) + "\n")
	}
	b.WriteString(" > " + line(x.p) + "\n")
	for _, p := range x.after {
		b.WriteString("   " + line(p) + "\n")
	}
	b.WriteString("\n")
	return b.String()
}

func line(p post) string {
	s := fmt.Sprintf("%s  %-12s  %s", time.Unix(p.date, 0).Local().Format("2006-01-02 15:04"), typeLabel(p), clip(label(p), 70))
	if p.size > 0 {
		s += "  " + humanBytes(p.size)
	}
	if p.duration > 0 {
		s += "  " + clock(p.duration)
	}
	return s
}

// queries are the texts to ask Telegram for: the words, or without words
// one "#tag" per --tag, so Telegram finds tagged posts on its side.
func queries(words []string, tags map[string]bool) []string {
	if q := strings.Join(words, " "); q != "" || len(tags) == 0 {
		return []string{q}
	}
	var out []string
	for t := range tags {
		out = append(out, "#"+t)
	}
	sort.Strings(out)
	return out
}

// results collects matches from parallel searches, once each.
type results struct {
	mu      sync.Mutex
	seen    map[[2]int64]bool
	list    []found
	depth   int // messages one search reads at most
	minDate int // --since as unix seconds: results come newest first, so stop there
	capped  int // searches that hit depth before finding enough
}

func (r *results) add(x found) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := [2]int64{x.chID, int64(x.p.id)}
	if !r.seen[k] {
		r.seen[k] = true
		r.list = append(r.list, x)
	}
}

func findGlobal(ctx context.Context, api *tg.Client, q string, f filters, limit int, keep func(post) bool, r *results) error {
	minDate, maxDate := f.dateRange()
	for _, name := range serverFilters(f.only) {
		b := messages.NewQueryBuilder(api).SearchGlobal().BroadcastsOnly(true).Q(q).Filter(toFilter(name)).BatchSize(100)
		if minDate > 0 {
			b = b.MinDate(minDate)
		}
		if maxDate > 0 {
			b = b.MaxDate(maxDate)
		}
		if err := collect(ctx, b.Iter(), nil, limit, keep, r); err != nil {
			return err
		}
	}
	return nil
}

func findInMine(ctx context.Context, api *tg.Client, q string, f filters, limit int, keep func(post) bool, r *results) error {
	mine, err := myChannels(ctx, api, nil)
	if err != nil {
		return err
	}
	chans := make([]*tg.Channel, len(mine))
	for i, h := range mine {
		chans[i] = h.ch
	}
	return findIn(ctx, api, chans, q, f, limit, keep, r)
}

func findIn(ctx context.Context, api *tg.Client, chans []*tg.Channel, q string, f filters, limit int, keep func(post) bool, r *results) error {
	minDate, maxDate := f.dateRange()
	if len(chans) > 1 {
		logf("searching %d channels one by one…", len(chans))
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(findParallel)
	for _, ch := range chans {
		for _, name := range serverFilters(f.only) {
			g.Go(func() error {
				b := messages.NewQueryBuilder(api).Search(ch.AsInputPeer()).Q(q).Filter(toFilter(name)).BatchSize(100)
				if minDate > 0 {
					b = b.MinDate(minDate)
				}
				if maxDate > 0 {
					b = b.MaxDate(maxDate)
				}
				if err := collect(gctx, b.Iter(), ch, limit, keep, r); err != nil {
					logf("skipped %q: %v", ch.Title, err) // one closed channel should not stop the rest
				}
				return nil
			})
		}
	}
	return g.Wait()
}

// collect reads one result stream, newest first, until limit matches. ch is
// the channel searched, or nil for global results that name their own.
func collect(ctx context.Context, iter *messages.Iterator, ch *tg.Channel, limit int, keep func(post) bool, r *results) error {
	depth := r.depth
	if ch == nil {
		depth *= 10 // the global search covers all channels in one stream
	}
	n, read := 0, 0
	for n < limit && iter.Next(ctx) {
		if read++; read > depth {
			r.mu.Lock()
			r.capped++
			r.mu.Unlock()
			break
		}
		elem := iter.Value()
		msg, ok := elem.Msg.(*tg.Message)
		if !ok {
			continue
		}
		if r.minDate > 0 && msg.Date < r.minDate {
			break // Telegram's global search does not always honor min_date
		}
		c := ch
		if c == nil {
			p, ok := elem.Peer.(*tg.InputPeerChannel)
			if !ok {
				continue
			}
			if c, ok = elem.Entities.Channel(p.ChannelID); !ok || !c.Broadcast {
				continue
			}
		}
		p := newPost(msg)
		if !keep(p) {
			continue
		}
		r.add(found{p: p, chID: c.ID, chHash: c.AccessHash, chTitle: c.Title, chUser: c.Username})
		n++
	}
	return iter.Err()
}

func toFilter(name string) tg.MessagesFilterClass {
	switch name {
	case "photos":
		return &tg.InputMessagesFilterPhotos{}
	case "video":
		return &tg.InputMessagesFilterVideo{}
	case "music":
		return &tg.InputMessagesFilterMusic{}
	case "voice":
		return &tg.InputMessagesFilterVoice{}
	case "gif":
		return &tg.InputMessagesFilterGif{}
	case "round":
		return &tg.InputMessagesFilterRoundVideo{}
	case "document":
		return &tg.InputMessagesFilterDocument{}
	default:
		return &tg.InputMessagesFilterEmpty{}
	}
}

// serverFilters names the Telegram search filters that together contain
// every post --only can match, so the server does most of the filtering.
// Types that can also arrive as plain files add the document filter.
func serverFilters(only []spec) []string {
	need := map[string]bool{}
	for _, sp := range only {
		for _, a := range sp {
			var names []string
			switch {
			case a.name[0] == '.', a.name == "document", a.name == "archive", a.name == "file":
				names = []string{"document"}
			case a.name == "photo":
				names = []string{"photos"}
			case a.name == "picture":
				names = []string{"photos", "document"}
			case a.name == "video":
				names = []string{"video", "document"}
			case a.name == "music":
				names = []string{"music", "document"}
			case a.name == "audio":
				names = []string{"music", "voice", "document"}
			case a.name == "voice", a.name == "gif", a.name == "round":
				names = []string{a.name}
			default: // text, sticker, poll, other, album, any
				return []string{"empty"}
			}
			for _, n := range names {
				need[n] = true
			}
		}
	}
	if len(need) == 0 {
		return []string{"empty"}
	}
	var out []string
	for n := range need {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// dateRange returns --since and --until as unix seconds for Telegram,
// 0 when unset; --until includes its whole day.
func (f filters) dateRange() (minDate, maxDate int) {
	if !f.since.IsZero() {
		minDate = int(f.since.Unix())
	}
	if !f.until.IsZero() {
		maxDate = int(f.until.AddDate(0, 0, 1).Unix()) - 1
	}
	return minDate, maxDate
}

func sortFound(list []found, f filters) {
	order := f.sort
	key := func(x found) int64 {
		switch order {
		case "views":
			return int64(x.p.views)
		case "reactions":
			return int64(x.p.reactions)
		case "forwards":
			return int64(x.p.forwards)
		case "oldest":
			return -x.p.date
		default: // newest
			return x.p.date
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if order == "tag" {
			if a, b := f.sortTag(list[i].p.text), f.sortTag(list[j].p.text); a != b {
				return a < b
			}
		} else if a, b := key(list[i]), key(list[j]); a != b {
			return a > b
		}
		return list[i].p.date > list[j].p.date
	})
}

func typeLabel(p post) string {
	if p.ext != "" {
		return p.kind + " ." + p.ext
	}
	return p.kind
}

// label is what a result shows: the file name or song, else the text.
func label(p post) string {
	if p.name != "" {
		return p.name
	}
	if t := clean(p.text); t != "" {
		return t
	}
	return "-"
}

// clock shows seconds as 4:05 or 1:02:03, "-" for none.
func clock(sec int) string {
	switch {
	case sec <= 0:
		return "-"
	case sec < 3600:
		return fmt.Sprintf("%d:%02d", sec/60, sec%60)
	default:
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
}

func humanBytes(n int64) string {
	switch {
	case n <= 0:
		return "-"
	case n < 1<<10:
		return fmt.Sprintf("%dB", n)
	case n < 1<<20:
		return trimZero(float64(n)/(1<<10)) + "K"
	case n < 1<<30:
		return trimZero(float64(n)/(1<<20)) + "M"
	default:
		return trimZero(float64(n)/(1<<30)) + "G"
	}
}
