# Configuration bootstrap and composite instances (experimental)

The daemon loads configuration first, then overrides only explicitly supplied
CLI fields. Bootstrap defaults to `$XDG_CONFIG_HOME/dfmpd/boot.toml`, or
`$HOME/.config/dfmpd/boot.toml` when XDG_CONFIG_HOME is unset/empty. A nonempty
XDG_CONFIG_HOME must be absolute. `-boot path` selects another file.
Invalid/missing configuration fails before opening Playback or client IPC.
There is no automatic parser/backend fallback or directory scanning.

## Files and bootstrap

Only boot is fixed TOML 1.0. The explicitly chosen ConfigLang parses the remaining
files; syntax is not inferred from extensions. The first-party TOML ConfigLang
is built from `cmd/dfmpd-configlang-toml` and runs as a separate one-shot process.

```toml
# boot.toml
version = 1
[configlang]
executable = "/absolute/bin/dfmpd-configlang-toml"
args = []
[files]
plugins = "plugins.toml"
daemon = "dfmpd.toml"
```

```toml
# plugins.toml
[implementations.mpv]
kind = "playback"
executable = "/absolute/bin/dfmpd-playback-mpv"
expected_name = "dfmpd-playback-mpv"
[instances.output]
implementation = "mpv"
args = []

[implementations.library]
kind = "connector"
executable = "/absolute/bin/dfmpd-navidrome"
expected_name = "dfmpd-navidrome"
[implementations.library.categories]
source = 1
metadata = 1
artwork = 1
lyrics = 1
[instances.home]
implementation = "library"
config = "home.toml"
[instances.second]
implementation = "library"
config = "second.toml"
```

```toml
# dfmpd.toml
connectors = ["home", "second"]
source_instance = "home"
[playback]
instance = "output"
```

Each connector instance settings file must be a regular file with mode 0600.
The parser rejects symlinks for these private files. Example contents (never put
actual secrets in version control):

```toml
# home.toml -- 0600
server = "https://navidrome.example.invalid"
username = "example-user"
password = "example-password"
```

ConfigLang parses settings into a portable JSON object. The host validates common
structure and instance references; the plugin validates implementation-specific
meaning. Playback v1 still rejects instance `config`/settings because that
initialization contract only carries a version. Connector v2 accepts settings.
Arguments are literal instance-owned arrays, not shell expressions. Credentials
must not be passed as arguments. Configuration and raw parser stderr are not
returned through public client IPC or logs.

An implementation owns executable/name/kind and required category versions.
An instance owns arguments/settings and a stable ID. One activated connector
instance starts one process shared across its categories. Different accounts or
servers use different instances. Registration does not start a process; only
`connectors` activates it. At most 16 connectors activate; duplicate IDs and the
reserved `local` ID are rejected. A failed initialization fails startup rather
than silently omitting an account. Runtime connector failure preserves daemon and
queue; no restart/fallback/retry is automatic.

## Overrides and path resolution

- `-playback-instance NAME` selects that instance's complete definition.
- `-playback-plugin ./candidate` replaces only its executable, retaining expected
  implementation identity and arguments.
- Repeated `-playback-plugin-arg=value` replaces the entire argument array.
- `-playback-plugin-args-clear` explicitly clears it; combining the two is invalid.
- Unspecified fields keep configuration values. Explicit empty boot, instance or
  executable is invalid. CLI overrides do not bypass configuration loading.

Boot paths are relative to boot. Executable and instance-settings paths are
relative to the registration file. CLI executable paths are relative to the
caller's working directory. Arbitrary argument strings are not interpreted as
paths; there is no shell/env/tilde expansion. SourceID names a configured Source
instance, never a shared binary or temporary stream URL.

## One-shot ConfigLang v1 and additive connector fields

Input is one JSON object containing version=1 and absolute plugins/daemon paths.
Output is one version=1 canonical object with registry and daemon; then exit 0.
Existing Playback-only input/configuration remains valid. The connector extension
adds implementation categories, canonical instance settings, and daemon connectors.
Older parsers/hosts may reject these new fields; no implicit reinterpretation is
performed. ConfigLang version remains independent of connector v2 and Playback v1.

Each file, request and response is at most 64 KiB. Unknown schema fields,
duplicate keys, invalid types, references, versions or nonzero exit are errors.
Private file contents are parsed only by ConfigLang; the daemon does not parse
Navidrome TOML itself. Missing optional argument arrays default to empty.

Parser execution is bounded by 5 seconds and a 1-second pipe-drain bound. Linux
process groups are killed on cancellation. The parser is trusted executable code,
not a sandbox, and must not leave persistent children. See the earlier process
limitations in playback-plugin.md. Runtime filesystem/spawn stalls are not hard
real-time bounded.

## Development setup and deferred scope

The Foundation's `tools/configure.py --build` reads its private .env and generates
0700/0600 development configuration without modifying HOME or overwriting files.
See the Foundation SETUP.md for actual commands, multiple accounts and E2E.
Source service names and provider-specific settings never enter Core algorithms.

GUI configuration persistence, generic installation/discovery, multiple Playback
outputs and inheritance remain deferred.
New SDK APIs are not published: Core uses an explicit development replace to the
sibling SDK. Publish/pin/remove replace only when authorized.

## Runtime connector/account switching

`dfmpc reload` rereads the daemon's original boot path with the original explicit
CLI overrides. It cannot supply paths, programs or credentials through IPC.
Playback instance, implementation identity, executable and arguments must remain
unchanged; changing them requires a daemon restart.

Add accounts as distinct stable instance IDs in plugins.toml and activate them in
`connectors`. Keep private settings files mode 0600. Reload initializes all new,
changed or unhealthy connectors before one Core-serialized registry swap. A
validation, authentication, initialization or queue-protection error leaves the
old registry and default selection intact. In-flight calls lease their original
session; replaced processes close after those calls finish. Unchanged healthy
sessions are reused. Explicit reload is not automatic reconnect/retry.

Core refuses replacement or removal of an instance referenced by any queue entry
(`instance_in_use`), including stopped entries. Use a new ID for a different
account; selection never rewrites old identities. Move the queue selection to another instance (or use direct playback), stop, and
remove referenced entries before editing or removing their instance. Stop alone
does not clear the queue selection. Information read handles from replaced
instances may expire and must be fetched again.

`dfmpc use personal` selects the daemon-wide default Source for `dfmpc search
"title"` and `dfmpc browse`. Explicit `search INSTANCE QUERY` and `browse INSTANCE`
remain available. Selection does not change playback, queue, metadata identity or
credentials. `sources`/`instances` include selected and registry revision fields.
Selection is volatile. Optional `source_instance = "personal"` in dfmpd.toml
persists the default and reapplies it on reload. Without it, reload keeps the
selection if available, otherwise chooses the first Source ID in sorted order.

Public methods: `daemon.reload {}` returns revision, added/replaced/removed IDs
and selected; `source.select {"instance_id":"personal"}` returns selected.
Reload has a 30-second request bound (client 35 seconds); its response may be lost
after application. It is never automatically retried. Query instances afterward
to inspect the current state. Other request bounds remain unchanged. Reload does
not write configuration files or return private settings.
