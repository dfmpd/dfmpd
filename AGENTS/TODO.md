# DFMPD — Development Plan

> **Dot's Freakin Modular Player Daemon**  
> Everything is a plugin. Except the daemon. The daemon is eternal.
>
> Please don't mention MPD anymore. PLEASE.

**Status:** Linux Navidrome-client path implemented: composite Source/Metadata/Artwork/Lyrics, CLI, observed state/events, HTTP mpv/volume, independent MPRIS; remaining capabilities are tracked below\
**Last updated:** 2026-12-26\
**Implementation language:** Go  
**Historical repository starting point:** `LICENSE`, `README.md`, `go.mod`

## 0. Purpose and non-goals

DFMPD is a **FLOSS, extensible music playback system**, consisting of a small daemon and interchangeable components. A user chooses the music source, playback engine, lyrics provider, frontend, configuration syntax, and eventually other facilities independently.

DFMPD is **not an MPD client, MPD-compatible server, or MPD protocol reimplementation**. Its similarity in naming does not imply protocol compatibility. It may integrate with other software through explicit adapters, without adopting their architecture.

The short-term aim is to play one local audio file through an mpv backend, control it from a CLI, and prove that the chosen boundaries allow another implementation to be substituted. **Do not make the entire plugin runtime a prerequisite for the first audible result.**

## 1. Architectural principles

1. **Minimal, durable core.** The daemon owns system state, playback queue, command routing, events, plugin registration, and eventually process lifecycle. It must not contain provider-specific networking, audio decoding, UI, or configuration-parser code.
2. **Everything else is replaceable.** Plugin categories define capabilities, not a mandatory bundled implementation.
3. **Modularity is behavioral, not merely a directory layout.** The eventual target is independently distributable and executable plugins. The first implementation may use Go interfaces while preserving future process boundaries.
4. **Multiple simultaneous frontends.** CLI, TUI, GUI, MPRIS and remote device clients must observe/control a coherent shared state rather than each owning a divergent playback session.
5. **Portable media identity.** A queued item has a stable identity; it does not store a potentially expiring stream URL as its canonical identity.
6. **Explicit error states and capabilities.** Unavailable sources, unsupported operations, and crashed plugins are surfaced rather than silently emulated or treated as daemon failure.
7. **Small first, extensible later.** Avoid speculative frameworks, premature SDK stability promises, and mandatory heavy desktop services.

## 2. Conceptual components

```text
                    +------------------------+
                    |      Players / UIs     |
                    | CLI / TUI / GUI / MPRIS|
                    | iPod / DeskThing       |
                    +-----------+------------+
                                |
                         Client IPC/API
                                |
                  +-------------v-------------+
                  |         dfmpd core         |
                  | queue / state / commands  |
                  | events / plugin registry  |
                  +--+-----------+----------+-+
                     |           |          |
                Source API  Playback API  Lyrics API
                     |           |          |
          Local / Navidrome  mpv      Navidrome / LRCLIB
                / YouTube

       ConfigLang (e.g. TOML) supplies a validated core config.
       Plugin process management will surround the adapters later.
```

### 2.1 Plugin categories

| Category | Examples | Contract/responsibility |
|---|---|---|
| **Source** | Local, Navidrome/OpenSubsonic, YouTube | Discover/search/list media, identify items, and resolve an item to playable media details. |
| **Playback** | mpv initially; other engines later | Start/load/play/pause/seek/stop and report playback state; own decoder/output interaction. |
| **Metadata** | Navidrome, future MusicBrainz | Return provider observations and matching candidates separately from adoption policy. |
| **Artwork** | Navidrome, future Cover Art Archive | Enumerate and transfer subject-specific image representations without exposing authenticated URLs. |
| **Lyrics** | Navidrome, LRCLIB | Resolve plain or synchronized lyrics for a media identity and metadata. |
| **Player** (frontend/client) | CLI, TUI, GUI-Go, MPRIS | Translate user/external actions into core commands; subscribe to state/events. **Player** is DFMPD's chosen category label, *not* the audio decoding engine. |
| **ConfigLang** | TOML initially; others possible | Parse configuration syntax into a canonical, schema-validated configuration model. |

Categories are separate from installed implementations. Sources and lyrics providers may be active simultaneously, with priorities/fallbacks determined by policy. Several Players may connect concurrently. Initially only one output playback session is required; multi-zone/multi-output is **not yet designed**.

The YouTube Source is a proposed future plugin, not an MVP dependency; any actual integration needs to respect the service's terms and applicable rights.

### 2.2 Core responsibilities

- Own authoritative queue and playback-session state; serialize conflicting state mutations.
- Accept and route client commands; emit state-change/event notifications.
- Select plugin implementations and handle capabilities/errors.
- Later: discover, launch, supervise, restart and shut down external plugins safely.
- Maintain a stable, documented core-facing data model, without binding the core to a particular audio engine or source API.

**Not core responsibilities:** extracting metadata from every provider, networking to Navidrome, decoding FLAC/MP3, drawing UI, parsing arbitrary config syntaxes, fetching lyrics.

## 3. Media identity, resolution and delivery

This is an important previously agreed distinction:

- **Media Identity:** stable queue key identifying *which item* the user requested, including a source/plugin namespace and opaque item identifier. The core must not interpret a provider's opaque ID.
- **Media Descriptor:** transient, source-resolved information usable for playback (URI or access method, metadata, expiry hints, required headers/authorization where supported, and delivery capabilities).
- **Resolve:** the Source turns an Identity into a Descriptor **just before playback**. Design for initial resolution, possible prefetch, and refreshing expired descriptors.
- **Delivery:** control IPC, descriptor exchange, and transfer/streaming of media bytes are separate concerns. Passing a direct local path or accessible URL is an initial implementation choice, **not** a universal assumption.

```text
Queue: [MediaIdentity, MediaIdentity, ...]
                   |
                   v
          Source.resolve(identity)
                   |
             MediaDescriptor
                   |
                   v
          Playback.load(descriptor)
                   |
               audio output
```

**Open questions:** descriptor schema/version; direct URL versus proxied bytes versus file descriptor/stream transfer; credentials and secret handling; URL expiry and retry rules; Source/Playback capability negotiation; whether prefetch belongs to the core or a policy layer. Do not standardize the external wire schema before a second real plugin exercises it.

## 4. Playback: mpv first

The first Playback implementation controls **a separate mpv process**, rather than reimplementing audio codecs.

- Launch mpv from Go (`os/exec`) with an IPC socket (`--input-ipc-server`).
- Send/receive **mpv JSON IPC** messages over a Unix-domain socket.
- Implement lifecycle: start, readiness check, load, play/pause/resume, seek, stop, status, and clean shutdown.
- Capture relevant events/properties to maintain state; avoid treating successful command delivery as proof playback succeeded.
- Ensure stale socket cleanup, process-exit handling, timeouts/cancellation and no accidental orphan mpv instances.
- Use a private path under `$XDG_RUNTIME_DIR` where available (rather than a shared fixed `/tmp` socket) and correct permissions.
- Let mpv perform decoding: MP3 and FLAC can be test media, **not different playback backends**.

The initial test may pass an explicit local file path straight to mpv. This is a test seam; later it should arrive via `Source: Local` resolution. Avoid making `Playback` import `Source: Local`.

## 5. Clients and integrations

Provide separate executables by role rather than combining daemon and client
roles as subcommands of one executable:

- **Daemon (`dfmpd`):** owns Core, playback state, the queue and the DFMPD IPC server. Run in the foreground; do not implement self-daemonization. Future lifecycle management is intended to use a systemd user service.
- **CLI (`dfmpc`):** an independent client for playback commands, status and queue operations over DFMPD IPC. It does not start or manage the daemon.
- **TUI (`dfmpc-tui`):** a future independent client using the same daemon IPC; UI details remain deferred.
- **GUI-Go:** a proposed independent Go-based graphical client; UI toolkit **not decided**. Do not assume Qt/QML, LVGL, or any specific renderer is an agreed dependency.
- **MPRIS:** an external bridge/client (`dfmpd-mpris`) translating the shared state and operations to the Linux MPRIS D-Bus interface. It is **not a Playback engine**.
- **KDE Connect:** a potential transport/integration for Linux PC, Pixel, and the DIY iPod/DeskThing simultaneously; the standard KDE Connect Linux daemon is a first candidate. This is **a related device project**, not a hard dependency of DFMPD Core.

### iPod and DeskThing relationship

Two envisioned devices may use the same DFMPD concepts and client UI components, with different hardware, display profiles and source/playback selections:

- **DIY iPod:** offline/local playback first; compact screen, Click Wheel-like physical input, wired audio and possibly Bluetooth; Raspberry Pi Zero 2 W is a candidate, **not purchased/locked**.
- **DeskThing / Car Thing-like controller:** primarily remote monitoring/control of a Linux PC; KDE Connect being evaluated for music/notifications and other integrations.
- **Pico 2 H:** already on hand; candidate USB HID/serial input bridge for a reverse-engineered iPod Click Wheel. The Click Wheel, FPC breakout and final Pi platform remain unpurchased/unselected.
- **Shared UI/core:** desirable, but don't force DFMPD's server architecture to depend on either device's UI toolkit.

The devices can be built incrementally, independently of DFMPD plugin-process completion.

## 6. IPC and plugin lifecycle

### 6.1 Near-term implementation

Use idiomatic **Go interfaces inside one process** to keep source/playback boundaries clear. M2 provides a Unix-domain socket server for DFMPD control IPC; M3 adds the independent `dfmpc` client. The implemented client protocol is a restricted JSON-RPC 2.0 profile with newline-delimited JSON; batches are rejected without execution. Keep protocol scope and versioning explicit when implemented. Client IPC remains separate from mpv JSON IPC and the future external-plugin protocol.

### 6.2 Long-term implementation

Plugins should eventually be standalone processes distributed and updated separately from the daemon. Possible architecture:

```text
dfmpd
  |- exec source-local / source-navidrome
  |- exec playback-mpv
  |- exec lyrics-lrclib
  `- external clients via control IPC
```

Requirements before stabilizing an external plugin API:

- Plugin discovery, manifest/identity/version, registration/handshake.
- Capability negotiation and compatibility/version policy.
- Calls, events, cancellation and timeouts, including plugin health checks.
- Crash reporting/restarts with bounded backoff; state reconciliation.
- Plugin-specific configuration and secret handling.
- Authorization/trust/security boundaries for locally installed binaries.
- Separate lifecycle/transport contracts for **internal plugins**, **external plugins**, and **frontends** where appropriate.

A future **`dfmpd-plugin`** manager/CLI is envisioned for installing, inspecting, enabling or disabling plugins. Command syntax and packaging format remain undecided.

**Do not confuse** the mpv JSON IPC connection (daemon -> mpv) with the DFMPD client/plugin IPC contract. They are distinct protocols.

## 7. Configuration

### 7.1 Agreed direction (initial implementation available)

- Use fixed TOML for `$XDG_CONFIG_HOME/dfmpd/boot.toml`; when XDG_CONFIG_HOME is unset/empty, use `$HOME/.config/dfmpd/boot.toml`.
- The daemon parses only bootstrap TOML. ConfigLang parses the remaining configuration into a canonical model validated by the daemon. This is the explicit bootstrap exception to section 1's parser separation.
- Bootstrap directly identifies the ConfigLang executable/arguments and the plugin-registration and daemon-configuration files. ConfigLang startup must not depend on registration that requires that same parser to read.
- The first official ConfigLang will support TOML. The other configuration files are not TOML-fixed: bootstrap explicitly pairs them with a parser; do not infer the parser from extensions. Initially use one ConfigLang for both files.
- Keep bootstrap, plugin registration and daemon settings as separate responsibilities/files. Reference optional per-instance configuration explicitly. Composite instances need not duplicate settings under category-specific directories; do not require empty placeholder directories.
- Executable binaries are separate from configuration. Registration references explicit paths; no mandatory managed binary directory, automatic discovery or installation is introduced initially.
- Apply CLI overrides only to explicitly specified fields after loading configuration; bootstrap-selection arguments apply before loading. Unspecified fields retain configuration values.

### 7.2 Implementation, configured instance and runtime session

These are distinct concepts:

| Entity | Owns | Example |
|---|---|---|
| Implementation definition | Executable path, expected kind and implementation identity | `mpv` |
| Configured instance | Stable instance ID, implementation reference, arguments and plugin-specific settings | `speakers`, `headphones` |
| Runtime session | Process, private communication channel and runtime state of an activated instance | This startup of `headphones` |

Share the executable definition across instances. Initially keep arguments only
on instances, avoiding implementation/instance argument merging and inheritance.
Selecting another instance selects its own executable reference, arguments and
settings; it must not inherit the previous instance's arguments. Explicit argument
overrides replace the selected instance's complete array, with an explicit way
to clear it. Changing an instance's executable temporarily is distinct from
selecting a different instance. Implemented flags are documented in docs/configuration.md.

Registering an instance does not start it. Initially select one Playback instance
at daemon startup and keep it for the session. No runtime switching, simultaneous
Playback outputs, preset inheritance or process multiplexing is included. Future
activation uses one process per instance, fitting the existing isolated proxy and
bounded supervision. Activated connector instances now run concurrently with
source/metadata/artwork/lyrics sharing each instance session; instance processes remain separate.

Source Media Identity's `SourceID` identifies the configured Source instance,
not the shared binary. Treat it as stable: renaming/reusing it for another server
can change queued identities' meaning. A future display label must be separate.
The SDK capability `name` identifies the implementation, not the instance.
The daemon owns instance-to-session mapping and validates kind/capabilities at
startup; do not require SDK instance IDs solely to distinguish private channels.

Target example (field spellings/schema are illustrative, not frozen):

```toml
# Plugin registration file, if TOML ConfigLang is selected
[implementations.mpv]
kind = "playback"
executable = "./bin/dfmpd-playback-mpv"
expected_name = "dfmpd-playback-mpv"

[instances.speakers]
implementation = "mpv"
args = []
config = "./plugins/playback/speakers.toml"

[instances.headphones]
implementation = "mpv"
args = []
config = "./plugins/playback/headphones.toml"
```

```toml
# Daemon configuration file
[playback]
instance = "headphones"
```

Files under `plugins/` are explicitly referenced, not automatically activated by
directory scanning. The target is for ConfigLang to parse instance settings into
portable data and for the receiving plugin to validate their implementation-specific
meaning. The daemon validates references and common structure, not mpv device
options. Settings may contain secrets and must not enter public IPC or logs.
Current Playback SDK initialization accepts only the protocol version; instance
settings transfer needs a separately reviewed SDK contract. Until implemented,
use existing arguments and reject unsupported configuration rather than silently
ignoring it. ConfigLang-specific bootstrap settings must not introduce a cycle.

### 7.3 Remaining design and implementation tasks

The initial experimental contract and CLI are documented in
`docs/configuration.md`. Playback v1 is preserved; connector registrations and
canonical private instance settings now use the separate connector v2 boundary.

- [x] Define bootstrap TOML fields/versioning, parser dependency and validation, including duplicate/unknown keys and limits.
- [x] Define ConfigLang input/output, canonical model, finite deadlines, errors and cleanup.
- [x] Define lookup/override details, missing-file behavior and no-argument startup diagnostics; configuration errors must not trigger implicit backend/parser fallback.
- [x] Define path resolution: proposed file-relative paths for configuration and working-directory-relative CLI paths. Treat arbitrary plugin arguments literally, without shell expansion or guessing which arguments are paths.
- [x] Implement registration/instance reference validation and startup-only Playback selection using existing supervision; leave discovery/install/reload and runtime switching for later.
- [x] Define and test explicit array clearing and instance-scoped CLI overrides.
- [x] Define connector instance-settings transfer in SDK v2 and implement ConfigLang config files; keep Playback v1 settings rejection explicit.
- [x] Test shared implementations with distinct instances, correct argument/settings isolation, invalid references and capability mismatches, plus unchanged failure/timeout semantics.

Configuration now requires a validated registered instance and supports explicit
CLI field overrides. The first-party TOML parser runs as
`cmd/dfmpd-configlang-toml` using a separate one-shot process; its repository split
is deferred. Playback and composite connector registrations are implemented.
ConfigLang remains bootstrap-owned; general discovery/install/reload remains deferred.

## 8. Proposed repository layout (evolves with actual code)

```text
dfmpd/
├── cmd/
│   ├── dfmpd/          # foreground daemon entrypoint (M2)
│   ├── dfmpc/          # independent CLI client (M3)
│   └── dfmpc-tui/      # future independent TUI client
├── internal/
│   ├── core/           # commands, state, queue
│   ├── playback/       # internal interface + external RPC proxy/supervision
│   ├── source/         # resolver interface + local source
│   ├── media/          # provisional identity, descriptor and metadata
│   └── ipc/            # client transport
├── PLAN.md
├── README.md
├── LICENSE
└── go.mod
```

**This tree is a suggested destination, not a request to create placeholder directories now.** Add packages only when code needs them. Playback SDK and mpv implementation are independent repositories; composite information/source connectors and an independent MPRIS Player are now implemented.

## 9. Delivery milestones

### M0 — Probe mpv (completed with a minimal Go probe)

- [x] Verify mpv launches idle with a private JSON IPC socket.
- [x] Load a local FLAC; play/pause/resume/stop/status (operator verified).
- Seek was explicitly deferred from M0 and is now covered by M1.
- [x] Inspect mpv events and failure behavior; document the actual fields used.

**Done when:** the mpv IPC experiment is reproducible without relying on a GUI.

### M1 — Playback adapter in Go

- [x] Minimal Go mpv controller, ideally first exercised by a Go test/demo.
- [x] Manage child process, socket readiness, calls/responses, events and shutdown.
- [x] Unit tests for command serialization and errors; small integration test if mpv exists.
- [x] Expose a narrow Playback interface; don't implement general plugin loading yet.

**Done when:** Go can play, pause, resume, seek, stop and inspect a real file via mpv, and clean up correctly.

Implementation: `internal/playback` defines the provisional internal contract;
`internal/playback/mpv` adapts the existing M0 transport. `cmd/mpv-probe` exercises
that contract. Absolute seek uses seconds; local input locations are a temporary
test seam, not the final Source/Descriptor schema. No external plugin runtime
or client IPC is implemented.

Validation: existing M0 tests plus adapter command/state/error tests and real mpv
with generated WAV/null output cover play, pause, resume, forward/backward seek,
stop, invalid media, recovery, process exit and cleanup. M1 manual acceptance
testing is complete: the operator verified FLAC audio output, play, stop, pause,
resume and seek.

### M2 — Daemon Core + IPC

- [x] Implement `dfmpd` as a long-running foreground process, without self-daemonization.
- [x] Connect Core to the existing Playback Adapter; introduce basic authoritative playback state and command routing.
- [x] Implement a Unix-domain socket server; choose/document the minimal DFMPD client protocol and socket lifecycle.
- [x] Ensure concurrent requests have deterministic state updates and clean shutdown releases owned resources.
- [x] Verify playback operations and status through IPC tests or a test harness; the production CLI belongs to M3.

**Done when:** a foreground `dfmpd` serves Unix-domain socket requests, controls one playback session through the existing adapter, reports shared state and shuts down cleanly. `dfmpc` and queue management are not required for M2 completion. A systemd user service is a future deployment option, not an M2 prerequisite.

M2 implementation: `cmd/dfmpd`, `internal/core` and `internal/ipc` reuse the
unchanged M1 adapter. Playback operations are serialized; status is fetched only
on request, with no cache, polling or events.
Client IPC uses newline-delimited JSON over a private XDG runtime Unix socket.
The JSON-RPC 2.0 profile rejects entire batches without execution and is not
fully compliant. See `cmd/dfmpd/README.md` for methods, limits and failure semantics.

Validation covers Core serialization/cancellation, multiple IPC clients, malformed
and oversized requests, connection limits, disconnects, real mpv operations and
failure, and SIGINT/SIGTERM cleanup. Real mpv tests use generated WAV/null output;
audible FLAC playback through M2 IPC remains a manual acceptance check.

### M3 — CLI + Queue + Local Source

- [x] Implement independent `dfmpc` playback commands and status queries over DFMPD IPC; do not start or manage `dfmpd` from the client.
- [x] Implement minimal Core-owned queue management and expose it through IPC and CLI: add/list/remove items and next/previous, with basic error handling.
- [x] Add Media Identity and initial Descriptor types; keep identities in the queue and resolve descriptors immediately before playback.
- [x] Implement the minimal local Source needed for this flow; prove it can be substituted without Core importing its implementation. Do not freeze the final Source/Descriptor or external-plugin schema.

**Done when:** one terminal runs `dfmpd` and another uses `dfmpc` for playback control, status and a minimal queue of local songs stored by identity and resolved before playback. The CLI does not own a separate playback session or daemon lifecycle.

Implementation: `cmd/dfmpc` uses the bounded JSON-RPC client in
`internal/ipc/client.go`. Core serializes queue and playback operations together.
Queue entries contain a separate entry ID and Media Identity, permitting duplicate
media. The Local Resolver validates absolute regular-file paths immediately
before playback; only the CLI converts relative paths. Descriptor and Metadata
remain provisional internal types, with no external-plugin wire contract.
Descriptors are transient and never appear in queue lists or public state.

Queue lists use offset/limit pagination (default 20, maximum 100), shortened as
needed to fit the existing 64 KiB frame limit. Queue capacity is 1024 entries.
Selection denotes the last accepted queue play, not proof of audible playback.
A potentially executed failed/timed-out play leaves an unknown outcome and
blocks navigation until an explicit successful play/stop resolves uncertainty.
Resolve failure does not change current playback or the queue. Next/previous
require a playing queue selection; paused/stopped navigation, automatic advance
and persistence are not implemented. Selected or uncertain attempted entries
cannot be removed; select another entry or use direct playback first.
Existing M2 playback methods remain available; successful direct play detaches
the selection without deleting queue entries.

Validation: normal tests, race tests, vet and build pass. Tests cover duplicate
identities, pagination including JSON expansion, resolver failures, uncertain
timeouts, concurrent clients and coexistence with M2 playback methods.
Real mpv tests use two generated FLAC files with null audio output and verify
next/previous against mpv's actual loaded path. Audible M3 acceptance remains
manual. See `cmd/dfmpc/README.md` and `cmd/dfmpd/README.md` for usage and IPC.

### Milestone mapping after the executable-role decision

| Previous plan | Updated plan |
|---|---|
| M0 mpv probe / M1 Playback Adapter | Completed; preserve existing implementations. |
| M2 daemon state, routing and client IPC | Remain in M2, now explicitly a foreground daemon with a Unix-domain socket server and Playback Adapter integration. |
| M2 CLI and two-terminal acceptance criterion | Move to M3 with the independent `dfmpc` client. M2 is verified through IPC tests/a test harness. |
| M3 Local Source, Media Identity/Descriptor and queue | Remain in M3 as the foundation for CLI + Queue; preserve late resolution and Source/Core separation. |
| M4–M6 remote sources, additional Players and external plugins | Retain their existing scope. The future TUI is named `dfmpc-tui`; GUI and MPRIS remain independent clients. |

### External Playback PoC A — before repository separation

- [x] Add `cmd/dfmpd-playback-mpv` using the unchanged mpv Adapter.
- [x] Add a daemon-side `playback.Adapter` proxy over private stdin/stdout JSON-RPC.
- [x] Validate version, kind, required operations and local-file capability at initialization.
- [x] Bound startup, RPC and shutdown waits; correlate unique IDs and never replay mutations.
- [x] Keep Core, Queue, Media Identity, Local Source and public client IPC unchanged.
- [x] Exercise real mpv/null-output FLAC playback, queue navigation and normal process cleanup.

The daemon explicitly selects the external executable with `-playback-plugin`.
The built-in Adapter remains the default; there is no implicit fallback from an
external failure. This advances the M4 external-process experiment only, not
M4's remote Source or M6's general plugin lifecycle. Independent repositories
and SDK publication were deferred in A; C1 below extracts the SDK. B adds
the focused supervision below.
See `docs/playback-plugin.md` for the experimental wire contract,
limits, tests and abnormal-exit cleanup limitations.

### External Playback B — failure handling and process cleanup

- [x] Isolate the plugin in a Linux process group; observe exit independently of stdout EOF.
- [x] Retire sessions on sent-RPC timeout/cancellation, EOF, malformed replies and backend failure; do not replay or restart.
- [x] Automatically terminate owned groups, including remaining descendants, with bounded TERM/KILL cleanup.
- [x] Preserve the group leader PID until final signaling, then reap the direct child; keep Close idempotent.
- [x] Keep Core, Queue, Media Identity and public IPC unchanged; report failed Stop/Play as errors.
- [x] Test synchronized child/grandchild faults and real mpv plugin SIGKILL/SIGSTOP with continued client IPC access.

Production does not enable a global subreaper: orphan status reaping belongs to
init/systemd. Daemon SIGKILL, escaped groups, uninterruptible kernel sleep and
abandoned private socket files remain limitations, documented in the plugin
README. No plugin restart, fallback, general manager or repository split is added.

### C1 — Extract the Playback SDK communication boundary

- [x] Initialize `workspace/dfmpd-sdk` as an independent Git repository and Go module `github.com/dfmpd/dfmpd-sdk`.
- [x] Move Playback wire DTOs, version/capabilities, error codes and the stdio server into the SDK, without daemon/internal imports.
- [x] Retain RPC proxy, process supervision and Core type conversion in the daemon; keep mpv implementation and launch flags unchanged.
- [x] Accept unknown JSON fields within the supported version; reject missing/null required fields, invalid types and values.
- [x] Add standalone SDK and host compatibility tests; retain external Playback integration coverage.

The SDK is published at `github.com/dfmpd/dfmpd-sdk`, commit
`c5fb69506632075147762c64d683e06b72675d6a`, pinned by pseudo-version in go.mod.
No local `replace` or SDK checkout is needed to build/test the daemon with
`GOWORK=off`. The optional ignored `workspace/` checkout is managed separately.
No Source SDK, general plugin manager or mpv repository split is included.

### C2 — Independent mpv Playback plugin checkout

- [x] Create independent module/Git checkout `workspace/dfmpd-playback-mpv` (`github.com/dfmpd/dfmpd-playback-mpv`).
- [x] Copy the mpv adapter, local types, command and tests; convert local types to the published SDK at the plugin boundary without daemon imports or local replace.
- [x] Preserve the parent's builtin mpv, mpv-probe, default selection and `-mpv` forwarding.
- [x] Allow existing FLAC/cleanup integration tests to use an explicit `DFMPD_TEST_PLAYBACK_PLUGIN` binary; default tests still build the parent's retained command.
- [x] Verify standalone parent/child copies and real mpv/null-output compatibility, normal shutdown and abnormal process recovery.

The child repository is published at `github.com/dfmpd/dfmpd-playback-mpv`
(initial commit `018c1fd1aa9597c0c1d38bc085441369286b1ee6`).
SDK contents are unchanged. C3 must coordinate removal
of duplicated mpv code/command, builtin retirement and daemon argument/default
changes; none of those changes are part of C2.

### C3 — External-only Playback

- [x] Require explicit `-playback-plugin`; reject empty configuration before creating resources.
- [x] Replace daemon `-mpv` with repeatable literal `-playback-plugin-arg` arguments.
- [x] Remove parent's mpv implementation/command; move mpv-probe to the independent plugin.
- [x] Keep SDK-to-Core conversion and process supervision in the daemon; move backend bridge to tests.
- [x] Use fake SDK processes in normal tests and opt-in independent-binary media tests.

Earlier M0–C2 descriptions record historical implementations. C3 supersedes their
builtin defaults and parent code paths; M0/M1 code/tests now live in the plugin.
SDK/Core/Queue/public IPC contracts are unchanged. No discovery/restart is added.

### M4 — First remote/alternative plugin

- [x] Navidrome/OpenSubsonic Source with search/paging/private raw-stream resolution in the independent composite connector.
- [ ] Check descriptor expiry and authentication behavior.
- [ ] Validate source/playback capabilities and revise data contracts before freezing them.
- [x] Begin external-process plugin proof of concept: Playback-only milestone A above; broader lifecycle remains deferred.

**Done when:** a second source uses the same queue and playback model.

### M5 — Lyrics + external Players

- [x] Navidrome Lyrics: version-negotiated independent main/pronunciation/translation layers and immutable chunked documents.
- [ ] LRCLIB and cross-provider priority/matching policy.
- [x] Independent `dfmpd-mpris` Player over public client IPC; real private-D-Bus E2E passed.
- [ ] Independent `dfmpc-tui` and/or GUI clients depending on which device reaches prototype stage first.

### M6 — Standalone plugins and device integration

- [ ] External plugin protocol and lifecycle supervisor.
- [ ] `dfmpd-plugin` management tool.
- [ ] Evaluate resource budget on a Raspberry Pi Zero 2 W class device.
- [ ] Integrate compact hardware input/display and KDE Connect as separate concerns.

Milestone numbers describe dependencies, **not promised release versions**.

## 10. Decisions vs open questions

### Decided / strongly established

- Go language; a small authoritative daemon.
- Separate executables: `dfmpd` for Core/state/queue/IPC, `dfmpc` for CLI and future `dfmpc-tui` for TUI; GUI/MPRIS can be independent clients.
- `dfmpc` does not start or manage the daemon. `dfmpd` runs in the foreground without self-daemonization; future management uses a systemd user service.
- Unix-domain sockets for the initial DFMPD client IPC transport, separate from Playback mpv JSON IPC.
- No inherent MPD protocol compatibility.
- Source / Playback / Metadata / Artwork / Lyrics / Player / ConfigLang modular categories.
- mpv external process as first Playback backend.
- Stable Media Identity in queue; late resolution to Descriptor.
- Multiple Players can coexist; external process plugins are the long-term direction.
- FLOSS licensing intention; see `LICENSE` for actual terms.

### Tentative / to validate

- Future client protocol evolution/versioning; the implemented socket and framing are documented in `cmd/dfmpd/README.md`. Playback uses the experimental SDK v1 stdio protocol; composite connectors use v2 with category-v1 DTOs. Player uses the separate public IPC contract.
- Detailed plugin ABI, manifest, schema, security model, process supervisor.
- ConfigLang wire contract, bootstrap field details and final configuration schema (agreed responsibilities and instance model are in section 7).
- Media Descriptor schema and delivery transport.
- Repository/package structure and names of other future binaries; `dfmpd`, `dfmpc` and `dfmpc-tui` are decided.
- GUI technology, hardware/OS selection, and KDE Connect responsibilities.
- Resource limits, caching, offline-first behavior and cross-platform support.

## 11. Immediate next action

### Foundation work after the local repository reorganization

The independent checkouts now live side by side under the non-Git development
root: `Core/`, `SDK/`, `MPV/`. Earlier `workspace/` paths above are historical.
The local root `PLAN.md` records the agreed cross-project direction; it is not
part of this repository. Metadata/Artwork foundations precede Navidrome Source.

- [x] Add an experimental SDK connector v2 contract alongside unchanged Playback v1: private settings, multiple category capabilities, bounded concurrent RPC, direct Metadata and bounded Artwork APIs.
- [x] Add an internal host session with pending-ID routing, per-instance reference validation, host-assigned provenance, request-local errors and finite process cleanup.
- [x] Share Linux process supervision with existing Playback while preserving its portable errors and tests.
- [x] Integrate ConfigLang composite registration, private canonical settings and explicit instance activation with the daemon.
- [x] Add public information/discovery IPC/CLI outside the playback worker, provider/Player image caches and source-supplied current Metadata.
- [ ] Cross-provider adoption policy and daemon-wide shared artwork cache.
- [x] Initialize the independent Navidrome connector with Metadata/Artwork and verify real-server compatibility through the host session (explicit opt-in live test).
- [x] Extend Navidrome with Source/Lyrics and expose active instances/current information through daemon and CLI.
- [x] Publish the new SDK when authorized; remove the temporary `../SDK` replace and verify Core without adjacent checkouts. (SDK公開済み。利用側の依存固定・独立検証も完了。)

- [x] Add optional Playback v1 HTTP/volume/duration/end-reason capabilities while preserving legacy methods.
- [x] Resolve outside the Core worker with intent-token validation, retire private relay routes on replacement/stop and retain uncertain outcomes.
- [x] Implement shared observations, snapshot/subscription API, generation-safe seeks, CLI current information and natural-end queue advance.
- [x] Add independent MPRIS Player using only public API; verify actual Navidrome-to-mpv E2E with race-built binaries and null audio.
- [ ] Audible-output and additional real-server/account acceptance; separate-account fixture coverage is implemented.

See `docs/connector.md`, `docs/player-api.md` and `docs/configuration.md` for
current contracts. GUI configuration persistence, HA/MA, generic discovery and
other OS implementations remain deferred. Foundation SETUP.md contains setup
and the opt-in real E2E script. M0–M3 descriptions above record their original
behavior; current additions are listed here.

### Earlier next-action notes (historical context)

M0–M3 and external Playback A/B/C1/C2/C3 are implemented. Playback is now
external-only. Next design configuration/bootstrap, ConfigLang and registered
plugin selection as listed in section 7, preserving B's process-group guarantees.
C3 and initial bootstrap/ConfigLang/Playback instance selection are implemented.
Review `docs/configuration.md` and validate deployment before further extension.
Instance settings transport, additional categories and general plugin management
are still unimplemented.
Navidrome and MPRIS remain future milestones; no external-plugin contract is
frozen. Keep this document as a living plan and distinguish validated behavior
from future ambitions.

## Linux daily-use target (2026-12-30)

The current cross-project plan is [docs/daily-use.md](../docs/daily-use.md).
Source / Playback / Metadata / Player / ConfigLang are the agreed categories;
Artwork and Lyrics remain existing wire contracts until explicit migration.

- [x] Record daily-use scope, user decisions, acceptance gates and staged work.
- [x] Launch configured independent Players from the daemon, isolate/reap their groups and expose process status without forwarding private diagnostics.
- [ ] Validate Core-managed MPRIS with real D-Bus and desktop login service lifecycle.
- [x] Validate Core-managed MPRIS against real Navidrome/mpv under private D-Bus, race-built binaries and null audio; desktop/login acceptance remains open.
- [x] Generalize Queue editing/batches/revisions, paused/stopped navigation, repeat/shuffle and persistence.
- [x] Add Navidrome hierarchy and read-only Playlist expansion to generic Queue operations.
- [x] Add Core Credentials mediation, Linux Secret Service, reference-only settings and account setup.
- [x] Unify Metadata facets with explicit legacy compatibility; implement exact-source supplemental adoption/Chapters independently of Playback.
- [x] Add yt-dlp Source and explicitly selected mpv/mpvpaper video Playback.
- [x] Deliver tested Quickshell client specification and ja/en CLI localization.
- [x] Provide current Quickshell handoff contract with framing, state/seek safety, chunked information, missing APIs and UI acceptance cases; future APIs/localization remain open.
- [ ] Validate optional Music Presence/MA routes and document real-system limitations.
- [ ] Complete audible/video/service/long-running daily-use acceptance and fix discovered defects.

Quickshell UI itself is outside this task. The earlier implementation was checkpoint-committed with explicit approval;
follow-up additions are recorded as focused local commits; push/publication is not authorized. Ordinary unit success does not establish desktop acceptance.

*Let it rip!*

### Runtime connector switching

- [x] Trusted-config reload with staged initialization, atomic Core registry swap and no Playback restart.
- [x] Default Source selection via CLI/IPC, optional persistent source_instance and discovery shorthand.
- [x] Preserve queued account identities; refuse replacement/removal of referenced instances.
- [x] Failed reload retains active sessions; leases drain in-flight requests before process cleanup.
- [x] Deterministic transaction tests and real-server null-audio reload/switch E2E.
- [ ] Validate switching between distinct real accounts/servers (current live fixture uses one account with separate instance IDs).

### Transport lifecycle and daily operation

- [x] Separate selection, session lifetime, transition, stop reason and uncertain outcomes.
- [x] Stop wins over delayed Resolve; Resume cannot restart Stop/EOF; Start/Toggle share Core semantics.
- [x] Preserve Pause intent while resolving and session visibility across natural queue advancement.
- [x] Expose session/seek observations and boot-aware SetPosition for independent Players.
- [x] Human-readable status, read-only doctor and systemd user service definition.
- [x] Track development setup/E2E helpers under contrib/development.
- [ ] Desktop/login-service and audible-output acceptance on the target machine.

### Daily-use validation boundaries

- [x] Explicit Player restart without replay; optional unavailable connectors with explicit reload recovery.
- [x] Private keyring fixture covers read/write/create/delete, locked/missing/conflict and no public read API.
- [x] Atomic setup helper writes references using explicit --keyring; no personal keyring changed by tests.
- [x] Actual transient systemd user service SIGKILL/restart and safe stale socket recovery.
- [x] Persistent queue restores stopped; mixed Navidrome/video transport stress 30 cycles, stable daemon FD count.
- [x] Actual installed yt-dlp on own localhost fixture, mpv null rendering and real Wayland mpvpaper renderer (null audio).
- [x] Real YouTube extraction/decode on a music-free test video; actual audio backend 5% E2E.
- [ ] Human listening/login and personal deployment acceptance.
- [x] Metadata/Chapters migration: bounded original-resource inspection, source preference, field provenance, cache/refresh and guarded adoption.
- [ ] Native credential backends for Windows/macOS and GUI configuration management.

- [x] Real Source SIGKILL / explicit reload retains Queue IDs; real external FLAC and Playback SIGKILL/SIGSTOP recovery tests passed.
- Validation record: [docs/daily-use-validation.md](../docs/daily-use-validation.md).

### MA-excluded completion pass

- [x] Independent FileMetadata module; no daemon internal imports or Playback dependency.
- [x] Free Stuff EP 12 Chapters, one-based CLI navigation, exact-source timeline and guarded refresh.
- [x] Parallel pronunciation/translation/agents and UTF-8 karaoke validation.
- [x] Source-only listings exclude Metadata-only connectors; legacy configured facets remain supported.
- [x] Native Secret Service temporary-item roundtrip (no existing personal values read).
- [x] Real YouTube extraction / null video decoding / Queue / transport / cleanup.
- [x] Actual audio backend E2E at 5%; human listening is not inferred.
- [x] Config-only check, overwrite-refusing user service installer, unit static validation.
- [x] Music Presence MPRIS input contract, desktop identity and manual setup guide (no auto sharing).
- [x] Metadata-enabled mixed stress 100 cycles and systemd restore, stable FD 26 -> 26.
- [ ] Normal login/relogin, personal accounts, subjective audio/video and actual Discord display acceptance.
- MA is explicitly outside this pass. Advanced Identification/other file formats remain future scope.

### Plugin-defined account setup

- [x] Generic `dfmpc setup` wizard and inline `setup add`, shared setup IPC.
- [x] SDK pre-authentication declarative forms; Navidrome password/API-key forms.
- [x] Connection test, native keyring-only secret storage, conflict/duplicate checks.
- [x] ConfigLang render/round-trip validation, private snapshots and atomic boot file-reference publication.
- [x] Saved/applied split, safe rollback/cleanup reporting and serialized live reload.
- [x] Supplementary Metadata provider selection participates in staged reload.
- [x] Opt-in real-server wizard/inline E2E, two instances and mpv null playback.
- [ ] Account edit/removal, automatic snapshot/ref recovery and other platform secret prompts.
- Contract/limitations: [setup-flow.md](../docs/setup-flow.md).

### CLI output usability

- [x] Formatted human output by default for listings, details, controls, setup, credentials and watch.
- [x] Explicit `--json` preserves machine keys/values and newline-delimited watch snapshots, including pipes.
- [x] Localized labels, paging/identity visibility, partial/unknown outcomes and terminal-control escaping.
- [x] Formatting adds no RPCs, queue mutations, automatic retries or dependencies.

### CLI help and intentional defaults

- [x] `queue play` without an ID starts the first entry with a revision guard; EOF advancement stays daemon-owned.
- [x] Bare `queue` lists entries; empty queues have actionable messages; destructive targets remain explicit.
- [x] Offline localized subcommand help and `help COMMAND [SUBCOMMAND]`, before socket/secret/plugin activity.
- [x] Tests cover prior selection, explicit IDs, empty/conflicting queues, interruption/no retry, output modes and help without a daemon.

## 公開SDK依存と文書再編（2026-12-30）

- [x] SDK `v0.0.0-20261230133754-df96cfdf902a` の公開を確認。利用側6モジュールからローカルreplaceを除去。
- [x] 隣接SDKなしの各利用側一時コピーでtest・race・vet・buildを確認。
- [x] 利用側の依存固定と人向け文書の再編を完了。
- 人向け文書はWebsiteで目的別に再編。厳密な型・通信契約と過去の検証記録は各リポジトリへ残す。
