# External Playback after C3

The daemon requires an external Playback instance selected through configuration
and explicit CLI overrides; see [configuration](configuration.md). mpv code and
mpv-probe live in https://github.com/dfmpd/dfmpd-playback-mpv. Build that repository
separately; the daemon has no source/build dependency on it.

```sh
go build -o /tmp/dfmpd ./cmd/dfmpd
/tmp/dfmpd -playback-plugin /absolute/path/dfmpd-playback-mpv
# Optional backend executable override:
/tmp/dfmpd -playback-plugin /absolute/path/dfmpd-playback-mpv \
  -playback-plugin-arg=-mpv -playback-plugin-arg=/usr/bin/mpv
```

Valid configuration is required before runtime resources are created;
`-playback-plugin` overrides only the selected executable. Arguments
are repeatable, ordered literal strings; there is no shell splitting/expansion.
The daemon no longer accepts `-mpv` and has no builtin fallback.
Linux process supervision and a private XDG_RUNTIME_DIR are required. stdin/stdout
belong to the protocol; stderr carries diagnostics. No discovery or installation
is performed. Use dfmpc for existing queue/playback commands.

## Private protocol, experimental version 1

Transport is the child's stdin/stdout, newline-delimited UTF-8 JSON, maximum
64 KiB per frame including LF. This uses JSON-RPC 2.0 request/response envelopes
but is a restricted profile: no batches, notifications or events. Malformed
frames terminate the session. It is distinct from both public DFMPD client IPC
and mpv JSON IPC; `internal/ipc` is not reused.

Every request has a unique increasing decimal string `id`, object `params`,
and a required `deadline_unix_ms` extension. The deadline is an absolute Unix
millisecond timestamp for this same-host PoC, rounded up by the sender. The
plugin caps the remaining budget and does not start already-expired requests.
This is not a remote clock synchronization or stable external-plugin contract.
Responses echo the ID and contain exactly one of `result` and `error`.
Within version 1, unknown JSON fields are accepted. Missing/null required fields,
wrong types and invalid values are rejected. Optional status position/failure
may be omitted or null; required booleans may be false and seek may be zero.
The SDK owns these DTOs and the stdio server; the daemon retains its proxy,
process supervision and explicit conversion to internal Playback types.

| Method | Params | Successful result |
|---|---|---|
| `plugin.initialize` | `{"protocol_version":1}` | capabilities below |
| `plugin.shutdown` | `{}` | `{"accepted":true}` after backend cleanup |
| `playback.play` | `{"location":"/absolute/path/song.flac"}` | `{"accepted":true}` |
| `playback.pause` | `{}` | `{"accepted":true}` |
| `playback.resume` | `{}` | `{"accepted":true}` |
| `playback.stop` | `{}` | `{"accepted":true}` |
| `playback.seek` | `{"seconds":10}` | `{"accepted":true}` |
| `playback.status` | `{}` | normalized Playback Status |

Initialization precedes all Playback requests. The daemon checks protocol
version, kind, nonempty implementation name, all six operations, and local-file
input support. Current capabilities:

```json
{"protocol_version":1,"kind":"playback","name":"dfmpd-playback-mpv","operations":["play","pause","resume","stop","seek","status"],"inputs":["local-file"]}
```

Status uses `state`, `idle`, `paused`, optional `position_seconds` and optional
`failure` with `code`/`message`. Operation errors use JSON-RPC code `-32000` and
`data: {"code":"...","message":"..."}` with the existing portable Playback
error codes. Go contexts, process handles and raw mpv responses do not cross
the boundary. `accepted` still means command acceptance, not audible playback.

## Deadlines and failure semantics

- Startup/initialization: at most 5 seconds of protocol waiting, followed by
  bounded cleanup on failure. RPC: at most 3 seconds, shortened by caller context.
- Calls are serialized and IDs checked. Canceling while still waiting for the
  call slot does not invalidate a healthy session. Once transmission begins,
  cancellation/timeout invalidates the session and starts automatic cleanup.
  Late or already-buffered replies cannot revive it or satisfy another request.
- The triggering timeout/cancellation returns its context error; subsequent
  operations report unavailable. Malformed responses, EOF, process exit and
  backend unavailable/closed errors also retire the session. There is no retry,
  automatic restart, state restoration or fallback to the built-in Adapter.
- A timeout, cancellation or lost reply does not prove the mutation failed to
  execute. Terminating the process group may stop audio, but is not a successful
  Playback Stop acknowledgement. Core retains its queue and existing uncertainty
  semantics. A previously accepted selection is the last acknowledged command,
  not evidence that the backend is still alive; playback status returns an error.
- Normal Close gives `plugin.shutdown` up to 3 seconds. Failure starts group
  cleanup: SIGTERM, up to 1 second for the leader to exit, then SIGKILL to the
  group, including leftover descendants even if the leader has already exited.
  Exit observation, direct-child Wait and stream draining each have a 1-second
  fallback bound. Repeated or concurrent Close shares the same cleanup result.
  Automatic cleanup starts on failure even when nobody calls Close.
- Normal shutdown still lets the plugin close/reap mpv before acknowledgement.
  Linux `waitid(WNOWAIT)` observes plugin death independently of pipe EOF and
  reserves the leader PID until the final group signal. Only then is the direct
  child reaped with `cmd.Wait`. No group signal follows reaping, avoiding PGID
  reuse races. A grandchild holding stdout open cannot hide the leader's death.
- Local files must be accessible in the plugin's filesystem namespace with its
  inherited user privileges. URLs, authentication and Source process management
  remain deferred. The protocol version and public client IPC are unchanged.

## Guarantees and OS limits

Plugins and normally inherited descendants run in a dedicated process group.
While the daemon is alive and permitted to signal that group, abnormal plugin
exit, stalled RPC, invalid responses and shutdown timeouts trigger group
termination without blocking Core indefinitely. The daemon itself is not in
that group. No process-wide subreaper or wildcard child reaping is installed.

The daemon reaps its direct plugin child. During normal shutdown the plugin
reaps mpv. If the plugin dies first, orphaned descendants are adopted and reaped
by init/systemd (or the environment's subreaper); the daemon can terminate them
but cannot `Wait` for processes that are not its children. A broken container
PID 1 may leave zombies even after the audio process has terminated.

SIGKILL of the **daemon**, machine failure, a descendant escaping the group via
`setsid`/`setpgid`, or changed signal permissions is outside this guarantee.
Processes in uninterruptible kernel sleep may not exit promptly even on SIGKILL;
cleanup reports a timeout and retains a background direct-child reaper instead
of hanging shutdown. OS process creation/signaling/filesystem stalls are not a
hard real-time guarantee. Use service/cgroup supervision for stronger containment.

An abruptly killed plugin may leave its private mpv socket/directory behind.
The daemon does not scan or delete unknown runtime files. This is not a general
plugin sandbox or crash-recovery manager; automatic restart, hot reload, stable SDK
release and external Source remain unimplemented.

## Verification

Tests use real child/grandchild processes and control-socket handshakes to
establish readiness and request receipt. They cover SIGKILL, idle crash with
inherited stdout held open, EOF, invalid responses, missing responses, late
buffered replies/no replay, concurrent Close, and TERM-resistant descendants.
The test process temporarily acts as a subreaper to assert and reap orphaned
children without depending on the host/container PID 1; production does not.

Normal tests use fake SDK subprocesses and require neither mpv nor another
checkout. Real media integration is opt-in and explicitly skips when no binary
is supplied:

```sh
GOWORK=off DFMPD_TEST_PLAYBACK_PLUGIN=/absolute/path/dfmpd-playback-mpv \
 go test -race ./cmd/dfmpd ./internal/playback/plugin \
 -run 'TestDaemonLifecycle|TestRealFLACQueue|TestRealMPVFailureRecovery' -count=1 -v
```

With mpv and FFmpeg available this covers FLAC queue navigation, pause/resume,
seek/stop, client reconnect, signals, normal cleanup and crash/stall recovery
using null audio. mpv-specific loaded-path assertions are restricted to these
integration tests. A normal test pass with these cases skipped does not prove
host/plugin compatibility.

## Additive Playback v1 extension (current development)

Required original operations/local-file support remain unchanged. A backend may
advertise input `http` and operation `volume`; the host must check each before use.
Input.kind is optional (absent means local-file). playback.volume takes percent
0..100. Status adds optional duration_seconds, volume_percent, end_reason.
The independent mpv plugin implements these additions with TLS verification.
The daemon relays private Source HTTP descriptors over opaque loopback URLs;
public state/queues never carry those locations. Engine stderr is suppressed.

Configured external Source/Lyrics and Player event APIs now exist; older deferred
scope statements above describe the earlier milestone. See connector.md and
player-api.md. The SDK features are available in pinned published revision `v0.0.0-20261230133754-df96cfdf902a`.
The consumer modules no longer use sibling replacements.
