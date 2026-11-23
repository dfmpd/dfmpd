# Configuration bootstrap and Playback instances (experimental)

The daemon always loads configuration, then overrides only explicitly supplied
CLI fields. No-argument startup reads `$XDG_CONFIG_HOME/dfmpd/boot.toml`; an
unset/empty XDG_CONFIG_HOME uses `$HOME/.config/dfmpd/boot.toml`. A nonempty
XDG_CONFIG_HOME must be absolute. `-boot path` selects another boot file before
loading. Missing/invalid files fail before creating the IPC socket or Playback.
There is no generated default, parser/backend fallback or directory scanning.

## Build and configure

```sh
GOWORK=off go build -o /tmp/dfmpd ./cmd/dfmpd
GOWORK=off go build -o /tmp/dfmpd-configlang-toml ./cmd/dfmpd-configlang-toml
```

Build/install dfmpd-playback-mpv separately. The first-party ConfigLang command
is initially built from this repository but runs as a separate executable. It
has no SDK additions or generic plugin manager. Its repository split is deferred.

Create the following three files in your configuration directory. The boot
format is fixed TOML 1.0, using go-toml/v2 v2.2.4. The daemon's TOML use is limited
to bootstrap; the explicitly selected external ConfigLang parses the others.

`boot.toml`:

```toml
version = 1

[configlang]
executable = "/tmp/dfmpd-configlang-toml"
args = []

[files]
plugins = "./plugins.toml"
daemon = "./dfmpd.toml"
```

`plugins.toml`:

```toml
[implementations.mpv]
kind = "playback"
executable = "/absolute/path/dfmpd-playback-mpv"
expected_name = "dfmpd-playback-mpv"

[instances.speakers]
implementation = "mpv"
args = []

[instances.headphones]
implementation = "mpv"
args = ["-mpv", "/absolute/path/mpv-headphones-wrapper"]
```

The wrapper example is a user-supplied mpv executable, not a new plugin flag.
Instance arguments belong to the instance, never to the shared implementation.
Only `playback` registrations are supported initially; unsupported kinds fail.
`expected_name` is mandatory and checked against initialization capabilities.
Names must be nonempty and exclude slashes, NUL, `.` and `..`.

`dfmpd.toml`:

```toml
[playback]
instance = "speakers"
```

Run `/tmp/dfmpd` with a private XDG_RUNTIME_DIR as before. `dfmpc` and its APIs
are unchanged. ConfigLang is selected explicitly, not inferred from extensions.
Alternate parsers can implement the one-shot contract below. No ConfigLang is
required to parse its own bootstrap startup information.

## CLI overrides and paths

- `-playback-instance headphones` selects that instance's full definition.
- `-playback-plugin ./candidate` replaces only the selected instance executable;
  its arguments and expected implementation identity are retained.
- Repeat `-playback-plugin-arg=value` to replace the entire argument array in
  order. Use `=` when values begin with `-`.
- `-playback-plugin-args-clear` replaces the array with an empty array. It cannot
  be combined with argument entries. An empty argument entry is a literal empty
  string, not an instruction to clear the array.
- Absent flags do not overwrite configuration; explicit empty boot, instance or
  executable overrides are invalid. Config files are loaded even with overrides.

Boot paths are relative to the boot file. Implementation executable paths are
relative to the plugin-registration file. CLI paths are relative to the caller's
working directory. Arbitrary argument strings are passed literally, without
shell/env/tilde expansion or assumptions that they represent paths. Playback
inherits the daemon working directory; ConfigLang runs in its executable's
directory. Prefer absolute paths inside plugin arguments where needed.

## One-shot ConfigLang contract v1

Host writes one UTF-8 JSON document to stdin, then closes stdin:

```json
{"version":1,"plugins":"/absolute/plugins.toml","daemon":"/absolute/dfmpd.toml"}
```

Parser writes one JSON document to stdout, exits 0, and starts no persistent
children. Example canonical response:

```json
{"version":1,"registry":{"implementations":{"mpv":{"kind":"playback","executable":"./bin/dfmpd-playback-mpv","expected_name":"dfmpd-playback-mpv"}},"instances":{"speakers":{"implementation":"mpv","args":[]}}},"daemon":{"playback":{"instance":"speakers"}}}
```

This is independent of Playback JSON-RPC and its version. There is no initialize,
streaming session or event subscription. Each input file, request and output is
limited to 64 KiB. Unknown fields, duplicate JSON/TOML keys, invalid types,
unsupported version, invalid references and nonzero exit are errors. Optional
args default to an empty list; no default Playback instance is invented. The
daemon validates all registration entries, then applies CLI selection overrides.
The shipped parser does not accept command arguments. Its stderr diagnostics are
sanitized; the host suppresses parser stderr to avoid exposing configuration
source/credentials. Host errors intentionally omit raw parser output/source.

Parser execution has a 5-second context bound and 1-second pipe-drain bound.
On Linux it runs in a separate process group, killed on cancellation/timeout;
the direct child is waited. Other platforms reject this startup path. The
one-shot parser is trusted executable code, not sandboxed. It must not daemonize
or leave children behind: escaped groups and descendants retaining pipes after
leader exit are outside this minimal parser runner's cleanup guarantees. B's
stronger Playback supervision is unchanged. File open/read and OS spawn/kill
stalls are not hard real-time bounded.

## Deferred scope

Configured instances are definitions, not running processes. Start exactly one
Playback instance per daemon session. No runtime switching, multiple outputs,
Source externalization, auto discovery/install, hot reload, inheritance or config
merging is implemented. Local Source remains builtin.

The optional per-instance `config` path is reserved but a nonempty value is
rejected. SDK initialization cannot yet transfer plugin settings. Use existing
arguments until a separately reviewed settings contract is implemented. Do not
place ignored settings files under plugins/ expecting activation. Source
instance identity stability and other categories remain future work.

## Verification

Normal tests include a real ConfigLang subprocess, no-argument daemon startup,
shared implementation selection, argument isolation/clearing, strict decoding,
malformed/oversized/failed/stalled parser output, capability name mismatch and
unchanged Playback supervision. Real mpv tests use the existing optional
DFMPD_TEST_PLAYBACK_PLUGIN absolute path and null audio; they skip without it.
