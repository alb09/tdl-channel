package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
	"golang.org/x/text/unicode/norm"
)

const (
	maxShown     = 20 // rows printed; details cost one request per row
	globalLimit  = 50 // public channels asked from Telegram's directory
	publicFloor  = 0.5
	phraseBonus  = 2
	exactBonus   = 3
	memberWeight = 0.5 // ties go to channels you are in
)

type hit struct {
	ch     *tg.Channel
	member bool
	score  float64
	order  int // dialog order (most recent first), then directory order
	subs   int // -1 when unknown
}

// search prints your channels that match words, best match first; with
// global also public channels you have not joined. No words lists all yours.
func search(ctx context.Context, api *tg.Client, words []string, global bool) error {
	query := normWords(strings.Join(words, " "))

	hits, err := myChannels(ctx, api, query)
	if err != nil {
		return err
	}
	if global && len(query) > 0 {
		public, err := publicChannels(ctx, api, strings.Join(words, " "), query, hits)
		if err != nil {
			logf("public search failed, showing your channels only: %v", err)
		}
		hits = append(hits, public...)
	}
	if len(hits) == 0 {
		logf("no channel matches %q; try fewer or shorter words", strings.Join(words, " "))
		return nil
	}

	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.score != b.score {
			return a.score > b.score
		}
		return a.order < b.order
	})
	shown := hits
	if len(shown) > maxShown {
		shown = shown[:maxShown]
	}
	for i := range shown {
		shown[i].subs = subscribers(ctx, api, shown[i].ch)
	}

	fmt.Printf("%3s  %-14s %7s  %-7s  %-33s %s\n", "#", "ID", "SUBS", "YOU", "USERNAME", "TITLE")
	for i, h := range shown {
		title := h.ch.Title
		if h.ch.Noforwards {
			title += "  (protected, cannot be cloned)"
		}
		fmt.Printf("%3d  %-14d %7s  %-7s  %s %s\n",
			i+1, h.ch.ID, humanCount(h.subs), role(h), pad(username(h.ch), 33), clean(title)) // usernames have at most 32 characters
	}
	if more := len(hits) - len(shown); more > 0 {
		fmt.Printf("     ... and %d more; add words to narrow it down\n", more)
	}
	return nil
}

func myChannels(ctx context.Context, api *tg.Client, query []string) ([]hit, error) {
	var out []hit
	iter := dialogs.NewQueryBuilder(api).GetDialogs().BatchSize(100).Iter()
	for n := 0; iter.Next(ctx); n++ {
		elem := iter.Value()
		p, ok := elem.Peer.(*tg.InputPeerChannel)
		if !ok {
			continue
		}
		ch, ok := elem.Entities.Channel(p.ChannelID)
		if !ok || !ch.Broadcast {
			continue
		}
		s := 1.0
		if len(query) > 0 {
			if isID(query, ch.ID) {
				s = idScore
			} else if s = score(query, ch.Title, ch.Username); s == 0 {
				continue
			}
			s += memberWeight
		}
		out = append(out, hit{ch: ch, member: true, score: s, order: n})
	}
	if err := iter.Err(); err != nil {
		return nil, errors.Wrap(err, "list your chats")
	}
	return out, nil
}

// publicChannels asks Telegram's directory, which matches on its own terms;
// results our scorer rejects still show, ranked last.
func publicChannels(ctx context.Context, api *tg.Client, q string, query []string, mine []hit) ([]hit, error) {
	found, err := api.ContactsSearch(ctx, &tg.ContactsSearchRequest{Q: q, Limit: globalLimit})
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]bool, len(mine))
	for _, h := range mine {
		seen[h.ch.ID] = true
	}
	var out []hit
	for i, c := range found.Chats {
		ch, ok := c.(*tg.Channel)
		if !ok || !ch.Broadcast || seen[ch.ID] {
			continue
		}
		seen[ch.ID] = true
		s := score(query, ch.Title, ch.Username)
		if s < publicFloor {
			s = publicFloor
		}
		out = append(out, hit{ch: ch, member: !ch.Left, score: s, order: 1_000_000 + i})
	}
	return out, nil
}

// subscribers returns the subscriber count, asking Telegram when the list
// did not include it; -1 when unknown.
func subscribers(ctx context.Context, api *tg.Client, ch *tg.Channel) int {
	if n, ok := ch.GetParticipantsCount(); ok {
		return n
	}
	full, err := api.ChannelsGetFullChannel(ctx, ch.AsInput())
	if err != nil {
		return -1
	}
	if cf, ok := full.FullChat.(*tg.ChannelFull); ok {
		if n, ok := cf.GetParticipantsCount(); ok {
			return n
		}
	}
	return -1
}

func role(h hit) string {
	switch {
	case h.ch.Creator:
		return "owner"
	case h.member && !h.ch.AdminRights.Zero():
		return "admin"
	case h.member:
		return "member"
	default:
		return "public"
	}
}

func username(ch *tg.Channel) string {
	if ch.Username == "" {
		return "-"
	}
	return "@" + ch.Username
}

func humanCount(n int) string {
	switch {
	case n < 0:
		return "?"
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return trimZero(float64(n)/1000) + "k"
	default:
		return trimZero(float64(n)/1_000_000) + "M"
	}
}

func trimZero(f float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
}

// score rates how well query matches a channel's title and username: 0 means
// no match. Every query word must match some word, exactly, as a prefix, as a
// substring, or with a small typo. Whole-phrase and exact-title matches rank higher.
func score(query []string, title, user string) float64 {
	if len(query) == 0 {
		return 1
	}
	tw := normWords(title)
	words := append(append([]string{}, tw...), normWords(user)...)
	if u := normWords(strings.ReplaceAll(user, "_", "")); len(u) == 1 {
		words = append(words, u[0]) // "fam_archive" also matches "famarchive"
	}

	total := 0.0
	for _, q := range query {
		best := 0.0
		for _, w := range words {
			best = max(best, wordScore(q, w))
		}
		if best == 0 {
			return 0
		}
		total += best
	}
	t, q := strings.Join(tw, " "), strings.Join(query, " ")
	switch {
	case t == q:
		total += exactBonus
	case len(query) > 1 && strings.Contains(t, q):
		total += phraseBonus
	}
	return total
}

func wordScore(q, w string) float64 {
	switch {
	case q == w:
		return 3
	case strings.HasPrefix(w, q):
		return 2
	case len([]rune(q)) >= 3 && strings.Contains(w, q):
		return 1.5
	}
	qr, wr := []rune(q), []rune(w)
	if len(qr) < 4 {
		return 0
	}
	allowed := 1
	if len(qr) >= 8 {
		allowed = 2
	}
	// a typo in the whole word, or in a word typed only partly
	if typoDistance(qr, wr) <= allowed || (len(wr) > len(qr) && typoDistance(qr, wr[:len(qr)]) <= allowed) {
		return 1
	}
	return 0
}

// normWords lowercases s, strips accents, and splits it into words of
// letters and digits; emoji and punctuation separate words.
func normWords(s string) []string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r): // accent marks left over from NFD
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Fields(b.String())
}

// typoDistance counts the edits between a and b: inserting, deleting or
// changing a letter, or swapping two neighbors (optimal string alignment).
func typoDistance(a, b []rune) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// idScore puts a channel whose ID was typed above every name match.
const idScore = 100

// isID reports whether the query is the channel's ID, also in the -100…
// form tdl and bots show.
func isID(query []string, id int64) bool {
	if len(query) != 1 {
		return false
	}
	q := strings.TrimPrefix(query[0], "100")
	return query[0] == strconv.FormatInt(id, 10) || q == strconv.FormatInt(id, 10)
}
