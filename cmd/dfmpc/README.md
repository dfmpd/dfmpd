<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# dfmpc

> 文書再編中: 初期マイルストーンの記述と後続の追記を含む。現行手順はWebsiteのガイド、詳細契約は本書の参照先を確認する。旧説明との確認済み差分はWebsiteの文書監査へ記録している。

Independent CLI for the existing DFMPD Unix socket. It never starts or manages
the daemon. Run `go run ./cmd/dfmpd` in another terminal first.

From the repository root:

```sh
go run ./cmd/dfmpc info
go run ./cmd/dfmpc queue add "./first song.flac"
go run ./cmd/dfmpc queue add "./second song.flac"
go run ./cmd/dfmpc queue list --offset 0 --limit 20
go run ./cmd/dfmpc queue play
go run ./cmd/dfmpc queue play 1
go run ./cmd/dfmpc next
go run ./cmd/dfmpc previous
go run ./cmd/dfmpc pause
go run ./cmd/dfmpc resume
go run ./cmd/dfmpc seek 10
go run ./cmd/dfmpc status
go run ./cmd/dfmpc stop
go run ./cmd/dfmpc queue remove 2
```

Use the entry IDs returned by add/list. Relative paths are converted to absolute
paths in the CLI; queue add does not validate file availability until playback.
Repeated adds are independent queue entries. Next/previous play while Playing,
load paused when the backend supports it, and only change selection while Stopped.
Stop preserves selection, and `queue play ID` restarts it.
`queue play` without an ID restarts from the first queue entry, even when another
entry is selected. Natural EOF advances through the queue using the configured
repeat/shuffle modes; the CLI does not clear or rebuild the queue. `queue` without
a subcommand is a shortcut for `queue list`. An empty queue gets an actionable
message and a nonzero exit status; destructive targets are never guessed.
Optional queue persistence is configured in daemon settings.

`play FILE` invokes the existing M2 direct playback API and clears selection on
success, while retaining the queue. Removing the current entry preserves playback
independently of the queue.
Only uncertain attempted entries remain protected from removal.

Default socket: `$XDG_RUNTIME_DIR/dfmpd/control.sock`.
Global options precede the command:

```sh
go run ./cmd/dfmpc --socket /path/to/control.sock --json queue list
```

Default output is formatted for people: search/Source/Queue/Player listings use
tables; details and setup/credential outcomes use labeled fields; accepted control
requests get a short acknowledgement. `watch` prints readable timestamped state
summaries. Japanese/English presentation follows the locale or `--lang`.

Use the explicit global `--json` option for scripts, including pipes: output is
compact JSON with unchanged protocol keys/values, and `--json watch` remains
newline-delimited JSON snapshots. No TTY detection changes the output mode.
`artwork save` writes the image file, reports its path in human mode and retains
its existing silent stdout in JSON mode. Errors go to stderr and produce a
nonzero exit status. Human output is not a stable parsing interface.

Each basic control invocation makes one connection and
request, with a fifteen-second total timeout and no automatic retry.
A timeout or lost response does not prove the operation was not executed.
Check queue outcome/selection and playback status before issuing another command.
For pagination, follow `next_offset`; the actual page may be smaller than the
requested limit to respect the message-size limit.

See [daemon protocol documentation](../dfmpd/README.md) for wire methods,
limits and uncertainty semantics.

## Navidrome and Player API

Configured connector instances expose search and current information:

```sh
go run ./cmd/dfmpc sources
go run ./cmd/dfmpc search home "title" --offset 0 --limit 20
go run ./cmd/dfmpc queue add home ITEM_ID
go run ./cmd/dfmpc queue play ENTRY_ID
go run ./cmd/dfmpc state
go run ./cmd/dfmpc volume 35
go run ./cmd/dfmpc metadata
go run ./cmd/dfmpc lyrics
go run ./cmd/dfmpc artwork save /tmp/new-cover.png
go run ./cmd/dfmpc watch
```

`browse INSTANCE` is the paged track list. `metadata/artwork/lyrics INSTANCE ITEM`
queries another track directly. Lyrics chunks are assembled by the CLI; artwork
save creates a new 0600 file and never overwrites one. `play` with no file starts
or resumes the selected item; `toggle` is atomic PlayPause. `status` retains its
legacy observed-backend output; `state` adds current item, metadata, generation
and capabilities. Watch uses a dedicated connection until canceled.

See [Player API](../../docs/player-api.md) and [configuration](../../docs/configuration.md).

Runtime accounts: `dfmpc reload` activates connector changes from existing startup
configuration; `dfmpc use personal` selects the default Source. Then
`dfmpc search "title"` or `dfmpc browse` may omit the instance. Explicit instance
arguments still work. This selection is daemon-wide, transient, and leaves
current playback and queued identities unchanged. See docs/configuration.md.

`dfmpc doctor` inspects an already-running daemon and prints service/log advice on
failure. It never starts or restarts anything. `status`/`state` use human output;
`--json` keeps machine-readable results. Stop preserves the selected item but
Resume cannot start it; use Play to restart from the beginning.

## Core-managed Player processes

`dfmpc players` lists configured independent Player process states. The daemon
launches these clients through `players` configuration; the CLI never starts
or manages the daemon. `running` confirms process creation, not successful
desktop publication. See `docs/configuration.md` for registration and lifecycle.

Daily-use additions: `albums|artists|playlists`, `play album|playlist INSTANCE ID`,
`play URL`, `play-url INSTANCE URL`, queue `add-many|move|clear|album|playlist`,
`repeat off|track|queue`, `shuffle on|off`, `player restart INSTANCE` and
`credential status|delete INSTANCE REF` / `credential set INSTANCE REF --stdin`.
`--lang ja|en` changes human presentation; `--json` remains locale independent.
See docs/development-setup.md, docs/queue.md, docs/credentials.md and
[Quickshell contract](../../docs/quickshell-client.md).

`chapters [INSTANCE ITEM] [--refresh]`, `chapter N` (one-based), and
`metadata [INSTANCE ITEM] --refresh` use the bounded adopted-information API.
Chapter selection uses boot/generation guards and does not reload media.

Account registration: `dfmpc setup` (wizard) or `dfmpc setup add library --id home
--set server=https://music.example.invalid --set username=alice --default` (public
inline inputs with hidden password prompt). Automation uses `--secret-stdin` and
`--json`; no password argv or manual config editing is needed. See
[account setup and recovery](../../docs/setup-flow.md).


## Human output and automation

```sh
dfmpc search home 'track title'          # title/artist/album, Source and stable IDs
dfmpc queue list                        # entry ID and Media Identity; no extra lookups
dfmpc setup status                      # labeled configuration and instance details
dfmpc watch                             # human state summaries
dfmpc --json search home 'track title'   # stable machine output
dfmpc --json watch                       # JSON snapshot per line
```

Displayed item/entry IDs remain unchanged and usable in later commands. Source
page output includes `Next page: --offset N` when more results are available.
Queue output keeps selected/attempted entries and unknown operation outcomes;
setup output distinguishes saved, applied and cleanup/recovery states. Formatting
does not issue metadata requests, restart services or resend successful actions.
Lyrics are grouped by layer/language with available timestamps; `--json lyrics`
retains complete karaoke cues/agents/offsets for clients. Provider text is escaped
for terminal control characters in human output without altering JSON values.


## Command help and intentional defaults

```sh
dfmpc queue                         # list entries
dfmpc queue play                    # restart from the first entry
dfmpc queue play 8                  # explicitly start entry 8
dfmpc queue --help
dfmpc queue play --help
dfmpc setup add --help
dfmpc help queue play
dfmpc --lang ja search --help
```

Subcommand help (`--help`, `-h`) and `help COMMAND [SUBCOMMAND]` are available
without a runtime directory, daemon, credentials or network. Help is text even
with `--json`. Bare `dfmpc`, `dfmpc credential` and `dfmpc player` show guidance;
bare `dfmpc setup` retains the wizard, and bare `dfmpc play` retains start/resume.
Do not confuse `play` (selected item) with `queue play` (restart the queue).

Implicit queue playback reads only the first entry, then submits one play request
with that queue revision. If another client edits the queue in between, the
original revision-conflict error is returned. No entry is reselected and no
mutation is retried, including after cancellation or transport failure. Existing
ID-based commands and JSON reply shapes are unchanged. Removal, credential
changes and other ambiguous/destructive targets still require explicit IDs.
