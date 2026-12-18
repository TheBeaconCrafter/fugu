# Time-limited server access

Access to a server can be shared for a limited time. When the time is up, the
panel removes the user's permission set for that server. Works for every
server type, not only Minecraft.

## In the UI

- **Server → Users**: the invite form has an **Access** choice next to the
  email: Permanent, 1 hour, 1 day, 7 days, 30 days or until a date. Each user
  row shows "Ends in 2 days" when the access ends (yellow within the last
  day). Open a user to see the exact end and **Change** it, including back
  to permanent.
- **Minecraft network → temporary server → countdown menu → Share access…**:
  email, what they can do (Watch, Run it, Manage) and for how long (Until
  teardown, 1 day, 7 days). "Until teardown" gives access without an end of
  its own: it goes with the server. A duration longer than the server's
  lifetime needs no end either, so none is stored.
- **Server list**: servers the network screen tears down carry a quiet
  "Temporary · ends in 3 hours" badge (or "ends when empty for 15 min",
  "teardown paused"), in the tiles and in the table. The badge only shows
  while `panel.network.enable` is on, since only then are servers torn down.

## API

All additions are optional fields, so upstream clients work as before.

`PUT /api/servers/{id}/user/{email}` (body `Permissions`):

```jsonc
{ "scopes": ["server.view"],
  "expiresAt": "2026-12-20T18:00:00Z", // access ends then, or
  "permanent": true }                  // remove the end
```

Without either field the end stays as it is, so changing scopes keeps it.
New access without `expiresAt` is permanent (a stale end left behind by an
upstream panel is dropped). `expiresAt` must be in the future (`400`) and at
most a year away (`400`).

Someone whose own access to the server ends can't share access that outlasts
theirs: new access without an end, or with a later end, ends with theirs, and
`permanent: true` is refused with `403 ErrNoPermission` (for their own access
too). Users with the global `admin` or `server.admin` scope have no such limit.

`GET /api/servers/{id}/user` returns `expiresAt` per user when the access ends.
`GET /api/servers/{id}?perms` returns the caller's own end in
`permissions.expiresAt`. Server views (`GET /api/servers`, `GET
/api/servers/{id}`) carry `temporary` (`expiresAt`, `emptyMinutes`, `paused`)
for temporary network servers.

## How it ends

The ends are stored in `fugu_server_access_expiries` (server, user, end, who
shared it; migration `fugu-access-20261218-expiry`). Every 30 seconds the
panel removes the access whose time is up: the user's permission set for the
server and any OAuth2 clients the user created for that server (with their
permission sets), then the row. It records the audit action
`server.user.expire` as a system action and sends the usual "removed from a
server" email. Removing a user from a server, deleting the server or deleting
the user also removes the end.

Upstream PufferPanel ignores the table, so time-limited access stays while
only an upstream panel runs and is removed once a Fugu panel runs again.
Open websocket or SFTP sessions are not cut off, the same as when access is
removed by hand.

## Backup limits

A server user can be limited in how many backups they keep and how much space
their backups take. Limits apply per user and per server, and only to the
backups that user starts (the manual backup form and "Run backup now"):
scheduled backups and backups made by other users don't count. Nobody but an
admin can change their own limits.

- **Server → Users**: open a user to see "No backup limit" or "Keeps up to 3
  backups, 2 GB in total" and **Change** it: the number of backups and the
  space in GB. An empty field means no limit.
- **Server → Backups**: a limited user sees their limit under the backup form.

A new backup is refused while the user already keeps their number of backups
(`400 ErrBackupUserLimitReached`), or while their backups take at least their
space limit (`400 ErrBackupStorageLimitReached`): the size of a backup isn't
known before it is made, so the last one may go over. Deleting a backup frees
its place. Only backups still on the node count; archives that a backup
schedule moved to a remote target and removed from the node don't. The sizes
come from the node when a backup starts, so a node that can't be reached
stops the backup with an error rather than letting it through.

`PUT /api/servers/{id}/user/{email}` takes `maxBackups` and
`maxBackupStorageMb` (a value sets the limit, `0` removes it, leaving the field
out keeps it; negative values are `400`). Changing your own limits is `403`
unless you have the global `admin` or `server.admin` scope.
`GET /api/servers/{id}/user` returns both per user when set, and
`GET /api/servers/{id}?perms` returns the caller's own in `permissions`.

The limits are stored in `fugu_server_user_limits` and who started which
backup in `fugu_backup_owners` (migration `fugu-limits-20261218-backups`).
Removing the user from the server, the access running out, or deleting the
server or the user removes the limits. Backups started with an API client
count for the client's owner. Upstream PufferPanel ignores both tables, so it
enforces no limits and records no owners for the backups it makes.

