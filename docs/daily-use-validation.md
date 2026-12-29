# Daily-use validation record

Date: 2026-12-30. Local, uncommitted development changes; no push/publication.
This records executed checks, not completion of every goal in daily-use.md.

## Automated gates

Core, SDK, MPV, Navidrome, MPRIS and the new YTDLP module all passed:

```sh
GOWORK=off go test ./...
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
GOWORK=off go build ./...
git diff --check
```

New untracked source files were also checked for whitespace and Go formatting.
The IPC cancellation/deadline regression passed 50 race-enabled repetitions.
Python setup tests passed with a fake secret-tool, proving reference-only output,
private permissions and refusal to overwrite. Four development scripts parsed.
The Secret Service tests use a private D-Bus: create/read/update/delete,
locked/missing/conflicting items, and public IPC with no secret-read operation.
A helper connector verifies private initialization and explicit recovery after
unlock, including retention of a working old session on failed credential reload.
The real personal keyring was not modified or read by these tests.

The default sandbox rejects socket setsockopt and cannot run these socket tests;
the gates above were run with that restriction lifted. Early restricted attempts
failed and are not counted as successful runs.

## Real processes and authorized server

```sh
python3 contrib/development/navidrome-e2e.py --race --managed-player
python3 contrib/development/video-e2e.py --race --paper-output DP-1
python3 contrib/development/video-e2e.py --race --user-service \
  --persistent-queue --with-navidrome --stress-cycles 30
```

- Real Navidrome search, instance routing/reload/protection, duplicate/paged Queue,
  private relay to real mpv, Metadata/Artwork/Lyrics, volume/seek/transport,
  paused/stopped navigation, repeat/shuffle/history and natural advance passed.
- Artists/albums/playlists root listing, album children and collection playback
  passed. This does not establish a live populated playlist or distinct-account
  acceptance; fixture tests cover playlist duplicates and page expansion.
- Owned Navidrome child processes were SIGKILLed. Daemon and Queue survived;
  explicit reload reconnected and preserved entry IDs.
- Managed MPRIS on private D-Bus passed discovery/artwork/transport/position/volume,
  LoopStatus/Shuffle, explicit Player restart, Stop unpublish, Resume stays stopped,
  Start republishes and reconnect without replay.
- Actual installed yt-dlp extracted a locally served, generated silent video;
  Core relayed it to real mpv. Ordinary video close/reuse and controls passed.
  Actual Wayland mpvpaper 1.9 rendered the test surface with mpv 0.42.0; cleanup
  passed. Audio was null. No external YouTube media was fetched in these tests.
- A unique transient systemd user unit passed main-process SIGKILL/restart,
  safe owned stale-socket recovery and persistent Queue restoration stopped.
  Thirty mixed transport cycles passed, daemon FD count 22 -> 22.
- External-plugin real FLAC queue test and SIGKILL/SIGSTOP process-recovery tests
  passed under race with DFMPD_TEST_PLAYBACK_PLUGIN explicitly set. The historical
  test expectations were updated for paused/stopped navigation and unknown Stop
  outcomes; the tests assert actual loaded paths and process reaping.

Earlier E2E assertions inspected paused loading before it settled; the test now
waits for the observed paused state while rejecting any unintended playing state.
A separate Core regression prevents Loading+Idle from becoming stopped selection
navigation. Early failing runs are not treated as acceptance successes.

## Remaining acceptance and planned work

- Audible output, normal desktop login/relogin, personal keyring unlocking and
  human visual acceptance remain manual. No normal HOME config/service was installed.
- The live fixture is one authorized test account represented by multiple instances;
  distinct servers/accounts and real YouTube site behavior remain unverified.
- Cross-provider Metadata adoption, independent FLAC Chapters and the five-category
  wire migration are still planned. Current Metadata/Artwork/Lyrics APIs remain.
- Quickshell UI is a separate task; its implementation contract is documented.
- MA/HA need the real integration endpoint/decision. Music Presence has an MPRIS
  route, but Discord display/sharing was not enabled or verified.
- SDK sibling replaces remain until explicitly authorized publication. Windows/macOS
  native credential stores and platform process supervision are future work.
- Thirty cycles are a regression/stability check, not an hours/days soak test.

See development-setup.md, credentials.md, queue.md and quickshell-client.md for
setup and current contracts. The Foundation root PENDING.md holds only external
information/acceptance decisions; unimplemented work stays in TODO/daily-use.md.
