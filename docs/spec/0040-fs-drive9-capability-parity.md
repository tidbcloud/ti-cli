# Filesystem Capability Parity With the Drive9 Companion

## Verification Status

Unit coverage (`internal/fs/describe_file_test.go`,
`internal/fs/events_test.go`, `internal/fs/tokenmgmt/service_test.go`) and the
black-box e2e surface are complete, and `go test ./...` / `go vet ./...` /
`make e2e` pass. Live verification is still pending: run `make live-e2e-fs` against
a deployment whose companion reports `file_type` / `btime` / `media`, grants the
rotation grace window, and whose admin API serves the change log, then record the
observed payloads here. Keep this spec outside `done/` until that evidence exists.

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
3. `ti fs list-file-system-events` reports one file system's change log newest
   first: the drive9 event types (`EventCreateFilesystem`,
   `EventUpdateFilesystemQuota`, `EventGenerateFilesystemToken`, ...), the
   recorded outcome (`started`, `succeeded`, `failed`, `cancelled`, `skipped`),
   the author, the one-line summary, the resource handle for sub-resource events
   (a token, an object namespace) and the recorded detail, with the server's
   `total` and `next_before_id` cursor.

## Motivation

`ti fs` is the product surface for TiDB Cloud Filesystem, and the companion is an
implementation detail the user never sees. When the companion reports more about a
file than `ti` renders, the capability exists but is unreachable: an agent that
needs a video's duration or a rotated token's grace window has to call Drive9
directly or run the companion by hand. Token rotation is the sharper case: without
a grace window every rotation invalidates the plaintext that a running mount or a
sandbox still holds. The change log is the same class of gap in the other
direction: "what happened to this file system" is server state that neither the
data plane nor the mount surfaces, so an operator or an agent has to leave `ti`
to read it.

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
- The refresh result always reports `grace_seconds` - the window the server
  granted, with zero meaning no window - so a script can tell "asked for grace and
  was granted none" from "did not ask"; `previous_expires_at` is present only when
  a window exists. `--dry-run` reports a `rotation_grace` check when a window is
  planned.
- `list-file-system-events` forwards `--type` (repeatable or comma-joined),
  `--status`, `--author`, `--author-contains`, `--start-time` / `--end-time`
  (inclusive RFC3339 bounds on `created_at`), `--limit` (0..200) and
  `--before-id`, and `--all` walks the cursor. `--status` and the time bounds
  are validated locally (including a start after end); `--type` is passed
  through so a newer server can record a type this release does not know.

### Where the change log is read

`describe-file` and the token rotation are companion work: the companion owns
`fs stat` and `POST /v1/tokens/refresh`, and `ti` renders what it returns. The
change log is different. It is an admin read (`/v1/admin/tenants/{id}/events`)
authorized by the TiDB Cloud key pair, and the companion runtime is bound to a
*selected* file system resource: its environment is derived from that resource
(`fscred.CompanionHome` requires a resource name, and the endpoint comes from the
resource's stored placement). The change log is addressed by `--file-system-id`
for any file system in the organization, including one this machine has never
mounted and has no credential for. Routing it through the companion would mean
inventing a synthetic resource namespace and endpoint for a read, so it joins the
control-plane family `ti` already speaks natively for `create-file-system`,
`list-file-systems` and `describe-file-system` (`internal/api/fs`, `/v1/admin/tenants`).
Nothing about the Drive9 capability is reimplemented: the server owns the event
vocabulary, the filters, `total` and the cursor; `ti` sends the documented query
parameters and renders the result on the shared output path.

## Non-goals

- No media probing in `ti`: the companion owns ffprobe and its caching.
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
- `TestListEventsForwardsTheFiltersAndDecodesTheLog`,
  `TestListEventsAllWalksTheCursor`, `TestListEventsRejectsANonAdvancingCursor`,
  `TestListEventsRequiresAFileSystem` and `TestListEventsEmptyLogRendersNoTable`
  pin the query parameters (including the time bounds), the credential headers,
  the cursor walk and both text shapes. The binary E2E test also covers the
  `--start-time` / `--end-time` flags and their local validation.
- The live fs suite rotates a scoped token with `--grace` and checks the reported
  window, plans the same window with `--dry-run`, and reads the change log for the
  test file system. It also checks a bounded 2000-01-01..2000-01-02 window is
  empty and a future start_time-only read is empty while the unbounded log on the
  same file system is non-empty, so a server that ignores either bound fails
  loudly.
