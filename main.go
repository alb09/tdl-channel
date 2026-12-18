// Command tdl-channel is a tdl extension for Telegram channels.
//
//	tdl channel search [WORDS...]
//	tdl channel clone [--dry-run] [--title NAME] SOURCE
//
// search finds channels by name among your chats and Telegram's public
// directory, best match first, with their ids. clone copies a whole channel
// into a new private channel owned by the logged-in account; SOURCE is a
// numeric id, @name or t.me link.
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

const (
	batchSoftLimit = 90 // flush once a batch reaches this, never inside an album (max 10 items)
	batchPause     = time.Second
)

// state is persisted per source channel in the extension's data directory.
type state struct {
	SourceID       int64  `json:"source_id"`
	SourceTitle    string `json:"source_title"`
	DestID         int64  `json:"dest_id"`
	DestAccessHash int64  `json:"dest_access_hash"`
	PhotoDone      bool   `json:"photo_done"`
	LastCopiedID   int    `json:"last_copied_id"`
}

type post struct {
	id    int
	group int64
}

// unitErrors are caused by one specific post, not by the whole request.
var unitErrors = []string{
	"BROADCAST_PUBLIC_VOTERS_FORBIDDEN", "QUIZ_ANSWER_MISSING", "MEDIA_EMPTY",
	"MEDIA_INVALID", "MESSAGE_ID_INVALID", "MSG_ID_INVALID", "GROUPED_MEDIA_INVALID",
}

func main() {
	dryRun := pflag.Bool("dry-run", false, "clone: show what would happen, change nothing")
	title := pflag.String("title", "", "clone: title for the new channel (default: same as source)")
	pflag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: tdl channel search [WORDS...]")
		fmt.Fprintln(os.Stderr, "       tdl channel clone [--dry-run] [--title NAME] SOURCE")
		fmt.Fprintln(os.Stderr, "search: your channels and public channels matching WORDS, best first")
		fmt.Fprintln(os.Stderr, "SOURCE: numeric channel id, @name or https://t.me/... link")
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
			return search(ctx, e.Client().API(), args[1:])
		}
	case args[0] == "clone" && len(args) == 2:
		cmd = func(ctx context.Context, e *extension.Extension) error {
			return run(ctx, e, args[1], *title, *dryRun)
		}
	default:
		pflag.Usage()
		os.Exit(2)
	}
	extension.New(extension.Options{})(cmd)
}

func run(ctx context.Context, e *extension.Extension, source, title string, dryRun bool) error {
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

	statePath := filepath.Join(e.Config().DataDir, "clones", fmt.Sprintf("%d.json", src.ID))
	st, err := loadState(statePath)
	if err != nil {
		return err
	}

	posts, err := pendingPosts(ctx, api, srcPeer, st.LastCopiedID)
	if err != nil {
		return err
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
		logf("would copy %d posts, oldest first, without forward headers", len(posts))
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

	// 3. copy posts in batches, oldest first
	if len(posts) == 0 {
		logf("nothing new to copy")
		return nil
	}
	logf("copying %d posts", len(posts))
	copied := 0
	for _, batch := range batches(posts) {
		if err := forwardBatch(ctx, api, srcPeer, destPeer, batch); err != nil {
			return err
		}
		copied += len(batch)
		st.LastCopiedID = batch[len(batch)-1].id
		if err := saveState(statePath, st); err != nil {
			return err
		}
		logf("%d/%d", copied, len(posts))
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
func pendingPosts(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, after int) ([]post, error) {
	var out []post
	iter := messages.NewQueryBuilder(api).GetHistory(peer).BatchSize(100).Iter()
	for iter.Next(ctx) {
		m := iter.Value().Msg
		if m.GetID() <= after {
			break // history comes newest first
		}
		msg, ok := m.(*tg.Message) // service messages cannot be forwarded
		if !ok {
			continue
		}
		group, _ := msg.GetGroupedID()
		out = append(out, post{id: msg.ID, group: group})
	}
	if err := iter.Err(); err != nil {
		return nil, errors.Wrap(err, "read source history")
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// batches splits posts into forward calls of at most 100, never splitting an album.
func batches(posts []post) [][]post {
	var out [][]post
	var cur []post
	for _, p := range posts {
		inAlbum := len(cur) > 0 && p.group != 0 && p.group == cur[len(cur)-1].group
		if len(cur) >= batchSoftLimit && !inAlbum {
			out = append(out, cur)
			cur = nil
		}
		cur = append(cur, p)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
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
	fmt.Printf("==> "+format+"\n", args...)
}
