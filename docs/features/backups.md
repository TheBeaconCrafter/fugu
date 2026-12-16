# Scheduled backups (Fugu)

Fugu adds scheduled and manual **server backups** with retention, **backup
targets** (a local folder or a WebDAV share) and scheduled **panel backups**
(database + `config.json`), plus a job history. Everything is additive: the
upstream backup endpoints (`/api/servers/:id/backup...`) and the `backups`
table work as before, and nodes running upstream PufferPanel keep working with
fewer features (see [Upstream nodes](#upstream-nodes)).

## Web UI

- **Server → Backup tab**: the upstream list (create, restore, download,
  delete) stays as it was. With `server.backup.view` and a Fugu panel it adds
  a *Backup jobs* table (status, error or warnings, target, size, start,
  duration; restore for `restorable` jobs, polled while a job runs) with a
  *Back up now* button (`server.backup.create`), and a *Schedule* card
  (`server.backup.schedule` to edit): presets (hourly, every 6 h, daily,
  weekly, custom cron) with the next run times, time zone, retention, target
  picker, archive format, keep a copy on the node, stop the server, and
  console commands. Fields the node's capabilities rule out are disabled
  with a hint. Restores ask for confirmation and offer "stop the server
  first" only with `server.stop` + `server.start`.
- **`/backups`** (admin, sidebar entry with `backups.targets.view`): tabs
  *Targets* (table, add/edit dialog per type, password shown as "set" with
  a change button, test connection before or after saving, delete),
  *Panel backups* (`backups.panel`: schedule form, *Back up panel now*,
  recent panel backups with download) and *Job history* (all jobs, filter
  by kind and status, paged).

Components: `client/frontend/src/views/BackupAdmin.vue`,
`src/components/backup/*`, helpers with tests in `src/utils/backups.js`.

## Concepts

| Term | Meaning |
| --- | --- |
| **Target** | Where archives are uploaded: `local` (folder on the panel host) or `webdav`. Admin-managed. New types (S3, SFTP) implement `backup/target.Target` and register in `target.Types`. |
| **Policy** | Schedule + retention + options of one server (`scope: "server"`) or of the panel (`scope: "panel"`). There is at most one policy per server and one panel policy. A server without a stored policy reports a disabled default. |
| **Job** | One run: `server-backup`, `server-restore` or `panel-backup`. Jobs are the history and status API (running, success, failed with error, size, duration, target). |

A server backup always creates the archive on the node first (the upstream
mechanism, so it also shows up in the upstream backup list as
"Scheduled backup <date>" / "Backup <date>"). If the policy has a target the
archive is then streamed to the target, verified, and (with `keepLocal: false`)
removed from the node.

Archives on targets are stored as:

- `servers/<serverId>/<UTC timestamp>-<jobId>.<ext>` (server backups)
- `panel/<UTC timestamp>-<jobId>.tar.gz` (panel backups)

below the target's folder / `basePath`. Retention only ever deletes objects
with this name pattern, so other files on a share are safe.

## Scopes

| Scope | Kind | Grants |
| --- | --- | --- |
| `backups.targets.view` | global, admin | list/get targets and types |
| `backups.targets.edit` | global, admin | create/update/delete/test targets |
| `backups.panel` | global, admin | panel policy, run panel backups, download them, list **all** jobs |
| `server.backup.schedule` | server | edit the server's policy, list target names |
| `server.backup.view` (upstream) | server | read the server's policy, capabilities, jobs |
| `server.backup.create` (upstream) | server | run a backup now |
| `server.backup.restore` (upstream) | server | restore a job |

Extra checks on bodies (403 `ErrMissingScope` otherwise):

- Setting or changing `preCommand` / `postCommand` needs `server.console.send`.
- Switching `stopServer` on needs `server.stop` and `server.start`.
- Restoring with `stopServer: true` needs `server.stop` and `server.start`.

`admin` and `server.admin` imply everything as usual. Hide UI elements based
on these scopes (`server.hasScope('server.backup.schedule')` etc.).

## Endpoints

All bodies are JSON (max 64 KiB). Errors use the standard envelope
`{"error": {"msg", "code", "metadata"}}`. Common status codes: 400 validation
(`ErrFieldNotValid`, `ErrFieldRequired`, `ErrFieldNotBetween` with
`metadata.field`), 403 scope, 404 unknown id, 409 `ErrBackupJobRunning` /
`ErrBackupTargetInUse`, 410 `ErrBackupNotAvailable` (archive pruned/deleted).

JS client: `api.backup.*` (admin) and `api.server.*Backup*` / `server.*Backup*`
(per server), see `client/api/src/backups.js` and `client/api/src/servers.js`.

### Targets (admin)

| Method | Path | Scope | JS |
| --- | --- | --- | --- |
| GET | `/api/backups/types` | `backups.targets.view` | `backup.getTargetTypes()` |
| GET | `/api/backups/targets` | `backups.targets.view` | `backup.getTargets()` |
| POST | `/api/backups/targets` | `backups.targets.edit` | `backup.createTarget(data)` → 201 |
| GET | `/api/backups/targets/:id` | `backups.targets.view` | `backup.getTarget(id)` |
| PUT | `/api/backups/targets/:id` | `backups.targets.edit` | `backup.updateTarget(id, data)` |
| DELETE | `/api/backups/targets/:id` | `backups.targets.edit` | `backup.deleteTarget(id)` → 204, 409 if a policy uses it |
| POST | `/api/backups/targets/test` | `backups.targets.edit` | `backup.testNewTarget(data)` |
| POST | `/api/backups/targets/:id/test` | `backups.targets.edit` | `backup.testTarget(id, overlay?)` |

Target (response):

```json
{
  "id": 1, "name": "NAS", "type": "webdav",
  "config": {"url": "https://nas.example.com/remote.php/dav/files/fugu", "username": "fugu",
             "basePath": "fugu-backups", "insecureSkipVerify": false},
  "hasPassword": true, "verifyChecksum": false,
  "createdAt": "...", "updatedAt": "..."
}
```

Request: `{ "name", "type", "config", "password"?, "verifyChecksum"? }`.

- `config` per type: `local` → `{ "path": "/absolute/folder" }` (created if
  missing, not `/`); `webdav` → `{ "url" (http/https, no credentials, no query),
  "username", "basePath" (relative, segments of `[A-Za-z0-9._-]`), "insecureSkipVerify" }`.
  Unknown keys are dropped.
- **`password` is write-only**: never returned, stored AES-256-GCM encrypted
  with `panel.backups.secretKey`. On update, omit it (or `null`) to keep the
  stored password, send `""` to clear it. Show `hasPassword` as a
  "password set" hint with a "change" button.
- On update omitted fields keep their value; `type` cannot change.
- `verifyChecksum: true` downloads every upload again and compares the
  sha256 (slower, catches silent corruption). Size is always verified.
- Test endpoints return `200 {"ok": true}` or `200 {"ok": false, "error": "..."}`
  (they write, stat and delete a small probe file). The `:id` variant accepts
  unsaved changes as body, so an edit dialog can test before saving with the
  stored password.

### Panel backups (admin)

| Method | Path | Scope | JS |
| --- | --- | --- | --- |
| GET | `/api/backups/panel/policy` | `backups.panel` | `backup.getPanelPolicy()` |
| PUT | `/api/backups/panel/policy` | `backups.panel` | `backup.updatePanelPolicy(p)` |
| POST | `/api/backups/panel/run` | `backups.panel` | `backup.runPanelBackup()` → 202 job |
| GET | `/api/backups/jobs` | `backups.panel` | `backup.getJobs({kind, status, serverId, page, limit})` |
| GET | `/api/backups/jobs/:id` | `backups.panel` | `backup.getJob(id)` |
| GET | `/api/backups/jobs/:id/download` | `backups.panel` | `backup.getPanelBackupUrl(id)` / `backup.downloadPanelBackup(id)` (Blob) |

A panel backup is the same archive as `fugu backup create` without servers,
binaries and server backups: `config.json`, the database (sqlite snapshot via
`VACUUM INTO`, or JSONL export for MySQL/PostgreSQL), the SFTP host key. It
contains secrets, which is why everything here is admin-only. Without a target
it goes to `panel.backups.folder` (default `<data folder>/panel-backups`).
Restore it with `fugu backup restore` (see `docs/migration.md`).

The panel policy accepts the schedule/retention fields only: `stopServer`,
commands and formats other than `tar.gz` are rejected.

### Server backups

| Method | Path | Scope | JS (`api.server.X(id, ...)` / `server.X(...)`) |
| --- | --- | --- | --- |
| GET | `/api/servers/:id/backups/policy` | `server.backup.view` | `getBackupPolicy` |
| PUT | `/api/servers/:id/backups/policy` | `server.backup.schedule` | `updateBackupPolicy(policy)` |
| GET | `/api/servers/:id/backups/targets` | `server.backup.schedule` | `getBackupTargets` → `[{id, name, type}]` |
| GET | `/api/servers/:id/backups/capabilities` | `server.backup.view` | `getBackupCapabilities` |
| GET | `/api/servers/:id/backups/jobs` | `server.backup.view` | `getBackupJobs({kind, status, page, limit})` |
| POST | `/api/servers/:id/backups/jobs` | `server.backup.create` | `runBackupJob` → 202 job |
| GET | `/api/servers/:id/backups/jobs/:jobId` | `server.backup.view` | `getBackupJob(jobId)` |
| POST | `/api/servers/:id/backups/jobs/:jobId/restore` | `server.backup.restore` | `restoreBackupJob(jobId, {stopServer})` → 202 job |

### Policy

```json
{
  "scope": "server", "serverId": "ab12cd34",
  "enabled": true,
  "schedule": "0 4 * * *", "intervalMinutes": 0, "timezone": "Europe/Berlin",
  "keepLast": 7, "maxAgeDays": 30,
  "preCommand": "save-all", "postCommand": "", "commandDelaySeconds": 10,
  "stopServer": false, "format": "tar.zst",
  "targetId": 1, "keepLocal": false,
  "lastRunAt": "...", "nextRunAt": "2026-12-16T03:00:00Z"
}
```

- **PUT semantics**: the body is applied on top of the stored policy, so
  omitted fields keep their value. `lastRunAt` / `nextRunAt` / `scope` /
  `serverId` are read-only. The response is the saved policy with the new
  `nextRunAt` (UTC); show it in the user's timezone.
- **Schedule**: either `schedule` (5-field cron or `@hourly`, `@daily`,
  `@weekly`, `@monthly`, `@every 6h`; no seconds field, no `TZ=`) or
  `intervalMinutes` (5 … 525600) when `schedule` is empty. Suggested presets
  for the UI: hourly (`@hourly`), every 6 h (`intervalMinutes: 360`), daily at
  a chosen time (`M H * * *`), weekly (`M H * * D`), plus a "custom cron" field.
  `timezone` is an IANA name; empty means the panel host's timezone (cron only).
- **Retention**: `keepLast` (0 = unlimited, max 1000) and/or `maxAgeDays`
  (0 = unlimited, max 3650). Both apply: an archive is deleted when it is
  beyond the newest N **or** older than the age. The newest archive is never
  deleted, so a schedule that keeps failing never leaves you with nothing.
  Retention runs after every successful scheduled or manual run, on the target
  and on the node copies created by scheduled backups. Backups created through
  the upstream "create backup" button are never deleted by retention.
- **Commands**: `preCommand` is sent to the console when the server is
  running, then the job waits `commandDelaySeconds` (0 … 600, default 10).
  `postCommand` is sent after a live backup (e.g. `save-on`). Single line,
  max 1024 chars.
- **`stopServer`**: stop a running server for the backup and start it again
  afterwards. Without it, a running server is backed up live on Fugu nodes
  (files may change while archived — pair with `save-off`/`save-on` commands)
  and the job fails on upstream nodes.
- **`format`**: `tar.gz` (default, `""`), `tar.zst`, `tar.xz`, `tar.bz2`,
  `zip`, `tar`. Only Fugu nodes honour it (see capabilities).
- **`targetId`**: `null` keeps archives on the node only. `keepLocal: false`
  deletes the node copy after a verified upload (Fugu nodes only); the job is
  then restored from the target.

### Job

```json
{
  "id": 42, "kind": "server-backup", "trigger": "schedule", "serverId": "ab12cd34",
  "status": "success", "error": "", "warnings": ["upload needed 2 attempts"],
  "targetId": 1, "targetName": "NAS", "targetType": "webdav",
  "fileName": "0b5f…e11.tar.zst", "localBackupId": 17,
  "remoteKey": "servers/ab12cd34/20261215T030000Z-42.tar.zst", "pruned": false,
  "size": 123456789, "sha256": "…", "verified": true,
  "sourceJobId": null, "userId": null,
  "startedAt": "...", "finishedAt": "...", "durationMs": 81234,
  "restorable": true, "downloadable": false
}
```

- `status`: `running` → `success` | `failed` (`error` has the reason). Jobs
  that were running when the panel restarted become `failed` with
  "interrupted".
- `trigger`: `manual` or `schedule`. `userId` is the user who started a manual run.
- `warnings`: non-fatal problems (failed pre-command, upstream node
  limitations, retention errors). Show them on success too.
- `localBackupId` is the upstream `backups` row (node copy), `null` after it
  was removed. `remoteKey` + `pruned` describe the target copy.
- `restorable` (server backups) / `downloadable` (panel backups) tell the UI
  which buttons to show. Restore jobs carry `sourceJobId`.
- Lists are newest first: `{ "jobs": [...], "paging": {page, pageSize, maxSize, total} }`,
  `limit` 1 … 100 (default 20).
- POSTs that start work return **202** with the job in `running` state. Poll
  `GET …/jobs/:id` (every 2–5 s) until it is no longer running. Only one job
  per server (and one panel backup) runs at a time: a second start returns
  409 `ErrBackupJobRunning`.

### Restore

`POST /api/servers/:id/backups/jobs/:jobId/restore` with `{ "stopServer": bool }`.
The node copy is used when it still exists; otherwise the archive is
downloaded from the target, sent to the node, restored and removed again.
A running server without `stopServer` fails the job (`ErrServerRunning`).
Restoring **replaces all server files**: the UI must confirm this clearly.

### Many servers at once (network)

The network action `backup` (`POST /api/network/plan` / `/api/network/jobs`
with `{ "action": "backup", "request": { "selector": { … }, "all": false } }`)
starts the same server backup job for every selected member, with the
network job's concurrency, and waits for each one. Every server still uses its
own policy (target, format, stop-server, commands). Off-site snapshots of whole
folders are restic profiles, see `docs/features/network.md` ("Restic").

## Upstream nodes

`GET /api/servers/:id/backups/capabilities`:

```json
{ "fuguBackups": false, "formats": ["tar.gz"], "liveBackup": false,
  "remoteRestore": false, "deleteLocalAfterUpload": false,
  "reportsCompletion": false, "reachable": true }
```

Fugu nodes advertise `fugu-backups` in `GET /daemon/features` and add
`GET /daemon/server/:id/backup/status`, `PUT /daemon/server/:id/backup/upload`
and `?format=` / `?live=true` on `backup/create`. With an upstream node:

- the server must be stopped (or `stopServer` set), `format` is ignored
  (tar.gz), completion is detected from a stable archive size and the gzip
  stream is validated during the upload;
- archives always stay on the node (`keepLocal: false` adds a warning);
- restores only work from the node copy; restore completion is not reported
  (the job succeeds once the node accepted the restore, with a warning) and a
  server stopped for the restore is not restarted automatically.

The UI should read capabilities when showing the policy form and disable or
annotate format, live backup and "delete local copy" accordingly.
`reachable: false` means the node did not answer (show a warning, keep the form usable).

## Configuration (`config.json`, all optional)

| Key | Default | Meaning |
| --- | --- | --- |
| `panel.backups.secretKey` | generated on first start | Key for target passwords (64 hex chars, or any passphrase). Changing it makes stored passwords unreadable: jobs fail with "set the password again". |
| `panel.backups.folder` | `<data folder>/panel-backups` | Panel backups without a target. Excluded from panel backups. |
| `panel.backups.scheduler` | `true` | `false` disables scheduled runs (manual runs still work). |

The scheduler checks due policies every 30 seconds; a run missed while the
panel was down is started once on the next check.

## Security notes

- Target passwords are write-only and encrypted at rest; target configs never
  contain credentials (URLs with `user:pass@` are rejected).
- Object keys are validated (`[A-Za-z0-9._-]` segments, no `..`); the local
  target goes through `os.Root`, so neither keys nor symlinks escape its folder.
  Archive file names coming from nodes are validated the same way.
- Panel backups contain the session key, token signing key and OAuth client
  secrets; their endpoints are admin-only and archives are written with mode 0600.
- WebDAV URLs are admin-provided; the panel will connect to whatever host is
  configured (including internal hosts), which is why target management is
  admin-only.
