# Metadata facets, adoption and original-file inspection

This is the implemented experimental connector-v2 / metadata-v1 contract. The
five architectural categories are Source, Playback, Metadata, Player, ConfigLang.
Artwork and Lyrics remain separate Go DTO packages, not separately advertised
categories in newly initialized first-party Navidrome connectors.

## Compatibility

`metadata.get` remains direct lookup using the owning Source reference.
Information operations under Metadata are `artwork_list`, `artwork_read` and
`lyrics_get`; their existing query/results/chunk limits are unchanged.
Core explicitly bridges legacy configured `artwork=1` / `lyrics=1` requirements
when these exact facets are present. Old plugins still use their old categories
and methods. Public `media.artwork`, `artwork.read` and `media.lyrics` are unchanged.
Do not infer a facet from executable name or metadata category version alone.

## Supplemental providers

Activate a Metadata inspector as a connector and configure, at daemon top level:

```toml
connectors = ["home", "videos", "file-info"]
metadata_providers = ["file-info"]
```

Provider order is explicit (at most eight). The Source's direct metadata is
preferred. Other configured providers fill missing basic fields, credits,
external IDs and one complete chapter set. Artist/credit lists and chapter
sets are adopted as units, never interleaved word-by-word or time-point-by-time-point.
Basic data and playback remain available if supplemental inspection fails.
This is exact-source resource inspection, not cross-service candidate search or
an assertion that similarly named tracks have the same recording/timeline.

`FileMetadata/dfmpd-metadata-file` is independent of mpv and Navidrome. It handles
FLAC STREAMINFO and Vorbis CHAPTER tags/credits. Source inspection is optional;
YTDLP does not claim original-file inspection. Built-in local Source has not yet
been given the external inspection contract, so this version's live Chapters
acceptance targets Navidrome. Embedded Artwork/CUESHEET/other formats and automatic
external-ID matching remain explicit future work.

## Private resource path

1. Core obtains `source.inspect {subject}` from the Source instance. This is a
   distinct operation from `source.resolve`, reusing only its private Descriptor
   DTO. Navidrome returns its original download endpoint, never a transcode URL.
2. Core issues a random loopback URL allowing one GET of the first 16 MiB. The
   route dies with the request context; Range/HEAD/replay are not allowed.
   Redirects are refused, upstream TLS verification is retained, and incoming
   clients cannot supply target URLs, headers or filesystem paths.
3. `metadata.inspect {subject,resource_url,max_bytes}` is sent only to the selected
   inspector. It receives no original URL, auth headers or password. It must not
   log the loopback URL either. Inspector responses cannot change the subject.
4. The route is revoked on every exit. Source leases hold one initialized session
   throughout the request; a concurrent registry change rejects cache/adoption.

The loopback URL is a temporary bearer capability, not a sandbox against trusted
same-user programs. The inspector reads at most the FLAC metadata prefix; Core
limits it even if an inspector tries to read the entire file. Source/provider
requests run outside the playback actor. Primary lookup has a three-second budget;
supplemental work shares six seconds under the ten-second public request budget.

## Results and current state

`media.metadata` returns the compatible observation wrapper, with new optional
`information_id`, `field_providers` and per-provider safe status. The compatible
`provider_instance` names the primary lookup; field_providers is authoritative
for the origin of merged fields. observed_at is the host query observation time. `document` adds
`chapters`, `credits` and `evaluated` facets. The host supplies provenance; original
URLs and decoded audio never enter this public object. Public output is bounded
at 48 KiB before framing. At most 16 subjects are cached for five minutes; copies
are returned, not shared mutable data. Errors are not presented as empty chapters.

The daemon observes its own current-state stream, fetches metadata asynchronously
and adopts only when identity, playback generation and Source registry revision
still match. `information_revision` advances independently of playback generation;
`source_revision` identifies the registry epoch. The snapshot keeps basic adopted
metadata only; larger details remain separate queries. Refreshing never reloads,
starts, retries or seeks the media.

```sh
dfmpc metadata
dfmpc metadata --refresh
dfmpc chapters
dfmpc chapters --refresh
dfmpc chapter 2
```

`media.chapters {subject?,refresh?}` returns subject/information_id/chapters/provider
and state `value`, `empty`, `unsupported` or `unavailable`. `empty` means an evaluated
chapter facet had no chapters; absence of support is different. Chapter numbers
in the CLI are one-based. `chapter N` captures boot_id/generation, retrieves that
subject's chapters and sends guarded `player.set_position`. A track change rejects
it instead of seeking the new track.

Limits: 128 chapters with finite increasing starts/nonoverlapping ends, 256 bytes
per chapter title, 64 credits. Lyrics preserve parallel main/pronunciation/
translation layers, per-layer languages, independent line alignment, agents and
UTF-8-inclusive karaoke offsets. Full lyric text remains the 2 MiB chunked API,
not the state stream. GUI highlighting stays in the client.

Remote mutation of the same Source ID is not an immutable file-version guarantee.
Cache TTL and explicit refresh limit stale information, but a server replacing a
file between inspection and playback cannot always be detected with its API.
Different releases/accounts are never automatically merged. Missing source
bytes or unsupported formats must not cause fallback to mpv chapter extraction.

## Verified

Free Stuff EP from the authorized test server supplied 12 chapters via this
independent inspector. Real-server E2E covered guarded chapter navigation,
explicit refresh without generation change, Lyrics/Artwork and normal transport.
Fixture/race tests cover invalid/truncated FLAC, empty/invalid chapter sets,
UTF-8 karaoke, one-use/bounded resources and stale adoption rejection.

Source discovery lists only Source-capable/configured Source instances; connector.list includes information-only providers.
