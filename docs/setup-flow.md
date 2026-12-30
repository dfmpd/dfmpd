# Plugin-defined account setup

`dfmpc setup` provides an interactive wizard. `dfmpc setup add` accepts public
fields inline; both use the same daemon API and plugin-declared form. The CLI
connects to the existing daemon and does not start/restart it or run a separate
configuration writer. The SDK contract is experimental and published in `v0.0.0-20261230133754-df96cfdf902a`. Linux is the first supported platform.

## Register an account without editing files

Prerequisites: the updated daemon, CLI, TOML ConfigLang and Navidrome executable;
a running daemon with a trusted `library` connector implementation registration;
and an unlocked native Secret Service keyring. The installed baseline already
registers `library`. Implementations are not downloaded or auto-discovered.

```sh
# Wizard: choose implementation, new ID, authentication and public fields.
dfmpc setup

# Inline public fields; password is requested with terminal echo disabled.
dfmpc setup add library --id home \
  --set server=https://music.example.invalid --set username=alice --default

# Automation: secret is stdin, never an argv value or environment value.
# --json disables implicit prompts. systemd-ask-password obtains it safely.
systemd-ask-password 'Navidrome password:' | dfmpc --json setup add library \
  --id office --set server=https://other.example.invalid --set username=bob \
  --secret-stdin password

# Optional registered metadata-only provider, activated in the same reload.
dfmpc setup add library --id personal \
  --set server=https://music.example.invalid --set username=alice \
  --metadata-provider file-info --default

# API key form: the server must support API key authentication.
systemd-ask-password 'Navidrome API key:' | dfmpc --json setup add library \
  --id api-account --form api-key --set server=https://music.example.invalid \
  --secret-stdin api_key

dfmpc setup status
dfmpc setup describe library
dfmpc instances
dfmpc use home
dfmpc search home 'track title'
dfmpc queue add home ITEM_ID
dfmpc play
```

Every registration needs a **new ID**; existing accounts/credentials are never
silently overwritten. Multiple IDs can reference the same binary with different
servers or users. `--default` persists the default Source. Omitting it preserves
the configured default (or chooses the new Source if none exists). `dfmpc use`
changes only the runtime default and leaves current playback and Queue intact.
Supplementary Metadata providers are explicit, never inferred by provider name.

Normal output uses labeled human-readable fields (localized Saved/Applied);
`--json` explicitly selects machine-readable JSON. Results report `saved` and
`applied` separately. `saved=true, applied=false` means
configuration/credential references were saved but activation failed; old runtime
sessions remain installed. Resolve the error and run `dfmpc reload`; do not add the
account again. `dfmpc setup status` shows persisted IDs and **active configuration
file paths**; `dfmpc instances` shows runtime health. A timeout or lost reply may
have executed: inspect both before retrying. Mutations are never auto-retried.

Hidden prompts use `systemd-ask-password` (90s). If unavailable, `--secret-stdin`
is required. A single stdin secret per command is supported; additional required
secrets use hidden prompts. `--set password=...`, unknown fields and secrets in
URL credentials/query/fragment are rejected. Never supply real secrets in argv,
logs or shell examples. TLS verification and the plugin's authentication remain
unchanged. Keyring lock/unavailability is an explicit error; there is no plaintext
fallback and no automatic unlock prompt from the daemon.

## Updating an existing installation

Source changes do not modify the installed service automatically. Rebuild/install
all four changed executables and restart the daemon once, at an appropriate idle
moment. Subsequent account registrations apply live without restarting Playback.
For the Foundation source layout (no sibling SDK checkout required):

```sh
(cd Core && GOWORK=off go build -o "$HOME/.local/bin/dfmpd" ./cmd/dfmpd)
(cd Core && GOWORK=off go build -o "$HOME/.local/bin/dfmpc" ./cmd/dfmpc)
(cd Core && GOWORK=off go build -o "$HOME/.local/bin/dfmpd-configlang-toml" ./cmd/dfmpd-configlang-toml)
(cd Navidrome && GOWORK=off go build -o "$HOME/.local/bin/dfmpd-navidrome" ./cmd/dfmpd-navidrome)
systemctl --user restart dfmpd.service
dfmpc setup
```

## Ownership and protocol

- Plugin: static versioned forms and connection/authentication validation.
  Navidrome declares password and API-key forms. No setup scripts are executed.
- Core: bounded orchestration, trusted registry lookup, OS credential references,
  conflict checks, atomic publication and staged runtime activation. No service
  field names or authentication logic are embedded in Core.
- ConfigLang: canonical-model serialization in its own syntax. Unsupported saving
  fails explicitly; Core never assumes TOML for an arbitrary selected parser.
- CLI: interactive/inline rendering of the same forms. Future GUIs can use the API.

`plugin.describe_setup` is a one-shot pre-initialization Connector-v2 exchange:
`params={"version":1}` returns `setup.Descriptor` (`version,name,label,forms`).
It must not invoke the backend factory, authenticate or start Playback. Each form
has `id,label,fields`; each field has `name,label,type,required`. Types are `text`,
`url`, `secret`. Unknown JSON fields are tolerated within version1, but missing or
invalid structural values are rejected. The host validates descriptor identity,
labels, bounds, field ownership and form values, then authenticates in a separate
short-lived normal connector session. Old peers without the extension are
explicitly unsupported for setup; normal initialization remains compatible.

Public request/reply methods (no setup notifications execute):

- `setup.status {}`: revision, trusted implementations, persisted IDs, optional
  metadata-only providers, persisted default and current config file paths.
- `setup.describe {implementation_id}`: current content revision and schema.
- `setup.add {revision,implementation_id,instance_id,form_id,settings,secrets,
  default,metadata_providers?}`: validate, test, store, save, apply. Public results
  never include submitted values, credential contents or plugin diagnostics.

Public IPC remains private UDS JSON-RPC. All messages retain the 64KiB limit.
Setup has a 60s server budget/65s client budget; parser/probe/connection tests are
individually bounded. Credential operations retain their native5s limit. Normal
`daemon.reload` keeps its30s budget and shares the setup serialization gate.

## Persistence and recovery

Core requests optional ConfigLang `operation="render",version=1,model=...`.
The parser returns version1, logical `plugins`/`daemon` names and a `files` object
whose values are base64-encoded file bytes. The existing read request is unchanged.
The complete request/reply must fit64KiB, individual files64KiB, at most64files.
Large configurations that exceed the render envelope fail before credentials are
written. The TOML implementation writes separate0600instance files, checks exact
numeric values and does not place instance settings in the registry.

Private snapshots live under `<boot directory>/.managed/setup-*/` (0700). Files
are0600. The host validates the parser's complete read/write round trip and keeps
executable/state paths stable across relocation. It fsyncs files/directories,
writes a previous bootstrap backup and a **reference-only** credential manifest,
then switches the fixed-TOML boot file's two `files` references with one atomic
rename. Parser executable/arguments remain unchanged. Original registry, daemon
and instance files are retained; comments/formatting in the new snapshot are
normalized. This is an internal atomic pointer update, not a public API to change
bootstrap executables or arbitrary file paths.

Content revisions include source bytes/comments, and a native exclusive file lock
serializes cooperating writers. The host rechecks before publication. A
noncooperating same-user editor can still race the final check/rename; do not edit
config concurrently with registration. Normal account reload is serialized with
setup. Newly generated random secret refs never replace existing refs. Failures
before publication remove only new resources; missing items count as cleaned.
Cleanup failure is returned as `cleanup_pending` with a private manifest path.
After publication, refs are retained even if fsync/activation fails.

Process/power loss before publication can leave an unpublished snapshot and its
refs; after publication it leaves one complete saved config, possibly awaiting
reload. Recovery is explicit: inspect `setup status`, bootstrap and the snapshot's
`previous-boot.toml` / `credential-refs.json`. Delete only confirmed-unused refs
with `dfmpc credential delete INSTANCE REF`. Do not delete `.managed` wholesale:
active configuration and older snapshots may reference those files or credentials.
Automatic snapshot/credential garbage collection, account editing/removal,
OAuth/browser flows and remote plugin installation remain future work.

## Validation

Unit tests cover wizard/inline equivalence, bad/secret input, cancellation, duplicate
IDs, locked storage, authentication failure, conflict, unsupported parser, safe
publication, retained old files, saved-versus-applied failures, cleanup failure,
serialized reload and provider selection rollback. The opt-in E2E helper:

```sh
python3 Core/contrib/development/setup-e2e.py
```

uses the authorized Foundation `.env`, isolated config/runtime, random temporary
native Secret Service refs, a real hidden-prompt PTY wizard and inline CLI, two
instances, live reload, Free Stuff EP search/Queue and real mpv null output. It
clears its own refs and never edits production config. Tests do not create a
personal account. Unlock the keyring yourself before this explicitly opted-in test.
