// Command tdl-channel is a tdl extension for Telegram channels.
//
//	tdl channel search [--global] [WORDS...]
//	tdl channel find [WORDS...] [--in CHANNELS] [filters] [--sort ORDER] [--limit N] [--context N]
//	tdl channel tags [--in CHANNELS] [filters] [--sort tag|newest] [--limit N]
//	tdl channel clone [--dry-run] [--title NAME] [filters] [--sort ORDER] SOURCE
//
// search finds channels by name among your chats (with --global also in
// Telegram's public directory), best match first, with their ids. clone copies a whole channel
// into a new private channel owned by the logged-in account; SOURCE is a
// numeric id, @name or t.me link. find searches messages and files across
// many channels at once, with the same filters. Filters pick posts by type, sequence
// (--pattern), date, text and views; --sort sets the copy order.
//
// clone creates a private broadcast channel with the source's title, description
// and photo, then copies every post oldest first with messages.forwardMessages
// and drop_author set, so copies carry no "Forwarded from" header. Albums stay
// grouped. Progress is saved after every batch: a rerun resumes, and running it
// again later copies only the posts added since.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"github.com/iyear/tdl/extension"
	"github.com/spf13/pflag"
)

const batchPause = time.Second

// state is persisted per source channel in the extension's data directory.
type state struct {
	SourceID       int64  `json:"source_id"`
	SourceTitle    string `json:"source_title"`
	DestID         int64  `json:"dest_id"`
	DestAccessHash int64  `json:"dest_access_hash"`
	PhotoDone      bool   `json:"photo_done"`
	LastCopiedID   int    `json:"last_copied_id"`   // oldest-first copies resume after this
	Copied         []int  `json:"copied,omitempty"` // other orders: first id of each copied group
}

// unitErrors are caused by one specific post, not by the whole request.
var unitErrors = []string{
	"BROADCAST_PUBLIC_VOTERS_FORBIDDEN", "QUIZ_ANSWER_MISSING", "MEDIA_EMPTY",
	"MEDIA_INVALID", "MESSAGE_ID_INVALID", "MSG_ID_INVALID", "GROUPED_MEDIA_INVALID",
}

func main() {
	dryRun := pflag.Bool("dry-run", false, "clone: show what would happen, change nothing")
	title := pflag.String("title", "", "clone: title for the new channel (default: same as source)")
	only := pflag.String("only", "", "only posts of these types, e.g. photo,video+text")
	pattern := pflag.String("pattern", "", "clone: only runs of consecutive posts matching these types in order, e.g. photo,video+text")
	since := pflag.String("since", "", "only posts from this day on (YYYY-MM-DD)")
	until := pflag.String("until", "", "only posts up to this day (YYYY-MM-DD)")
	match := pflag.String("match", "", "only posts whose text matches this regular expression (case-insensitive)")
	minViews := pflag.Int("min-views", 0, "only posts with at least this many views")
	minDur := pflag.String("min-duration", "", "only video and audio at least this long: 90, 1:30, 1m30s")
	maxDur := pflag.String("max-duration", "", "only video and audio at most this long")
	minSize := pflag.String("min-size", "", "only files at least this big: 500K, 10M, 1.5G")
	maxSize := pflag.String("max-size", "", "only files at most this big")
	tags := pflag.String("tag", "", "only posts with any of these hashtags, comma-separated, e.g. tutorial,howto")
	order := pflag.String("sort", "", "copy or result order: oldest, newest, views, reactions, forwards, tag (clone: oldest, find: newest)")
	in := pflag.StringSlice("in", nil, "find: only these channels, comma-separated ids, @names or links (default: all yours)")
	limit := pflag.Int("limit", 50, "find, tags: results to show")
	around := pflag.Int("context", 0, "find: also show this many messages before and after each result")
	depth := pflag.Int("depth", 3000, "find, tags: messages to read per channel at most (per type for find; tags without --in: 300)")
	global := pflag.Bool("global", false, "search: also look in Telegram's public directory for channels you have not joined")
	pflag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: tdl channel search [--global] [WORDS...]")
		fmt.Fprintln(os.Stderr, "       tdl channel clone [--dry-run] [--title NAME] [filters] [--sort ORDER] SOURCE")
		fmt.Fprintln(os.Stderr, "       tdl channel find [WORDS...] [--in CHANNELS] [filters] [--sort ORDER] [--limit N] [--context N]")
		fmt.Fprintln(os.Stderr, "       tdl channel tags [--in CHANNELS] [filters] [--sort tag|newest] [--limit N]")
		fmt.Fprintln(os.Stderr, "search: your channels matching WORDS, best first; --global adds public channels you have not joined")
		fmt.Fprintln(os.Stderr, "SOURCE: numeric channel id, @name or https://t.me/... link")
		fmt.Fprintln(os.Stderr, "post types: "+typeNames()+";")
		fmt.Fprintln(os.Stderr, "  add +text or -text for with or without caption; a|b for either, e.g. --pattern \"picture, video+text|music\"")
		pflag.PrintDefaults()
	}
	pflag.Parse()
	args := pflag.Args()
	if len(args) == 0 {
		pflag.Usage()
		os.Exit(2)
	}

	var cmd func(context.Context, *extension.Extension) error
	switch {
	case args[0] == "search":
		cmd = func(ctx context.Context, e *extension.Extension) error {
			return search(ctx, e.Client().API(), args[1:], *global)
		}
	case args[0] == "find":
		if *pattern != "" {
			fmt.Fprintln(os.Stderr, "error: --pattern works with clone only")
			os.Exit(2)
		}
		if *limit < 1 || *depth < 1 || *around < 0 || *around > 50 {
			fmt.Fprintln(os.Stderr, "error: --limit and --depth must be at least 1, --context between 0 and 50")
			os.Exit(2)
		}
		sortBy := *order
		if sortBy == "" {
			sortBy = "newest"
		}
		f, err := newFilters(options{only: *only, since: *since, until: *until, match: *match, minViews: *minViews, tags: *tags,
			minDuration: *minDur, maxDuration: *maxDur, minSize: *minSize, maxSize: *maxSize, order: sortBy})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		cmd = func(ctx context.Context, e *extension.Extension) error {
			return find(ctx, e.Client().API(), args[1:], *in, f, *limit, *around, *depth)
		}
	case args[0] == "tags" && len(args) == 1:
		if *pattern != "" {
			fmt.Fprintln(os.Stderr, "error: --pattern works with clone only")
			os.Exit(2)
		}
		if *order != "" && *order != "tag" && *order != "newest" {
			fmt.Fprintln(os.Stderr, "error: tags sorts by use (default), tag or newest")
			os.Exit(2)
		}
		if *limit < 1 || *depth < 1 {
			fmt.Fprintln(os.Stderr, "error: --limit and --depth must be at least 1")
			os.Exit(2)
		}
		f, err := newFilters(options{only: *only, since: *since, until: *until, match: *match, minViews: *minViews, tags: *tags,
			minDuration: *minDur, maxDuration: *maxDur, minSize: *minSize, maxSize: *maxSize, order: *order})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		if len(*in) == 0 && !pflag.CommandLine.Changed("depth") {
			*depth = 300 // all channels at 3000 posts each would take hours
		}
		cmd = func(ctx context.Context, e *extension.Extension) error {
			return listTags(ctx, e.Client().API(), *in, f, *limit, *depth)
		}
	case args[0] == "clone" && len(args) == 2:
		f, err := newFilters(options{only: *only, pattern: *pattern, since: *since, until: *until, match: *match, tags: *tags,
			minViews: *minViews, minDuration: *minDur, maxDuration: *maxDur, minSize: *minSize, maxSize: *maxSize, order: *order})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		cmd = func(ctx context.Context, e *extension.Extension) error {
			return run(ctx, e, args[1], *title, *dryRun, f)
		}
	default:
		pflag.Usage()
		switch args[0] {
		case "clone":
			fmt.Fprintln(os.Stderr, "\nerror: clone takes exactly one channel: an id, @name or t.me link")
		case "tags":
			fmt.Fprintln(os.Stderr, "\nerror: tags takes no words; narrow it with --in, --since or --only")
		default:
			fmt.Fprintf(os.Stderr, "\nerror: unknown command %q; use search, find, tags or clone\n", args[0])
		}
		os.Exit(2)
	}
	extension.New(extension.Options{})(cmd)
}

func run(ctx context.Context, e *extension.Extension, source, title string, dryRun bool, f filters) error {
	api := e.Client().API()

	src, err := resolveChannel(ctx, api, source)
	if err != nil {
		return err
	}
	if src.Noforwards {
		return errors.Errorf("%q has content protection enabled; its owner disallows copying", src.Title)
	}
	srcPeer := &tg.InputPeerChannel{ChannelID: src.ID, AccessHash: src.AccessHash}

	full, err := api.ChannelsGetFullChannel(ctx, src.AsInput())
	if err != nil {
		return errors.Wrap(err, "get source details")
	}
	about := ""
	if cf, ok := full.FullChat.(*tg.ChannelFull); ok {
		about = cf.About
	}
	logf("source: %q (id %d)", src.Title, src.ID)

	statePath := filepath.Join(e.Config().DataDir, "clones", f.stateName(src.ID))
	st, err := loadState(statePath)
	if err != nil {
		return err
	}

	// oldest first resumes after the last copied post; other orders read the
	// whole history and skip the groups they copied before
	after := st.LastCopiedID
	if f.sort != "oldest" {
		after = 0
	}
	minDate, maxDate := f.dateRange()
	posts, err := pendingPosts(ctx, api, srcPeer, after, minDate, maxDate)
	if err != nil {
		return err
	}
	groups := f.plan(posts)
	if f.sort != "oldest" {
		groups = notCopied(groups, st.Copied)
	}
	total := 0
	for _, g := range groups {
		total += len(g)
	}

	if title == "" {
		title = src.Title
	}
	_, hasPhoto := src.Photo.(*tg.ChatPhoto)

	if dryRun {
		if st.DestID == 0 {
			logf("would create private channel %q", title)
		} else {
			logf("would reuse destination channel id %d", st.DestID)
		}
		if !st.PhotoDone {
			logf("would copy the channel photo: %v", hasPhoto)
		}
		logf("would copy %d messages in %d posts or groups, order: %s, without forward headers", total, len(groups), f.sort)
		for i, g := range groups {
			if i == previewRows {
				logf("... and %d more", len(groups)-previewRows)
				break
			}
			fmt.Println("    " + describe(g))
		}
		return nil
	}

	// 1. create the private channel (once)
	if st.DestID == 0 {
		dest, err := createChannel(ctx, api, title, about)
		if err != nil {
			return err
		}
		st = state{SourceID: src.ID, SourceTitle: src.Title, DestID: dest.ID, DestAccessHash: dest.AccessHash}
		if err := saveState(statePath, st); err != nil {
			return err
		}
		logf("created private channel %q (id %d)", title, dest.ID)
	} else {
		logf("reusing destination channel id %d", st.DestID)
	}
	destPeer := &tg.InputPeerChannel{ChannelID: st.DestID, AccessHash: st.DestAccessHash}

	// 2. copy the photo (once)
	if !st.PhotoDone {
		if hasPhoto {
			dest := &tg.InputChannel{ChannelID: st.DestID, AccessHash: st.DestAccessHash}
			if err := copyPhoto(ctx, api, src.Photo.(*tg.ChatPhoto), srcPeer, dest); err != nil {
				return err
			}
			logf("copied the channel photo")
		}
		st.PhotoDone = true
		if err := saveState(statePath, st); err != nil {
			return err
		}
	}

	// 3. copy posts: oldest first in batches, other orders group by group
	if len(groups) == 0 {
		logf("nothing new to copy")
		return nil
	}
	logf("copying %d messages, order: %s", total, f.sort)
	copied := 0
	step := batches(groups)
	if f.sort != "oldest" {
		step = groups // each forward call keeps the chosen order
	}
	for _, batch := range step {
		if err := forwardBatch(ctx, api, srcPeer, destPeer, batch); err != nil {
			return err
		}
		copied += len(batch)
		if f.sort == "oldest" {
			st.LastCopiedID = batch[len(batch)-1].id
		} else {
			st.Copied = append(st.Copied, batch[0].id)
		}
		if err := saveState(statePath, st); err != nil {
			return err
		}
		logf("%d/%d", copied, total)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(batchPause):
		}
	}
	logf("done: %q copied to private channel id %d", src.Title, st.DestID)
	return nil
}

// resolveChannel accepts @name, t.me links and numeric ids (bare or -100
// prefixed). It never guesses from a name: that is what search is for.
func resolveChannel(ctx context.Context, api *tg.Client, ref string) (*tg.Channel, error) {
	s := strings.TrimSpace(ref)
	for _, p := range []string{"https://", "http://", "t.me/", "telegram.me/", "@"} {
		s = strings.TrimPrefix(s, p)
	}
	s = linkTarget(s)

	if id, err := strconv.ParseInt(s, 10, 64); err == nil {
		return findChannelInDialogs(ctx, api, bareChannelID(id))
	}

	res, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: s})
	if err != nil {
		return nil, errors.Wrapf(err, "resolve %q (to find a channel by name: tdl channel search %s)", ref, ref)
	}
	for _, c := range res.Chats {
		if ch, ok := c.(*tg.Channel); ok {
			if !ch.Broadcast {
				return nil, errors.Errorf("%q is a group, not a channel", ref)
			}
			return ch, nil
		}
	}
	return nil, errors.Errorf("%q is not a channel", ref)
}

// linkTarget reduces a link path to the channel part: "c/123/45" (private
// post link) gives "123", "name/45" (public post link) gives "name".
func linkTarget(s string) string {
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) >= 2 && parts[0] == "c" {
		return parts[1]
	}
	return parts[0]
}

// bareChannelID turns the Bot API form -100xxxxxxxxxx into xxxxxxxxxx.
func bareChannelID(id int64) int64 {
	if id < 0 {
		return -id - 1_000_000_000_000
	}
	return id
}

func findChannelInDialogs(ctx context.Context, api *tg.Client, id int64) (*tg.Channel, error) {
	iter := dialogs.NewQueryBuilder(api).GetDialogs().BatchSize(100).Iter()
	for iter.Next(ctx) {
		if ch, ok := iter.Value().Entities.Channel(id); ok && ch.Broadcast {
			return ch, nil
		}
	}
	if err := iter.Err(); err != nil {
		return nil, errors.Wrap(err, "list dialogs")
	}
	return nil, errors.Errorf("no channel with id %d among your chats", id)
}

// pendingPosts returns the posts newer than after, oldest first.
// pendingPosts reads the posts newer than after, oldest first. With
// minDate/maxDate (unix seconds, 0 for none) it reads only that range, so a
// date filter on a huge channel does not read all of its history.
func pendingPosts(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, after, minDate, maxDate int) ([]post, error) {
	var out []post
	b := messages.NewQueryBuilder(api).GetHistory(peer).BatchSize(100)
	if maxDate > 0 {
		b = b.OffsetDate(maxDate + 1)
	}
	iter := b.Iter()
	for read := 1; iter.Next(ctx); read++ {
		if read%5000 == 0 {
			logf("read %d posts…", read)
		}
		m := iter.Value().Msg
		if m.GetID() <= after {
			break // history comes newest first
		}
		if msg, ok := m.(*tg.Message); ok && minDate > 0 && msg.Date < minDate {
			break
		}
		msg, ok := m.(*tg.Message) // service messages cannot be forwarded
		if !ok {
			continue
		}
		out = append(out, newPost(msg))
	}
	if err := iter.Err(); err != nil {
		return nil, errors.Wrap(err, "read source history")
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

const previewRows = 15

// notCopied drops the groups whose first message an earlier run copied.
func notCopied(groups [][]post, copied []int) [][]post {
	done := make(map[int]bool, len(copied))
	for _, id := range copied {
		done[id] = true
	}
	var out [][]post
	for _, g := range groups {
		if !done[g[0].id] {
			out = append(out, g)
		}
	}
	return out
}

// mediaKind names a message's content as the --only and --pattern types do.
func mediaKind(m tg.MessageMediaClass) string {
	switch m := m.(type) {
	case nil, *tg.MessageMediaWebPage:
		return "text"
	case *tg.MessageMediaPhoto:
		return "photo"
	case *tg.MessageMediaPoll:
		return "poll"
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok {
			return "file"
		}
		return documentKind(doc.Attributes)
	default:
		return "other"
	}
}

// newPost reads what the filters and the search results need from a message.
func newPost(msg *tg.Message) post {
	group, _ := msg.GetGroupedID()
	views, _ := msg.GetViews()
	forwards, _ := msg.GetForwards()
	reactions := 0
	if r, ok := msg.GetReactions(); ok {
		for _, c := range r.Results {
			reactions += c.Count
		}
	}
	f := fileInfo(msg.Media)
	return post{
		id: msg.ID, group: group, date: int64(msg.Date), kind: mediaKind(msg.Media), text: msg.Message,
		mime: f.mime, ext: f.ext, name: f.name, size: f.size, duration: f.duration,
		views: views, reactions: reactions, forwards: forwards,
	}
}

type file struct {
	mime, ext, name string
	size            int64
	duration        int // seconds
}

// fileInfo describes an attached document: lowercase MIME type and
// extension, a display name ("Artist – Title" for songs, else the file
// name), the size and the play length. Zero for posts without a document.
func fileInfo(m tg.MessageMediaClass) file {
	md, ok := m.(*tg.MessageMediaDocument)
	if !ok {
		return file{}
	}
	doc, ok := md.Document.(*tg.Document)
	if !ok {
		return file{}
	}
	f := file{mime: strings.ToLower(doc.MimeType), size: doc.Size}
	var song string
	for _, a := range doc.Attributes {
		switch a := a.(type) {
		case *tg.DocumentAttributeFilename:
			f.name = a.FileName
			f.ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(a.FileName)), ".")
		case *tg.DocumentAttributeAudio:
			song = strings.Trim(a.Performer+" – "+a.Title, " –")
			f.duration = a.Duration
		case *tg.DocumentAttributeVideo:
			f.duration = int(math.Round(a.Duration))
		}
	}
	if song != "" {
		f.name = song
	}
	return f
}

func documentKind(attrs []tg.DocumentAttributeClass) string {
	kind := "file"
	for _, a := range attrs {
		switch a := a.(type) {
		case *tg.DocumentAttributeAnimated:
			return "gif" // gifs also carry a video attribute
		case *tg.DocumentAttributeSticker:
			return "sticker"
		case *tg.DocumentAttributeVideo:
			kind = "video"
			if a.RoundMessage {
				kind = "round"
			}
		case *tg.DocumentAttributeAudio:
			if kind == "file" {
				kind = "audio"
				if a.Voice {
					kind = "voice"
				}
			}
		}
	}
	return kind
}

// albums splits a batch into single posts and whole albums.
func albums(batch []post) [][]post {
	var out [][]post
	for _, p := range batch {
		n := len(out)
		if n > 0 && p.group != 0 && out[n-1][0].group == p.group {
			out[n-1] = append(out[n-1], p)
			continue
		}
		out = append(out, []post{p})
	}
	return out
}

func createChannel(ctx context.Context, api *tg.Client, name, about string) (*tg.Channel, error) {
	upd, err := api.ChannelsCreateChannel(ctx, &tg.ChannelsCreateChannelRequest{
		Broadcast: true,
		Title:     name,
		About:     about,
	})
	if err != nil {
		return nil, errors.Wrap(err, "create channel")
	}
	var chats []tg.ChatClass
	switch u := upd.(type) {
	case *tg.Updates:
		chats = u.Chats
	case *tg.UpdatesCombined:
		chats = u.Chats
	}
	for _, c := range chats {
		if ch, ok := c.(*tg.Channel); ok {
			return ch, nil
		}
	}
	return nil, errors.New("create channel: no channel in response")
}

func copyPhoto(ctx context.Context, api *tg.Client, photo *tg.ChatPhoto, srcPeer tg.InputPeerClass, dest tg.InputChannelClass) error {
	var buf bytes.Buffer
	loc := &tg.InputPeerPhotoFileLocation{Big: true, Peer: srcPeer, PhotoID: photo.PhotoID}
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &buf); err != nil {
		return errors.Wrap(err, "download source photo")
	}
	file, err := uploader.NewUploader(api).FromBytes(ctx, "photo.jpg", buf.Bytes())
	if err != nil {
		return errors.Wrap(err, "upload photo")
	}
	_, err = api.ChannelsEditPhoto(ctx, &tg.ChannelsEditPhotoRequest{
		Channel: dest,
		Photo:   &tg.InputChatUploadedPhoto{File: file},
	})
	if err != nil {
		return errors.Wrap(err, "set channel photo")
	}
	return nil
}

// forwardBatch copies a batch anonymously. If Telegram rejects it because of one
// post (for example a poll with public voters), it retries album by album and
// skips only what cannot be copied.
func forwardBatch(ctx context.Context, api *tg.Client, from, to tg.InputPeerClass, batch []post) error {
	err := forward(ctx, api, from, to, batch)
	switch {
	case err == nil:
		return nil
	case tgerr.Is(err, "CHAT_FORWARDS_RESTRICTED"):
		return errors.New("the source channel disallows copying (content protection)")
	case !tgerr.Is(err, unitErrors...):
		return errors.Wrapf(err, "copy posts %d-%d", batch[0].id, batch[len(batch)-1].id)
	}
	for _, unit := range albums(batch) {
		if err := forward(ctx, api, from, to, unit); err != nil {
			if !tgerr.Is(err, unitErrors...) {
				return errors.Wrapf(err, "copy post %d", unit[0].id)
			}
			logf("skipped post %d: %v", unit[0].id, err)
		}
	}
	return nil
}

func forward(ctx context.Context, api *tg.Client, from, to tg.InputPeerClass, posts []post) error {
	ids := make([]int, len(posts))
	rnd := make([]int64, len(posts))
	for i, p := range posts {
		ids[i] = p.id
		rnd[i] = randomID()
	}
	_, err := api.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
		Silent:     true,
		DropAuthor: true, // anonymous copy: no "Forwarded from" header
		FromPeer:   from,
		ID:         ids,
		RandomID:   rnd,
		ToPeer:     to,
	})
	return err
}

func randomID() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on Linux
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func loadState(path string) (state, error) {
	var st state
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, errors.Wrap(err, "read state")
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, errors.Wrap(err, "parse state")
	}
	return st, nil
}

// saveState writes atomically so a crash never leaves a half-written file.
func saveState(path string, st state) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.Wrap(err, "create state dir")
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return errors.Wrap(err, "encode state")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return errors.Wrap(err, "write state")
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Wrap(err, "save state")
	}
	return nil
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "==> "+format+"\n", args...)
}
