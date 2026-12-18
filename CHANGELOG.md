# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the project uses [Semantic Versioning](https://semver.org/).

## [1.0.0] - 2026-12-18

### Added

- `tdl channel search [WORDS...]`: finds channels by name among the channels
  you are in, and with `--global` also in Telegram's public directory. Ranked fuzzy matching (case, accents, emoji,
  word starts, small typos), with subscriber count and your role per result.
- `tdl channel find [WORDS...]`: searches messages and files across all your
  channels or the ones given with `--in`, with the clone filters (types, file
  extensions, dates, text, views) and `--sort`. Telegram filters on its
  side; results link to each message for `tdl dl -u`.
- `tdl channel clone SOURCE`: copies a channel into a new private channel with
  the same title, description and photo, all posts oldest first, without
  "Forwarded from" headers. Albums stay grouped. SOURCE is an ID, `@name` or
  any `t.me` link, including post links.
- Clone resumes after an interruption, and a later run copies only new posts.
- Clone filters: `--only` post types, `--pattern` for runs of consecutive
  posts (such as a thumbnail photo followed by a video with a description),
  `--since`/`--until`, `--match` and `--min-views`.
- `--depth N` caps how many messages find and tags read per channel.
- `tdl channel tags` lists the hashtags used in your channels with counts
  and last use.
- `find --context N` shows the messages before and after each result.
- `--tag` keeps posts with any of the given hashtags, and `--sort tag`
  groups them by tag, for clone and find.
- `--min-duration`/`--max-duration` and `--min-size`/`--max-size` for clone
  and find; find shows each result's size and length.
- Post types by content as well as by Telegram's kind: `music`, `audio`,
  `picture`, `video`, `document`, `archive`, any file extension such as
  `.zip` or `.flac`, and alternatives with `|`.
- `--sort` copies oldest first (default), newest first, or by views,
  reactions or forwards.
- `--dry-run` to preview a clone, listing the first posts it would copy, and
  `--title` to name the new channel.

[1.0.0]: https://github.com/alb09/tdl-channel/releases/tag/v1.0.0
