# tdl channel

**A channel toolkit for [tdl](https://github.com/iyear/tdl)**
([docs](https://docs.iyear.me/tdl/)). Find your channels, search their posts
and files, explore their hashtags and clone whole channels, all from the
terminal and with the tdl login you already have.

```bash
tdl channel search berlin                             # which channel was it again?
tdl channel find --only music --since 2026-01-01      # every song posted this year
tdl channel find --tag live --context 2               # tagged posts and what surrounds them
tdl channel tags --in @music_archive                  # which tags does a channel use?
tdl channel clone --only video @music_archive         # copy only the videos
```

| Command | What it does |
|---|---|
| `search` | Finds a channel by name among the channels you are in (or, with `--global`, Telegram's public directory too) and shows its ID. |
| `find` | Searches messages and files across your channels by text, type, extension, tag, date, length and size, optionally with the messages around each result. |
| `tags` | Lists the hashtags your channels use, with counts and last use. |
| `clone` | Copies a channel into a new private channel you own: same title, description and photo, posts oldest first, without "Forwarded from" headers. |

## Install

Requires [tdl](https://docs.iyear.me/tdl/) with a working login (`tdl login`).
See tdl's [extensions guide](https://docs.iyear.me/tdl/guide/extensions) for
how extensions are installed, updated and removed.

```bash
tdl extension install alb09/tdl-channel
tdl extension upgrade           # later, to update
```

## Search

```bash
tdl channel search family photos            # your channels, best match first
tdl channel search                          # all channels you are in
tdl channel search --global family photos   # also public channels you have not joined
```

```
  #  ID                SUBS  YOU      USERNAME                 TITLE
  1  1234567890          12  owner    -                        Family Photos
  2  2345678901        1.2k  member   @famvid                  Family Videos
  3  3456789012        840k  public   @familyfun               Family Fun
```

Matching ignores case, accents and emoji, accepts the start of a word
(`fam pho`) and small typos (`famly`). Exact names rank first, then the
whole phrase, then single words. `YOU` shows whether you own, administer or
follow the channel; `public` (only with `--global`) means a public channel
you have not joined.

Other ways to get an ID:

- Telegram Desktop: Settings → Advanced → Experimental settings →
  "Show Peer IDs in Profile", then open the channel's profile.
- Post link: in `https://t.me/c/1234567890/123` the ID is `1234567890`.

## Find messages and files

Search posts across many channels at once: all channels you are in, or the
ones you list with `--in` (any channel you can read, joined or public). Telegram filters by text, date and media type on its side, so
only matches travel.

```bash
# one song in three channels, in March 2024
tdl channel find "artist song" --only music --in @chan1,@chan2,1234567890 \
  --since 2024-03-01 --until 2024-03-31

# flac and wav files in all your channels
tdl channel find --only ".flac, .wav"

# most viewed posts mentioning "tutorial" this year
tdl channel find tutorial --since 2024-01-01 --sort views --limit 20

# posts tagged #tutorial or #howto, grouped by tag
tdl channel find --tag tutorial,howto --sort tag

# videos between 10 and 30 minutes, under 500 MB
tdl channel find --only video --min-duration 10m --max-duration 30:00 --max-size 500M
```

```
DATE        CHANNEL                 TYPE            SIZE    LENGTH  NAME / TEXT                               LINK
2024-03-14  Music Archive           audio .flac    32.6M      4:05  Artist – Song                             https://t.me/music_archive/812
```

WORDS match captions and file or song names. The type, date, `--match`,
`--min-views`, duration and size options work as for clone (`--pattern` is clone only).
Results come newest first (`--sort` changes that), at most `--limit` (50),
taken from the newest matches of each channel. Each channel search reads
at most `--depth` (3000) messages, so rare matches deep in a big channel
need a higher `--depth` or a `--since`/`--until` range. Download one with
`tdl dl -u LINK`.

### Messages around a result

`--context N` shows the N messages before and after each result in its
channel, the result marked with `>`. Useful with tags, where the post
before or after the tagged one often holds the file or the explanation:

```bash
tdl channel find --tag live --context 2
```

```
── Music Archive · https://t.me/music_archive/812
   2024-03-14 20:01  text          Tonight's set:
 > 2024-03-14 20:02  audio .flac   Artist – Song  32.6M  4:05
   2024-03-14 20:03  photo         -
```

## Tags

```bash
tdl channel tags                                  # all your channels
tdl channel tags --in @music_archive --since 2024-01-01
tdl channel tags --only video --sort tag          # tags on videos, A to Z
```

```
TAG                              POSTS  CHANNELS  LAST USED
#live                              212         3  2024-03-14
#remix                              87         1  2024-02-27
```

Lists each hashtag with the number of posts using it, in how many channels
and when it was last used; most used first, or `--sort tag` (by name) or
`--sort newest`. The filters choose which posts count. It reads the newest
300 posts of each of your channels, or 3000 of each channel named with
`--in`; `--depth N` changes that and `--since` stops earlier.

## Clone

```bash
tdl channel clone --dry-run 1234567890   # preview, changes nothing
tdl channel clone 1234567890             # create the channel and copy
tdl channel clone --title "Backup" 1234567890   # different name
tdl channel clone @name                  # public channel by username
tdl channel clone https://t.me/c/1234567890/123  # any post link works
```

Clone takes only an ID, `@name` or link and never guesses from a name; use
search to find the ID. If a run stops, run the same command again to
continue; run it later to copy only new posts.

### Filters and order

By default clone copies every post, oldest first. Filters narrow that down;
combine as many as you like and check the result with `--dry-run`, which
lists the first posts it would copy.

```bash
# only video posts with a description
tdl channel clone --only video+text 1234567890

# only music and zip files
tdl channel clone --only "music, .zip" 1234567890

# only a thumbnail photo directly followed by a video with a description;
# both are copied together, everything else is skipped
tdl channel clone --pattern "photo, video+text" 1234567890

# 2024 posts mentioning "tutorial" with 1,000+ views, most viewed first
tdl channel clone --since 2024-01-01 --until 2024-12-31 \
  --match tutorial --min-views 1000 --sort views 1234567890
```

| Option | Keeps |
|---|---|
| `--only TYPES` | posts of any of these types |
| `--pattern TYPES` | runs of consecutive posts matching these types in this order |
| `--since DAY`, `--until DAY` | posts from/up to this day, `YYYY-MM-DD`, both included |
| `--match REGEX` | posts whose text matches, ignoring case |
| `--min-views N` | posts with at least N views |
| `--tag TAGS` | posts with any of these hashtags, e.g. `tutorial,howto` (case and `#` optional) |
| `--min-duration`, `--max-duration` | video and audio of this length: `90`, `1:30`, `1:02:03`, `1m30s` |
| `--min-size`, `--max-size` | files of this size: `500K`, `10M`, `1.5G` (1024 steps) |
| `--sort ORDER` | `oldest` (default), `newest`, `views`, `reactions`, `forwards`, `tag` |

Post types:

| Type | Matches |
|---|---|
| `photo` | compressed photos |
| `picture` | photos, and images sent as files (png, jpg, webp, heic, ...) |
| `video` | videos, also sent as files (mp4, mkv, mov, webm, ...) |
| `music` | songs and other audio files (mp3, flac, wav, ogg, m4a, ...) |
| `audio` | music and voice messages |
| `document` | pdf, docx, odt, txt, epub, xlsx, pptx, csv, ... |
| `archive` | zip, rar, 7z, tar, gz, iso, ... |
| `file` | files Telegram shows as a plain file, without a player |
| `.zip`, `.wav`, ... | files with this extension |
| `text`, `gif`, `voice`, `round`, `sticker`, `poll`, `other` | that kind of post |
| `album` | any album; `any` matches every post |

Plurals work too (`pictures`, `docs`, `songs`). Add `+text` for posts with a
caption or text, `-text` for posts without. Separate alternatives with `|`:
`--pattern "picture, video+text|music"` is a picture followed by a video with
a description or by a song. An album counts as one post: it matches `album`,
and a type when all its items match it.

With a duration or size limit, posts without a duration or a file are left
out, and an album fits when each of its files does.

`--sort tag` groups posts by hashtag, alphabetically, untagged posts last;
with `--tag` it uses the first matching tag. Without search words, find
hands `--tag` to Telegram's search, so tagged posts are found on its side.

`--only` and the date range pick posts first, `--pattern` then looks for its
runs among them, and `--match` and `--min-views` test the whole run.

Each set of options keeps its own progress, so a filtered clone and a full
clone of the same channel never mix. With `--sort oldest`, a later run copies
only new posts; with other orders, a later run copies what is still missing,
in that order, after what was copied before.

## License

Copyright (C) 2026 Alexander Butenschön

[AGPL-3.0](LICENSE), the same license as tdl, whose extension SDK this links.
Forks are welcome: take it, change it, publish your own version.

## Disclaimer and responsible use

This software is provided "as is", without warranty of any kind; you use it at
your own risk (see sections 15 and 16 of the license).

- Only copy channels whose content you have the right to copy. Posts are
  usually protected by the copyright of their authors, even when a channel is public.
- Channels with content protection are refused, and the tool does not try to get around it.
- Follow Telegram's Terms of Service. Copying very large channels sends many
  requests; Telegram may rate-limit or restrict accounts that send too many.

This project is not affiliated with, endorsed by or sponsored by Telegram or the
tdl project. "Telegram" is a trademark of its owner, used here only to describe compatibility.
