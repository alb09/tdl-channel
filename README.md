# tdl channel

Two commands for Telegram channels, built on your existing tdl login:

- `tdl channel search` finds a channel by name, among your chats and
  Telegram's public directory, and shows its ID.
- `tdl channel clone` copies a channel into a new private channel you own:
  same title, description and photo, all posts oldest first, without
  "Forwarded from" headers.

## Install

Requires [tdl](https://github.com/iyear/tdl) with a working login (`tdl login`).

```bash
tdl extension install alb09/tdl-channel
tdl extension upgrade channel   # later, to update
```

## Search

```bash
tdl channel search family photos   # best match first
tdl channel search                 # all channels you are in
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
follow the channel; `public` means a public channel you have not joined.

Other ways to get an ID:

- Telegram Desktop: Settings → Advanced → Experimental settings →
  "Show Peer IDs in Profile", then open the channel's profile.
- Post link: in `https://t.me/c/1234567890/123` the ID is `1234567890`.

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
