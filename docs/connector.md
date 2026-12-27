# Multi-capability connector host (experimental)

`internal/connector` provides one owned process session with multiple category
clients. It is activated from ConfigLang instance registrations by `cmd/dfmpd`; discovery and information are exposed through the public client API. Existing Playback v1 operations remain available.

The new SDK `protocol` package defines envelope version 2. Category-specific
`metadata`, `artwork`, `source` and `lyrics` packages define direct lookup, discovery, private resolution and bounded versioned data reads. See the SDK protocol README for the exact contract and limits.

Open takes an explicit executable, literal arguments, expected implementation
name, stable configured instance ID, private canonical settings object, and
required category versions. Open validates initialization; the startup context
does not own the session lifetime. A single Session is shared by category clients
and closed once by its owner. Category methods never close the process themselves.

`Metadata` records host-owned provenance; `Artwork` returns image references;
`ReadArtwork` reads a bounded byte range. References are rejected if they belong
to another configured instance. Returned subjects/ranges and typed results are
validated. No automatic metadata adoption, queue mutation, retry, restart, or
fallback is performed. Raw child stderr is discarded to avoid credential leaks.

Concurrent calls are bounded. Writes serialize complete frames; responses are
matched by a pending-ID table rather than arrival order. A local timeout retains
a bounded pending entry for its late reply. If no reply arrives within two
seconds, the session is retired. Protocol v2 currently sends deadlines but no
explicit cancellation message: early local cancellation of a longer remote call
can retire the whole session. Cooperative deadline failures and normal provider
errors do not otherwise invalidate unrelated categories.

`internal/pluginprocess` shares the existing Linux B process-group supervision
with Playback v1. Normal shutdown waits for the direct child; broken sessions
trigger finite TERM/KILL/reap. Group signaling finishes before reaping the group
leader to avoid PGID reuse. Linux-only guarantees and existing SIGKILL/escaped
descendant/kernel-stall limits still apply. Other OSes reject startup.

The SDK additions have not been published. Core temporarily uses
`replace github.com/dfmpd/dfmpd-sdk => ../SDK` for development. GOWORK=off checks
therefore use this sibling checkout, not a newly published version. Before
independent distribution, publish the SDK with authorization, pin its resolved
version, remove replace, and test a Core copy with no SDK checkout. Do not claim
that independent-clone acceptance has already passed for this development state.

`internal/library` routes discovery/information outside the playback worker.
Queue resolution prepares an intent token, resolves asynchronously relative to
Core controls, and commits only if still current. Source metadata supplies the
current observation; cross-provider matching/adoption policy remains future work.
HTTP delivery uses a generic loopback relay: system CA TLS verification, no
redirects, private opaque tokens, HEAD/Range forwarding and no upstream URL in
public state or mpv arguments. Successful replacement/stop retires old routes;
uncertain outcomes retain references until explicitly resolved or shutdown.

Player state observations and subscriptions are shared by CLI/MPRIS and other
clients. See player-api.md. Navidrome now provides all four information/source
categories. GUI configuration persistence, general discovery and automatic
restarts remain deferred.
