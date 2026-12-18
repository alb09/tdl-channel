package main

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
	"golang.org/x/sync/errgroup"
)

// tagStat counts one hashtag across the scanned channels.
type tagStat struct {
	tag   string
	posts int
	chans map[int64]bool
	last  int64 // unix seconds of the newest post using it
}

// tagCounter adds up hashtags from many channels at once.
type tagCounter struct {
	mu    sync.Mutex
	stats map[string]*tagStat
}

func (c *tagCounter) add(chID int64, p post) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range tagsOf(p.text) {
		s := c.stats[t]
		if s == nil {
			s = &tagStat{tag: t, chans: map[int64]bool{}}
			c.stats[t] = s
		}
		s.posts++
		s.chans[chID] = true
		s.last = max(s.last, p.date)
	}
}

// sorted lists the tags: most used first, or by name (tag) or last use (newest).
func (c *tagCounter) sorted(order string) []*tagStat {
	var out []*tagStat
	for _, s := range c.stats {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case order == "tag":
			return a.tag < b.tag
		case order == "newest" && a.last != b.last:
			return a.last > b.last
		case a.posts != b.posts:
			return a.posts > b.posts
		}
		return a.tag < b.tag
	})
	return out
}

// listTags prints the hashtags used in the channels named in, or in all
// channels you are in, with how often, where and when they were last used.
// The filters choose which posts count; --since/--until limit the scan.
func listTags(ctx context.Context, api *tg.Client, in []string, f filters, limit, depth int) error {
	chans, err := channelsFor(ctx, api, in)
	if err != nil {
		return err
	}
	c := &tagCounter{stats: map[string]*tagStat{}}
	minDate, maxDate := f.dateRange()
	logf("channels: %d, reading up to %d posts in each…", len(chans), depth)
	var capped, done atomic.Int32

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(findParallel)
	for _, ch := range chans {
		g.Go(func() error {
			b := messages.NewQueryBuilder(api).GetHistory(ch.AsInputPeer()).BatchSize(100)
			if maxDate > 0 {
				b = b.OffsetDate(maxDate + 1) // history starts before this date
			}
			iter := b.Iter()
			for read := 0; iter.Next(gctx); read++ {
				if read == depth {
					capped.Add(1)
					break
				}
				msg, ok := iter.Value().Msg.(*tg.Message)
				if !ok {
					continue
				}
				if minDate > 0 && msg.Date < minDate {
					break // history comes newest first
				}
				if p := newPost(msg); f.keepPost(p) {
					c.add(ch.ID, p)
				}
			}
			if err := iter.Err(); err != nil {
				logf("skipped %q: %v", ch.Title, err)
			}
			if n := done.Add(1); n%25 == 0 && int(n) < len(chans) {
				logf("%d of %d channels read…", n, len(chans))
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}

	if n := capped.Load(); n > 0 {
		logf("channels with more than %d posts: %d; raise --depth or narrow with --since to count further back", depth, n)
	}
	list := c.sorted(f.sort)
	if len(list) == 0 {
		logf("no hashtags found in %d channels", len(chans))
		return nil
	}
	fmt.Printf("%-30s  %6s  %8s  %s\n", "TAG", "POSTS", "CHANNELS", "LAST USED")
	for i, s := range list {
		if i == limit {
			fmt.Printf("... and %d more; raise --limit to see them\n", len(list)-limit)
			break
		}
		fmt.Printf("%s  %6d  %8d  %s\n", pad("#"+s.tag, 30), s.posts, len(s.chans),
			time.Unix(s.last, 0).Local().Format(time.DateOnly))
	}
	return nil
}

// channelsFor resolves --in, or lists all channels you are in.
func channelsFor(ctx context.Context, api *tg.Client, in []string) ([]*tg.Channel, error) {
	var chans []*tg.Channel
	if len(in) == 0 {
		mine, err := myChannels(ctx, api, nil)
		if err != nil {
			return nil, err
		}
		for _, h := range mine {
			chans = append(chans, h.ch)
		}
		return chans, nil
	}
	for _, ref := range in {
		ch, err := resolveChannel(ctx, api, ref)
		if err != nil {
			return nil, err
		}
		chans = append(chans, ch)
	}
	return chans, nil
}
