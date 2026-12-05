# chit

Self-hosted notes and shared checklists for the desktop, phone, and web.

![chit on a phone: the board, a shared list with someone editing it, and dark mode](docs/store/readme-phones.png)

![chit on the desktop: the board with a list open in the side pane](docs/store/readme-desktop.png)

chit is a notes app for a household. A single Go server holds the accounts and the sync
log. Every device keeps its own copy and works offline, then catches up over a server-sent
event stream. The app is Flutter, built for Linux, Android and the web (the server serves
the web build at its root). The terminal has the `chit` CLI, with a full-screen interface
that draws pictures in Kitty, and `chitd`, a small daemon built for
[lastshell](https://github.com/slastra/lastshell). A Firefox extension saves what you
right-click.

**Status:** in daily use. The server, the CLI and its terminal interface, `chitd`, the
Firefox extension, and the app on Linux, Android and the web work end to end: notes,
lists, labels, reminders, sharing, attachments, search and a live change feed. A Wear OS
app is not built.

## Features

- Text notes and checklists, with colors, pins, labels, archive and trash
- Attachments up to 250 MB, with image thumbnails, visible only to people on the note
- Drawings with a pen, marker and highlighter, an eraser and lasso select, that stay
  editable after saving; any photo can be marked up the same way
- Link previews: a linked page's picture and title, and YouTube thumbnails
- Home-screen shortcuts on Android (new note, list, drawing, voice memo) and notes pinned
  to the home screen; the same four in the installed web app
- Search across every note you can see: by its words, with endings folded and half-typed
  words understood, and (when the server has an embedding model) by what it is about.
  Offline, each device searches its own copy and says so
- With an OpenRouter key, the server reads photos, drawings and videos (the words in them,
  what they show, what is said) so search finds them too, and suggests a label for each
  new note. Label suggestions can be turned off, for the server or for each person
- Sensitive notes: lock a note and nothing in it is sent to any model. A scanner on the
  server locks notes that hold passwords, keys or card numbers by itself
- Sharing per note with other accounts on the server, as editor or viewer
- Offline-first: every device keeps a replica and merges by field
- Reminders scheduled on each device, with no push service in the middle
- Material 3 Expressive throughout: the board, a detail pane on wide windows, a media
  player, and the desktop's own colors when a theme file says so
- A terminal interface, `chit tui`, with pictures, drawings and video posters drawn inline
  in Kitty
- A Firefox extension: right-click a selection, an image, a video or the page to save it
- Invite-only accounts, managed from PocketBase's admin UI

## Install

### Requirements

- Go 1.27 or newer

```sh
go install github.com/slastra/chit/cmd/chit-server@latest   # the server
go install github.com/slastra/chit/cmd/chit@latest          # the CLI
```

## Usage

### Server

```sh
chit-server serve --http=127.0.0.1:8090 --dir=./pb_data
chit-server version
```

On first start, PocketBase prints a link for creating the first superuser. Accounts are
invite-only: add them from the admin UI at `/_/`.

### CLI

```sh
chit login https://chit.example.com      # asks for email and password
chit new Groceries --list milk eggs      # a checklist
chit new "Wifi" "the code is on the router"
chit add groceries coffee
chit check groceries milk                # --undo to uncheck
chit show groceries
chit ls                                  # --archived, --trashed, --sensitive
chit search vet bill                     # every word, anywhere on a note; --trashed
chit labels                              # yours, with how many notes each (rename, rm)
chit label groceries errands             # file a note under a label (--new makes it)
chit unlabel groceries errands
chit ls --label errands
chit suggestions                         # labels the server suggests for new notes
chit suggestions accept groceries        # --as LABEL for another; dismiss to turn it down
chit suggestions off                     # stop asking about your notes (on to start again)
chit sensitive wifi                      # mark sensitive (--off, --clear)
chit pin groceries
chit people
chit share groceries angelica            # --viewer for read-only
chit attach groceries receipt.jpg        # files up to 250 MB
chit get groceries receipt               # download (-o PATH, --thumb 320x320)
chit detach groceries receipt
chit remind groceries 17:30              # 10m, 2h, "tomorrow 9:00"; --clear
chit status                              # session, what the server's search covers, chitd
chit tui                                 # browse, search and edit in the terminal (? for keys)
chit watch                               # live changes, Ctrl-C to stop
```

Notes, items and people are found by name: an exact match first, then a prefix, then a
substring. When several match, chit lists them with their ids. Every command takes
`--json`. Piped input works too: `printf 'socks\nshirts\n' | chit add packing`.

### The terminal interface

![chit tui in Kitty: the board with a trip note open, its photo drawn inline](docs/store/tui-board.png)

`chit tui` shows your notes beside the open one, with shelves and labels as tabs along the
top. `/` searches as you type: this device's matches come at once, and the server's join
when you pause, including notes found only by what they are about.

![Searching "pet doctor" finds the vet note by its meaning, with the dog's photo](docs/store/tui-search.png)

- `e` opens a note in `$VISUAL`, `$EDITOR` or `nvim`, a list as `- [ ]` lines. Only what
  changed is saved, and an edit made while someone else edits the same note merges with
  theirs.
- `space` checks an item, `a` adds items, and `p`, `A`, `d`, `L`, `r` and `s` pin,
  archive, trash, label, remind and lock. `?` lists every key.
- It goes through chitd when that runs, so it works offline and updates live.
- In Kitty, pictures, drawings and video posters are drawn inline, and notes with pictures
  show a thumbnail in the list. Links are clickable.
- Colors come from the terminal's palette, and the accent from the desktop theme file
  below. Icons come from a Nerd Font when Kitty's font is one (`CHIT_ICONS=nerd` or
  `plain` to choose).

### The app

The Flutter app lives in `app/`. Sign in with the server's address and an account.

```sh
cd app
flutter run -d linux                     # or an Android device, or chrome
app/tool/install-linux.sh                # build and install for this user (from the repo root)
flutter build apk --release --target-platform android-arm64
```

On Android it also shows reminders as alarms (with Done and Snooze), takes text, links and
files shared to it, and checks for other people's edits every 15 minutes while closed.

### Firefox

The extension in `extension/firefox` adds "Save to chit" to the right-click menu for selected
text, an image, a video, or the page itself. Each makes a note with the page's title and
address; a picture or video comes along as an attachment (a streamed video, which can't be
downloaded, is saved by its address). It hands what you clicked to chit on the same computer
through Firefox's native messaging, so it saves through chitd when that runs (offline too)
and Firefox never holds a login.

```sh
chit firefox install                     # once: let Firefox reach chit, then restart Firefox
extension/sign.sh                        # sign it (unlisted) and install the .xpi it makes
```

### chitd

`chitd` keeps a local replica, works offline, and serves lastshell and the CLI over a unix
socket; the CLI uses it automatically when it is running. It also shows reminder toasts
and toasts for other people's edits on shared notes. Setup, the socket protocol and the
capture grammar are in [docs/chitd.md](docs/chitd.md).

## Configuration

`chit login` saves the server, a session token and a device id to
`~/.config/chit/config.json` (mode 600). `CHIT_SERVER` overrides the saved server. The
token refreshes itself when it is within three days of expiring. `"activity_toasts": false`
turns off chitd's toasts for other people's edits.

### Search and AI (optional)

Keyword search over note text runs locally on the server with no external keys. Setting an
OpenRouter API key enables search by meaning, image/drawing OCR and captions,
video/audio transcription, and label suggestions for new notes.

Label suggestions can be turned off in three places: leave the key out (nothing above
runs), set `CHIT_SUGGEST_LABELS=off` (search by meaning stays on, no label is ever
suggested), or each person can turn their own off in the app's settings or with
`chit suggestions off`. A suggestion is
only ever offered. The server never labels a note for anyone.

> **Privacy note:** when an OpenRouter key is configured, non-sensitive note text,
> photos, drawings and recordings are sent to OpenRouter (with `data_collection: deny`) to
> extract searchable text and vectors. Notes marked **Sensitive** (manually, or
> automatically by the local secret scanner) stay on the server and are never sent out.

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `OPENROUTER_API_KEY` (or `CHIT_OPENROUTER_KEY`) | *(empty, off)* | Enables embeddings and media reading |
| `CHIT_EXTRACT_MODEL` | `google/gemini-2.5-flash-lite` | Vision/audio extraction model |
| `CHIT_EMBED_MODEL` | `openai/text-embedding-3-small` | 1,536-dim embedding model for search |
| `CHIT_AI_DAILY_USD` | `0.50` | Daily spend cap (backfills pause at 80%) |
| `CHIT_AI_MONTHLY_USD` | `5.00` | Monthly spend cap |
| `CHIT_AI_SEARCH_RESERVE_USD` | `0.05` | Daily reserve kept for live search queries |
| `CHIT_SUGGEST_LABELS` | *(on with a key)* | `off` turns label suggestions off for everyone on the server |

### Desktop theme

The app's desktop build reads an optional `~/.config/chit/theme.json` and
recolors live when it changes. Every field is optional; Material's tones come
from `accent`, and the rest is laid over them exactly:

```json
{"brightness": "dark", "accent": "#bebeda", "background": "#000000",
 "foreground": "#cdcdcd", "surface": "#080808", "container": "#121212",
 "outline": "#292929", "error": "#e08398", "font": "Martian Grotesk", "radius": 8}
```

Without it the app uses the platform's colors (Material You on Android) or its
own. Note colors stay the same ten hues everywhere, since notes are shared.

### Icon and mark

The mark's masters are `app/assets/brand/chit-{full,icon,tiny}.svg`: one
drawing in three cuts (full face from 64px, the icon cut from 32px, eye dots
and smile below that), its face cut out of the body. `app/tool/brand.py`
regenerates everything else from them:

- The app icon, full color: a caramel swirl with a face on a dark chocolate
  tile. It covers Android's adaptive icon and the older bitmaps, the web
  favicon and PWA icons, the Linux icon, and the Play listing's 512px icon
  (`docs/store/play-icon-512.png`).
- Android's monochrome layer, the master in one color, which Android 13+
  tints from the wallpaper when themed icons are on.
- The in-app mark's full-color cuts, `chit-{cut}-color.svg`: the app icon's
  swirl without its tile.

On Linux, `app/tool/install-linux.sh` builds the app and installs it for the
current user with a launcher entry and the icon.

## How it works

The server embeds [PocketBase](https://pocketbase.io) for accounts, the admin UI, files
and backups. Notes, checklist items and sharing are PocketBase collections, but clients
never write them directly. Each change is an op stamped with a hybrid logical clock. The
server applies it if it wins, numbers it, and streams it to every device that can see the
note. The full contract is in [docs/design.md](docs/design.md).

## Development

```sh
go test ./...
go run ./cmd/chit-server serve
```

## Deploying

The `Dockerfile` builds a static binary and the web app (served from `/srv/web`, or
`CHIT_WEB`), and stores data in the `/pb_data` volume. Mount a persistent volume there and
expose port 8090 behind your proxy.

## License

MIT © 2026 Shaun Lastra. See [LICENSE](LICENSE).
