# Daily-use validation record

Date: 2026-12-30. Earlier changes checkpoint-committed; follow-up changes committed by feature; no push/publication.
This records executed checks, not completion of every goal in daily-use.md.

## Automated gates

The earlier six-module gate passed. The new FileMetadata module and Metadata extensions are validated in the follow-up below:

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
Private-bus tests do not access personal keyring data. A separate native opt-in follow-up below created/read/deleted only its own random test item.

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

- Human listening, normal desktop login/relogin, personal keyring unlocking and
  human visual acceptance remain manual; actual audio-backend output passed. No normal HOME config/service was installed.
- The live fixture is one authorized test account represented by multiple instances;
  distinct servers/accounts remain unverified. Real YouTube extraction/decoding passed in the follow-up.
- Supplemental exact-source Metadata adoption, independent FLAC Chapters and
  first-party five-category declarations are implemented in the follow-up. Legacy
  host configuration/public media APIs remain through explicit compatibility.
- Quickshell UI is a separate task; its implementation contract is documented.
- MA/HA are explicitly excluded from this implementation pass. Music Presence has an MPRIS
  route, but Discord display/sharing was not enabled or verified.
- SDK sibling replaces remain until explicitly authorized publication. Windows/macOS
  native credential stores and platform process supervision are future work.
- The initial 30 and follow-up 100 cycles are regression/stability checks, not hours/days soak tests.

See development-setup.md, credentials.md, queue.md and quickshell-client.md for
setup and current contracts. The Foundation root PENDING.md holds only external
information/acceptance decisions; unimplemented work stays in TODO/daily-use.md.

## Checkpoint and MA-excluded implementation pass

| Repository | Earlier checkpoint commit |
|---|---|
| Core | 1009082 |
| SDK | 8c50ab3 |
| MPV | 6aa6d1d |
| Navidrome | ff600ec |
| MPRIS | b8d6075 |
| YTDLP | d7e478f |

Each was authored by Codex, committed by the existing dot-1245 identity and signed.
No push. FileMetadata was initialized as a separate local repository afterwards;
its contents and the follow-up modifications are now committed by feature.

Additional executed checks:

- `navidrome-e2e.py --race --managed-player --file-metadata`: 12 Chapters from
  original Free Stuff EP FLAC via independent inspector; field provenance,
  generation-guarded chapter seek and refresh without playback reload passed.
- The same E2E with `--audio` passed actual audio output-backend activation at 5%.
  Initial failure was a test runtime isolation issue: audio service runtime must
  remain the real desktop's while IPC runtime is private. This was fixed and rerun.
  Human listening is not inferred from backend success.
- `youtube-e2e.py --race --url ...` passed actual YouTube extraction, private relay,
  real decoded mpv video, controls, duplicate Queue/Next and cleanup using the
  music-free public video Me at the zoo. Output was null; no protected music was
  fetched for this test. Extraction-only opt-in test passed separately.
- `DFMPD_TEST_OS_KEYRING=1 ... TestNativeSecretServiceRoundTrip` passed using a random
  test-only scope and fixed nonpersonal fixture value; item was deleted. No existing
  credential or test-account password was read from/written to the native store.
- Seven-project setup build, generated private configuration `dfmpd -check` and
  actual systemd-analyze user-unit verification passed with no normal service
  installation. Setup/installer offline tests passed without keyring/manager changes.
- Metadata-enabled mixed Queue stress 100 cycles passed (daemon FD 26 -> 26),
  including actual transient systemd SIGKILL/restart, safe socket recovery and
  persistent Queue restored stopped.
- Music Presence input is the existing MPRIS interface; private-bus consumer tests
  verify identity/desktop entry, typed metadata, no delivery URL and Stop unpublish.
  Its actual UI/vendor recognition and Discord status have not been exercised.

MA is excluded by the user's decision. Remaining manual acceptance is normal user
login/relogin, personal account setup, subjective audio/video and actual Discord
sharing; these are not silently marked complete. No hours/days soak claim is made.

Final follow-up gate: Core/SDK/MPV/Navidrome/MPRIS/YTDLP/FileMetadata passed
GOWORK=off test/race/vet/build. FileMetadata also passed tests/build in a temporary
SDK+FileMetadata copy with no Core directory and no daemon internal imports.
The final Navidrome and mpvpaper E2E passed with Metadata enabled. Source discovery
now filters information-only instances while connector.list retains all.

## Reproducible local implementation revisions

The sibling SDK replace remains intentional pending publication. Use the following
implementation revisions together; the Core revision is the code/test base before
this documentation-only commit. The MPV repository required no further changes.

| Repository | Implementation revision |
|---|---|
| Core | `028675fc3c37c66b5da2cecb48c15057dc344b12` |
| SDK | `9372533fa227b7c8efa9b539b368d9df97947bdf` |
| MPV | `6aa6d1d3ce10ae5967b44afc9bfa9c7dfcaa7260` |
| Navidrome | `77c4b96fd8f9adf81e90753337e38d439ad248a0` |
| MPRIS | `fc465403221eeef1bb3be5c39de8ec6a379bf9b9` |
| YTDLP | `202f026e1ae5b8330a502eb1ce58a3bce32fc4d2` |
| FileMetadata | `fb59944e27a6d71243d878019d47540d5df10160` |

Core's service preflight/installer, native-keyring test, Metadata/Chapters adoption
and YouTube E2E are separate commits. SDK lyric validation is separate from the
Metadata/resource contract. Shared Core source files were staged by hunk; the
service commit was exported from the index and passed tests/build without the
unstaged Metadata implementation. All implementation commits preserve signing,
Codex authorship and the existing committer identity. No history rewrite or push.

Commit-time validation reran GOWORK=off test/race/vet/build for all seven modules,
Python setup/installer tests, diff checks and a secret scan. Live audio/network
acceptance tests above were not repeated just to commit unchanged source.
