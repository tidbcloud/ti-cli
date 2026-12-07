# Filesystem Capability Parity With the Drive9 Companion

## Verification Status

Unit coverage (`internal/fs/describe_file_test.go`,
`internal/fs/tokenmgmt/service_test.go`) and the fake-companion e2e surface are
complete, and `go test ./...` / `go vet ./...` pass. Live verification is still
pending: run `make live-e2e-fs` against a deployment whose companion reports
`file_type` / `btime` / `media` and grants the rotation grace window, then record
the observed payloads here. Keep this spec outside `done/` until that evidence
exists.

## Goal

The bundled `ti-drive9` companion gained two capabilities that `ti` currently
drops. `ti fs` must surface them, without adding its own probing, storage, or
control-plane logic:

1. `ti fs describe-file` (alias `ti fs stat`) reports the coarse
   `file_type` classification, the dentry `btime`, and, for image / audio /
   video files, the probe metadata the companion computes: container, format,
   duration, container start/end, width/height, resolution, aspect ratio, frame
   rate, bit rate, `has_video` / `has_audio`, and one entry per track with its
   codec, profile, language, dimensions, frame rate, sample rate, channels, bit
   rate and frame count. The JSON keys are the companion's, so a `--query` on
   `media.container` or `media.streams[].codec` works unchanged.
2. `ti fs refresh-file-system-token --grace DURATION` asks the server to keep the
   superseded token authenticating for a bounded window, so a live mount or a
   long-running process that still holds the old plaintext survives the rotation.
   The result reports the window the server actually granted (it clamps the
   request to the replaced token's own remaining lifetime) and when that window
   closes.

## Motivation

`ti fs` is the product surface for TiDB Cloud Filesystem, and the companion is an
implementation detail the user never sees. When the companion reports more about a
file than `ti` renders, the capability exists but is unreachable: an agent that
needs a video's duration or a rotated token's grace window has to call Drive9
directly or run the companion by hand. Token rotation is the sharper case: without
a grace window every rotation invalidates the plaintext that a running mount or a
sandbox still holds.

## Contract

- `describe-file` JSON adds `file_type`, `btime` (Unix seconds) and `media` to the
  existing payload. All three are optional: an older companion omits them, and the
  text rendering then stays byte-identical to today's. Measured media values are
  pointers so "the container did not report it" stays distinguishable from a real
  zero.
- The text rendering keeps the existing lines and appends `File type:`,
  `Created:`, a one-line `Media:` summary (container, resolution, aspect ratio,
  duration, frame rate, bit rate) and a `Tracks:` line naming each track, plus
  `Probe type:` when the probe concluded a different kind than the stored content
  type.
- Refresh sends `grace_seconds` (0..86400) only when `--grace` was given; omitting
  the flag keeps the previous request byte-for-byte, which the server reads as
  immediate revocation. A window above 24h, a negative window, or a sub-second
  window is refused locally with `fs.token_grace_invalid`.
- The refresh result adds `grace_seconds` and `previous_expires_at`, both empty
  when no grace was requested, and `--dry-run` reports a `rotation_grace` check
  when a window is planned.

## Non-goals

- No media probing in `ti`: the companion owns ffprobe and its caching.
- No new command. The filesystem change log is an admin/control-plane read with
  its own surface, and it is not part of this parity change.
- No change to the companion capability check in `internal/drive9cap`: both
  capabilities are additive fields/flags, not a new required command or mount
  option.

## Acceptance

- `TestDescribeFileResultCarriesDrive9MediaMetadata` and
  `TestDescribeFileResultWithoutMediaKeepsTheLegacyOutput` pin the mapping, the
  JSON keys and both text shapes.
- `TestRefreshSendsAndEchoesTheRotationGrace`,
  `TestRefreshWithoutGraceKeepsTheLegacyRequest` and `TestRefreshGraceValidation`
  pin the request field, the echoed window and the local bounds.
- The live fs suite rotates a scoped token with `--grace` and checks the reported
  window, and plans the same window with `--dry-run`.
