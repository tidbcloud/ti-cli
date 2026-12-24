# Filesystem Backup and Restore

## Verification Status

Implementation and coverage are complete in this repository:
`internal/api/fs/admin_backup_test.go`, `internal/fs/backup_test.go`,
`internal/fs/backup_wait_test.go`, `TestFSBackupRestoreThroughBinary` and
`TestFSBackupWaitPollFailureThroughBinary` (black-box), and
`TestLiveFSBackupRestore` (registered in `make live-e2e-fs`). `make test`, `make e2e`, `go vet ./...` and
the cross-platform vet pass.

Live verification of the current contract is **pending**: it requires a
deployment whose admin API serves the restore endpoint that creates its target
(`POST /v1/admin/tenants/{id}/backups/{backup_id}/restore-jobs` with
`{project_id, display_name, label}` and a `target` file system with `api_key` in the response) and keeps a
deleted tenant's archive readable. The earlier staging run on 2026-12-11
verified the previous contract (a required existing target); it is not evidence
for this one. Keep this spec outside `done/` until the re-run is recorded here:
`make live-e2e-fs` against a deployment with `tidbcloud/fs#631`, plus one restore whose source file
system has already been deleted.

## Goal

`ti fs` must expose the per-file-system backup and restore lifecycle the admin
API already serves, without inventing a second archive format, a client-side
retention policy, or a local backup store:

1. `ti fs create-file-system-backup` queues a logical backup of one file system
   and, with `--wait`, follows it until it is restorable.
2. `ti fs list-file-system-backups` / `describe-file-system-backup` read the
   archive catalogue, with a created-at cursor for pagination.
3. `ti fs restore-file-system-backup` creates a file system from an archive.
   Restoring into a live file system has no correct answer, so the backend
   provisions a new file system and restores into it; the command stores the
   created file system's one-time owner token.
4. `ti fs list-file-system-restore-jobs` / `describe-file-system-restore-job`
   report the restore jobs of one archive, with the source and target file
   systems.
5. `ti fs describe-file-system-backup-setting` /
   `update-file-system-backup-setting` read and write the tenant-owned retention
   window that decides how long a new archive lives.
6. `ti fs delete-file-system-backup` removes an archive, requiring an explicit
   confirmation because deletion is irreversible.

## Motivation

A File System is the durable home of an agent workspace, and "take a backup
before the risky migration, restore it if the migration goes wrong" is a
product-level operation, not an operator-only one. Today the capability exists
server-side but is unreachable: an agent or a script has to call Drive9's admin
API directly with TiDB Cloud key pairs, reimplement pagination, guess when a
backup is restorable, and provision the restore target by hand - which also
loses the main recovery case, a file system that was already deleted. `ti` owns the credential handling, region
routing, output and error contracts for the rest of the file-system lifecycle,
so it should own these too.

The retention setting is the sharper case: without it, every file system is
forced onto one global window, or the caller reaches into the admin API to
change a file system's policy. Retention is a property of the file system: a
production workspace can be kept longer than a scratch one, and an
organization-level value must never silently override it.

## Scope

In scope:

- Nine control-plane commands under `ti fs`: create, list, describe and delete
  an archive; restore an archive; list and describe restore jobs; describe and
  update the backup setting.
- Local validation of file system, backup and restore IDs, the retention
  window, the pagination limit and the `--before` cursor, so a malformed request
  is a usage error instead of a server round trip.
- Restore target creation: the backend provisions the new file system and
  returns its one-time owner token, which the command stores in the selected
  profile. `--display-name`/`--label` are optional.
- `--wait` on backup creation and restore, with a fixed budget and a failure
  that keeps the job record.

Out of scope:

- A local or downloadable archive format. The archive lives in the tenant's
  object storage; `ti` never downloads it.
- Restoring into an existing file system, or merging an archive into live data.
  The API has no target parameter for it, and the CLI does not offer one.
- Organization-level retention, scheduled backups, or an automatic backup
  policy. The backup-setting response models retention as one named group so a
  policy can be added later as a sibling, but this release does not implement
  it.
- Reading the archive manifest or verifying its contents. The server verifies
  the restored tenant against the manifest before it is usable.

## User-Facing Commands

```text
ti fs create-file-system-backup --file-system-id <id> [--backup-name <name>] [--retention-days N] [--wait]
ti fs list-file-system-backups --file-system-id <id> [--limit N] [--before TS] [--all]
ti fs describe-file-system-backup --file-system-id <id> --backup-id <id>
ti fs delete-file-system-backup --file-system-id <id> --backup-id <id> --confirm-backup-id <id>
ti fs restore-file-system-backup --file-system-id <id> --backup-id <id> \
  [--project-id <id>] [--display-name <name>] [--label k=v]... [--wait]
ti fs list-file-system-restore-jobs --file-system-id <id> --backup-id <id>
ti fs describe-file-system-restore-job --file-system-id <id> --backup-id <id> --restore-id <id>
ti fs describe-file-system-backup-setting --file-system-id <id>
ti fs update-file-system-backup-setting --file-system-id <id> --retention-days N
```

Every command takes `--file-system-id` explicitly. These are control-plane
calls authorized with the TiDB Cloud public/private key pair; they do not read
or accept a file system token, and they are excluded from the `--fs-token` and
implicit-resource-selection flag families.

## Contract

### Backup creation

- `create-file-system-backup` sends `{}` by default to
  `POST /v1/admin/tenants/{file_system_id}/backups`. Optional fields are
  `backup_name` (trimmed, up to 128 characters without control characters)
  and `retention.days` (1–30 days for this backup only). The server generates
  `backup-YYYYMMDD-HHMMSS.sss` in UTC for missing or blank names and uses
  the file system setting when retention is omitted. Names can repeat.
- The response is `202 Accepted` with a queued archive. Without `--wait` the
  command prints that state and returns.
- `--wait` polls `GET /v1/admin/tenants/{id}/backups/{backup_id}` every 5
  seconds for up to 30 minutes. A `ready` or `materialized` archive is success
  and is reported in its final state. A `failed` archive is a command failure
  that still renders the archive record (JSON and text), so the caller sees
  `last_error` and the IDs. A spent budget is a timeout failure that reports the
  last observed status and the `describe-file-system-backup` command needed to
  inspect it. Waiting never deletes, retries or recreates an archive.

### Listing and pagination

- `list-file-system-backups` forwards `limit` (1-100; absent keeps the server
  default of 20) and `before` (an RFC3339 created-at cursor) only when given.
- The result is one page plus `next_before`, which is present only when a full
  page came back. `--before` accepts the previous page's `next_before` value.
- `--all` follows `next_before` until the last page and refuses a cursor that
  does not move strictly backwards, instead of reporting a partial list as
  complete. With `--all`, `next_before` is absent from the result.
- `--limit` is validated locally: an explicit value must be 1-100 (an omitted
  flag keeps the server default of 20, and an explicit `0` is refused rather
  than silently meaning "default"); `--before` is parsed locally as RFC3339
  with optional fractional seconds, so the exact `next_before` the text output
  prints can be passed back, and a malformed value is a usage error.

### Restore target

- `--project-id` selects the target in the same organization. The server
  authorizes both scopes. Omission inherits the caller's scope. An explicit
  zero requests an unlabelled target and requires organization scope.
- `POST .../restore-jobs` accepts optional `project_id`, `display_name`
  and `label`, and its response is the restore job with `source`
  and `target` file system objects (`tenant_id`, `display_name`) plus the
  target's one-time `api_key`. There is no existing-target mode, so a restore
  can never merge an archive into live metadata.
- The created file system is a normal tenant in the same organization. Its
  display name and labels are optional; without a name the backend assigns one.
  Names and labels are validated locally with the same rules as
  `create-file-system`, so a malformed metadata value is a usage error.
- The command stores the returned owner token in the selected profile. The
  created file system is restoring until the job finishes: like provisioning, it
  refuses reads and writes, so the token is unusable until the restore reports
  `ready`. If the local token write fails, the command warns, reports
  `target_credentials_stored: false`, and returns the token as
  `target_fs_token` - it is the only copy and cannot be read again.
- The source file system may be `active`, `read_only` or `deleted`. A deleted
  source keeps its archive and storage namespace, so "restore the backup of the
  file system I deleted" works; its backup-setting endpoints are not served.
- Before queueing the restore, the command reads the archive and refuses to
  proceed unless it is `ready` or `materialized`. Without `--wait` that is a
  failure; with `--wait` the command first follows the archive to a restorable
  state.
- The worker waits for a server-created target to reach `restoring` before it
  starts, so a restore accepted while the target is still provisioning is not
  failed by a startup race.
- A failed restore never deletes the created file system: the command keeps
  naming it, and deleting it is the caller's decision.
- A ready restore report includes the reminder: "If the original file system
  used its own AI provider, set it again. Until then, keyword search works, but
  semantic search may be unavailable or return incomplete results." The
  restored file system has its own AI provider
  configuration. A still-running restore reports the conditional reminder
  "Once the restore is ready, configure your original custom provider again.",
  and failed or rolled-back restores omit the search-availability advice while
  still reporting the kept target details.
- `--wait` polls the restore every 5 seconds for up to 30 minutes until `ready`,
  `failed` or `rolled_back`. A failed or rolled-back restore is a command
  failure that still renders the restore record, including the target.

### Deletion

- `delete-file-system-backup` requires `--confirm-backup-id` to repeat
  `--backup-id` exactly; the check happens before profile and credential
  loading. A mismatch or an empty confirmation is a usage error and makes no
  request.
- The server answers `204 No Content`; the command reports
  `status: deleted`.
- The server refuses to delete a `pending`, `snapshotting` or `materializing`
  archive and an archive with an active restore; the conflict message is
  surfaced unchanged. Deletion has no recovery period.

### Backup setting

- `describe-file-system-backup-setting` reads the effective setting: `days`, the
  window a backup created now gets.
- `update-file-system-backup-setting --retention-days N` accepts 1-30, refuses
  anything else locally, and applies only to backups created after the call. It
  never rewrites the retention of existing archives. The setting is written and
  read, not deleted: a caller that wants a different window sets one.

### Output

- Structured JSON is the default for every command; text rendering is available
  with `--output text`.
- Backup JSON carries `file_system_id`, `backup_id`, `backup_name`, `status`, `phase`,
  `snapshot_at`, `row_count`, `object_count`, `object_bytes`, `created_by`,
  `created_at`, `updated_at`, `expires_at`, `materialized_at` and `last_error`.
  The product calls the owner a file system even though the server field is
  `tenant_id`.
- Restore JSON carries `file_system_id` and `source_display_name` (the archive's
  file system), `backup_id`, `restore_id`, `target_file_system_id`,
  `target_display_name`, `status`, `phase`, `created_by`, `created_at`,
  `updated_at`, `completed_at` and `last_error`. A restore result adds
  `target_credentials_stored` and, only when the token could not be stored,
  `target_fs_token`.
- The backup setting JSON is `{file_system_id, retention: {days}}`.
- Text rendering pairs with the JSON: a detail block for one record, a tabwriter
  table for lists, and a footer that names the row count and the next-page
  cursor.
- `--query` applies after execution and before rendering, as on every other
  command.

### Dry run

Every mutating command supports `--dry-run`: create, delete, restore and update
the setting. Each plan validates local flags and credentials,
resolves the region, and reports a request summary plus checks
(`config_and_credentials`, `endpoint_selection`, `permission_requirement`,
`file_system_id`, and the command-specific `backup_id`, `delete_confirmation`,
`backup_name`, `backup_restorability`, `target_project_id`, `target_file_system`, `target_labels`,
`retention_window`, `post_create_wait`). A dry run never sends a request, and it does not create the
target file system. Read-only reads reject `--dry-run` as unknown, like the rest
of the CLI.

### Error handling

- Local validation failures are usage errors with exit code 2 and stable codes:
  `fs.missing_file_system_id`, `fs.invalid_file_system_id`,
  `fs.missing_backup_id`, `fs.invalid_backup_id`, `fs.missing_restore_id`,
  `fs.invalid_restore_id`, `fs.missing_backup_confirmation`,
  `fs.backup_confirmation_mismatch`, `fs.backup_limit_invalid`,
  `fs.backup_cursor_invalid`, `fs.backup_retention_invalid`, `fs.backup_name_invalid`,
  `fs.project_id_invalid`.
- A restore requested from an archive that is not `ready` or `materialized`
  is `fs.backup_not_restorable` and names the archive state.
- A missing nested resource keeps its own name: `fs.backup_not_found` for an
  archive, `fs.restore_not_found` for a restore, and `fs.backup_unavailable`
  when the collection itself is unreachable (the file system may not exist, or
  the control plane there may not serve backups).
- A server conflict keeps the server's sentence and becomes
  `fs.backup_conflict` with exit code 1 (for example "backup is snapshotting and
  cannot be deleted").
- A failed wait becomes `fs.operation_wait_timeout` /
  `fs.operation_wait_canceled`, and a failed job becomes `fs.backup_failed` /
  `fs.restore_failed`. All four carry the last observed record as their
  structured result; the archive wait nested inside a restore drops that
  archive payload by design, while the restore record keeps its target. A
  restore that created its target keeps `target_file_system_id` in that record.
- A failed poll while the job keeps running is `fs.backup_wait_failed` /
  `fs.restore_wait_failed`; the message names the created ID and the
  `describe` command, and the structured result is the created (or last
  observed) record.
- A create response without the created file system's one-time token is
  `fs.restore_token_missing`: the restore was accepted, so the message names the
  file system and the restore to inspect.

### Authentication and security

- The commands use only the profile's TiDB Cloud public/private key pair sent as
  `X-TiDBCloud-Public-Key` / `X-TiDBCloud-Private-Key`. They never send a tenant
  Bearer token, and they never read `TI_FS_TOKEN`.
- Backup, restore and target IDs are validated before use and never
  interpolated as raw path text; the shared client resolves a request path
  through its decoded form, so a value carrying a separator or a dot segment is
  refused instead of changing the path.
- A restored file system's owner token is stored with the same file mode and
  locking as `create-file-system`; it is only included in output when local
  storage failed.

## HTTP Contracts

| Method | Path | ti command |
|---|---|---|
| `POST` | `/v1/admin/tenants/{id}/backups` | `create-file-system-backup` |
| `GET` | `/v1/admin/tenants/{id}/backups?limit&before` | `list-file-system-backups` |
| `GET` | `/v1/admin/tenants/{id}/backups/{backup_id}` | `describe-file-system-backup` |
| `DELETE` | `/v1/admin/tenants/{id}/backups/{backup_id}` | `delete-file-system-backup` |
| `POST` | `/v1/admin/tenants/{id}/backups/{backup_id}/restore-jobs` | `restore-file-system-backup` |
| `GET` | `/v1/admin/tenants/{id}/backups/{backup_id}/restore-jobs` | `list-file-system-restore-jobs` |
| `GET` | `/v1/admin/tenants/{id}/backups/{backup_id}/restore-jobs/{restore_id}` | `describe-file-system-restore-job` |
| `GET` | `/v1/admin/tenants/{id}/backup-setting` | `describe-file-system-backup-setting` |
| `PUT` | `/v1/admin/tenants/{id}/backup-setting` | `update-file-system-backup-setting` |

The restore request body is `{"project_id": 200, "display_name": "<name>", "label": {...}}`. All
fields are optional, and the create response adds the target's one-time
`api_key`. The setting update body is `{"retention": {"days": <1-30>}}`. The
backup `DELETE` answers `204` with no body.

## Package Design

### `internal/api/fs`

`admin_backup.go` holds the wire types (`AdminBackup`, `AdminRestore`,
`AdminBackupSetting`, `AdminBackupRetention`) and the nine client methods. Every
method sends only the TiDB Cloud credential headers, reuses the shared client's
retry and redirect policy, and normalizes empty item slices so JSON output never
renders `null`. `adminPathSegment` validates every path segment before it is
used.

### `internal/fs`

`backup.go` holds the options and results, flag-independent validation, the
backup/restore/setting flows, and the mappers. `backup_wait.go` holds the wait
loops, the shared error mapping (`mapBackupError`), the create-retry advice
(`withCreateRetryAdvice`/`outcomeUnknown`), the poll classification and the
partial-result wrapper;
`backup_render.go` holds the text renderers and `backup_dryrun.go` the dry-run
plans. It reuses `adminTenantClient` for credentials and region resolution and
`adminClientAtEndpoint` to build the read/poll clients from the endpoint the
create already resolved, plus `storeCreatedFileSystemCredentials` for the token
the restore response returns.
It never provisions a tenant itself and never talks to the file system's data
plane.

### `internal/cli`

`fs_backup.go` registers the nine commands through `newControlPlaneCommand`, with
one static `authz.Permission` each and a dry-run handler on every mutating
command. Flag parsing lives in `fs*Options` helpers next to the commands.

### `internal/authz`

New permissions: `fs.backup.read`, `fs.backup.create`, `fs.backup.delete`,
`fs.restore.read`, `fs.restore.create`, `fs.backup_setting.read`,
`fs.backup_setting.update`, each mapped to its command path.

## Documentation

`README.md` gains a "Backup and restore" workflow section and the nine commands
in its reference block. `AGENTS.md` adds the commands to the implemented
inventory and records the product rules: the `--wait` budget, the restore target
forms and the retained-target failure, per-file-system retention, and the
delete confirmation. This spec is the requirement record.

## Testing

### API client tests (`internal/api/fs/admin_backup_test.go`)

- One round trip through all nine methods pins paths, query parameters, bodies,
  credential headers, absent tenant Bearer auth, `204` handling, optional
  timestamps, and cursor decoding.
- Invalid IDs (empty, whitespace, dot segments, separators, control characters)
  are refused with zero requests.

### Service tests (`internal/fs/backup_test.go`)

- Create: queued without `--wait`; polling to `ready`; `failed` keeps the record;
  timeout keeps the last state and names the inspection command.
- List: cursor walk via `--all`, page cursor, non-advancing cursor, flag
  validation.
- Describe/delete: missing archive naming, exact confirmation (zero requests),
  `204`, server conflict sentence.
- Restore: the created target and stored token; no poll without `--wait`; a
  non-restorable archive refused before queueing; waiting for a running archive;
  metadata usage errors; server conflict surfaced unchanged; failed and
  timed-out jobs keep the target in their structured result; the token returned
  when local storage fails; a response without a token rejected.
- Setting: default/set round trip and validation.
- Dry runs: request summary and check names for all four plans, zero requests.
- Rendering: detail blocks, tables, footers, and the created-target lines.
- Error mapping: nested-resource names and passthrough for transport errors.

### CLI and black-box tests

`e2e/fs_backup_test.go` drives the built binary against a stateful fake admin
API: create+wait, list pagination (`--limit`/`--before`/`--all`), describe,
delete gate and deletion, restore whose response names the created target
(asserting the CLI made no tenant-create request and stored the token, proven by
`describe-file-system`), the non-restorable archive guard, the setting
default/set, usage errors with zero requests, read-only `--dry-run`
rejection, all four dry-run plans, and a failed `create-file-system-backup
--wait` that keeps the pending record and the inspection command without queuing
a second archive.

### Live E2E

`TestLiveFSBackupRestore` (in `make live-e2e-fs`) reads and updates the backup
setting, creates an archive with `--wait`, describes and lists it, restores with
`--wait` (the backend creates the target), verifies the created target is active
with local credentials, lists and describes the restore, then deletes the
archive, confirms the archive is gone, and deletes only the
target file system it created. Re-run it against a deployment that serves the
current restore contract before moving this spec to `done/`.

## Dependencies and Portability

No new dependencies: the client uses `net/http`, `net/url`, `strconv` and
`time`; the service uses `text/tabwriter` and the existing packages. The code is
platform-independent and compiles on every platform the CLI targets.
