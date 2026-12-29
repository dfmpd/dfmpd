# Core-owned credentials (experimental Linux implementation)

Credential references are scoped by `(instance_id, ref)`. Queue, Source Identity,
URLs and usernames stay separate from credentials. A reference must retain the
same account meaning across reloads and restarts; a different account/server uses
a different instance ID. The daemon does not expose a secret-read API.

The Linux backend uses the session-bus Secret Service protocol, supported by
GNOME Keyring and compatible KWallet configurations. It stores attributes
`application=dfmpd`, `instance=INSTANCE`, `credential_ref=REF` and lets the OS
service own storage/encryption policy. `secret-tool` is needed only for the
optional interactive setup helper; daemon operations use D-Bus directly.
There is no plaintext fallback, auto-unlock, daemon prompt or browser-cookie
import. Windows/macOS native stores remain unimplemented and report unavailable.

## Binding an account

Public settings may retain `server` and `username`. Remove `password`/`api_key`
from the instance settings before binding the same field in plugins.toml:

```toml
[instances.home]
implementation = "library"
config = "home.toml"

[instances.home.credentials]
password = "login"
```

Only connectors accept these bindings in this version, at most eight top-level
fields. Plain value plus reference for the same field is a conflict. Core reads
the explicitly bound values only to construct private initialization settings;
ConfigLang and public instance/state APIs receive no resolved values. The trusted
connector still necessarily receives its own credentials. It must not log them.
The daemon and same-user clients/plugins are not an isolation boundary against
other malicious programs running as that user.

```sh
# Interactive OS helper -> pipe, avoiding password arguments/history.
systemd-ask-password 'Navidrome password' | dfmpc credential set home login --stdin
dfmpc credential status home login
dfmpc reload
# Delete from the store; this alone does not revoke an already active session.
dfmpc credential delete home login
```

The pipe removes exactly one trailing LF (and preceding CR), preserves spaces,
and accepts at most 16 KiB UTF-8. Do not pipe passwords ending in a literal newline.
All operations are bounded. Saving/deleting and activating are separate;
`reload_required` does not imply the credential is already in use. Explicit reload
reinitializes reference-backed connectors, retaining old sessions if staging
fails. Missing/locked/unavailable/denied/interaction-required/conflict are distinct
safe error kinds. Unlock the OS keyring through its normal desktop UI, then reload.

`allow_unavailable_connectors=true` permits startup with an unavailable configured
account, retaining its identity and queue references. It never switches accounts
or silently retries a mutation. The default remains strict for existing configs.
`instances` and `doctor` expose health; `reload` is the explicit recovery action.

## Public IPC

- `credentials.status {instance_id,ref}` -> `{configured,locked,backend}`
- `credentials.write {instance_id,ref,value}` -> `{stored:true,reload_required:true}`
- `credentials.delete {instance_id,ref}` -> `{deleted:true,reload_required:true}`

There is no `credentials.read`. Values go only over the private local Unix socket;
never include request bodies in debug logs. Same-user socket access permits these
administrative operations. Notifications have normal no-response semantics; use
requests for administration so failures are visible. Timeouts/cancellation remain
potentially executed operations: inspect status rather than automatically retry.
Native backend diagnostics and object paths are not included in responses.

## Setup helper

`configure.py --keyring` explicitly invokes libsecret's `secret-tool store` for
new, random reference IDs and writes only public settings plus references. The OS
may display its setup/unlock dialog. It refuses existing configuration and attempts
to remove newly created credentials if setup fails; a failed cleanup is reported.
It does not migrate or erase existing plaintext files or the input .env. Remove
those separately after verifying the account, according to your retention policy.

Tests use a private D-Bus fixture and fake setup helper, not personal keyring data.
Real desktop unlock/login acceptance remains a manual test.

Native opt-in test: `DFMPD_TEST_OS_KEYRING=1 go test ./internal/keyring -run TestNativeSecretServiceRoundTrip -v`.
It uses a random test-only reference and nonpersonal fixture value, refuses an
unexpected collision and deletes the item. Existing personal credentials are
never read. It passed against the real Secret Service on this host; real desktop
unlock/relogin remains manual. Locked/missing/interaction cases use private fixtures.
