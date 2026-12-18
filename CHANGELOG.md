# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the project uses [Semantic Versioning](https://semver.org/).

## [0.1.0] - 2026-12-18

### Added

- `tdl channel search [WORDS...]`: finds channels by name among your chats and
  Telegram's public directory. Ranked fuzzy matching (case, accents, emoji,
  word starts, small typos), with subscriber count and your role per result.
- `tdl channel clone SOURCE`: copies a channel into a new private channel with
  the same title, description and photo, all posts oldest first, without
  "Forwarded from" headers. Albums stay grouped. SOURCE is an ID, `@name` or
  any `t.me` link, including post links.
- Clone resumes after an interruption, and a later run copies only new posts.
- `--dry-run` to preview a clone and `--title` to name the new channel.

[0.1.0]: https://github.com/alb09/tdl-channel/releases/tag/v0.1.0
