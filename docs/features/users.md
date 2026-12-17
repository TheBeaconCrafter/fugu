# User management and audit log

Fugu adds account status, login tracking, session and OAuth2 client
management, admin security actions, permission roles, a server access
overview, an extended user list and an audit log. Everything here is
**additive**: the upstream endpoints (`/api/users`, `/api/self`, `/auth/*`,
`/oauth2/token`) keep their shapes, and the new data lives in new tables
(`user_security`, `session_infos`, `roles`, `user_roles`, `user_tokens`,
`audit_logs`, migrations `fugu-users-20261215-security-tables` and
`fugu-audit-20261215-audit-log`). An upstream PufferPanel pointed at the same
database ignores them.

This page is the API reference for the UI. The JS client methods are in
`client/api/src` (`api.user.*`, `api.self.*`, `api.auth.*`, `api.role.*`,
`api.audit.*`).

## Scopes

New global scopes. None is granted by default; `admin` implies all of them.

| Scope | Allows |
| --- | --- |
| `users.status.edit` | suspend, lock and reactivate users |
| `users.security.edit` | force a password change, reset 2FA, send invite and password reset emails |
| `users.sessions.view` | list other users' sessions and OAuth2 clients |
| `users.sessions.edit` | revoke other users' sessions and OAuth2 clients |
| `users.roles.view` | list roles |
| `users.roles.edit` | create, edit, delete roles |
| `audit.view` | read the audit log |

Existing scopes reused: `users.info.search` (extended list), `users.info.view`
(details, bulk endpoint entry), `users.info.edit` (bulk delete),
`users.perms.view` (server access overview), `users.perms.edit` (apply/remove
roles, bulk scope changes), `login` (own sessions, scope list).

**Safety rules** (enforced server-side, shown by the UI as errors):

- You cannot suspend, lock or delete your own account (`ErrCannotModifySelf`, 400).
- No action may leave the panel without an active admin: suspending, locking,
  deleting or demoting the last active holder of `admin` fails with
  `ErrLastAdmin` (409). This also applies to the upstream `DELETE /api/users/:id`
  and `PUT /api/users/:id/perms`.
- A non-admin may not run account actions (status, security, sessions,
  clients, delete) on an admin's account (`ErrNoPermission`, 403).
- Non-admin editors only grant scopes they hold themselves (same rule as the
  upstream permission editor), also when applying roles.

## Account status

`status` is `active`, `suspended` or `locked`.

- **suspended**: cannot log in (password, OTP, passkey, SFTP, OAuth2 client
  credentials); every existing session and token is rejected at once (401).
- **locked** (manual, by an admin): same effect as suspended.
- **locked** (automatic): after `panel.security.lockoutAttempts` failed logins
  in a row (0 = off, the default) the account is locked for
  `panel.security.lockoutMinutes` (default 15). Only new logins are refused,
  existing sessions keep working (so a password guesser cannot kick a user
  out). `lockedUntil` is set; after it passes the account is active again.

Login responses for a blocked account with the *correct* password are 403
with `ErrAccountSuspended` / `ErrAccountLocked`. A wrong password always gives
the upstream 400 `ErrInvalidCredentials`, so the status is never revealed to
someone guessing.

## Endpoints

All paths are relative to the panel. Request/response bodies are JSON.
Errors use the upstream envelope `{"error": {"code", "msg", "metadata"}}`.

### Extended user list

`GET /api/users/details` (`users.info.search`)

Query parameters (all optional):

| Param | Meaning |
| --- | --- |
| `q` | username or email contains (literal) |
| `username`, `email` | `*` wildcards, like `/api/users` |
| `status` | `active`, `suspended`, `locked` |
| `role` | role ID |
| `admin` | `true` / `false` |
| `lastLoginAfter`, `lastLoginBefore` | RFC 3339 |
| `neverLoggedIn` | `true` / `false` |
| `sort` | `id` (default), `username`, `email`, `createdAt`, `lastLogin`, `status` |
| `order` | `asc` (default) / `desc` |
| `page`, `limit` | paging (default 20, max 100) |

Invalid values answer 400 (`ErrInvalidField` with `metadata.field`).

Response:

```json
{
  "users": [UserDetails],
  "paging": {"page": 1, "pageSize": 20, "maxSize": 100, "total": 3}
}
```

`UserDetails`:

```json
{
  "id": 4, "username": "alice", "email": "alice@example.com",
  "otpActive": false, "allowPasswordlessLogin": false, "passkeyCount": 1,
  "status": "active", "statusReason": "", "statusChangedAt": null,
  "lockedUntil": null, "passwordResetRequired": false, "failedLoginCount": 0,
  "lastLoginAt": "2026-12-15T10:00:00Z", "lastLoginIp": "192.0.2.4",
  "createdAt": "...", "updatedAt": "...",
  "admin": false,
  "roles": [{"id": 1, "name": "Operators"}],
  "avatar": {"source": "upload", "url": "/api/users/4/avatar?v=1f2e3d4c5b6a7980"}
}
```

`avatar` (optional) says which picture to show, so a list needs no request
per user: `source` is `upload` (`url` is the cacheable picture URL),
`gravatar` (`url` is the Gravatar URL with `d=404`, so a missing Gravatar
fails and the UI shows initials) or `initials` (no `url`). See
[profile-settings.md](profile-settings.md#avatar-in-lists). The same object
is on the server user list (`GET /api/servers/:id/user`, field `avatar`) and
on audit entries (`actorAvatar`, user actors that still exist).

`GET /api/users/:id/details` (`users.info.view`) returns one `UserDetails`.

### Status

`PUT /api/users/:id/status` (`users.status.edit`)
body `{"status": "suspended", "reason": "optional, max 500 chars"}` → 204.
Setting `active` clears the reason, the lockout and the failure counter.

### Security actions (`users.security.edit`)

- `PUT /api/users/:id/password-reset-required` body `{"required": true}` → 204.
  While set, the user's browser sessions may only call `GET/PUT /api/self`,
  `GET /api/userSettings` and `/auth/*`; everything else answers 403
  `ErrPasswordChangeRequired`. The login response carries
  `"passwordChangeRequired": true` (the JS client exposes
  `api.auth.isPasswordChangeRequired()`). Changing the password through
  `PUT /api/self` (needs `self.edit`) or a reset link clears the flag. For
  users without `self.edit`, send a password reset email instead.
- `POST /api/users/:id/password-reset` body (optional) `{"returnLink": false}`
  emails a single-use link valid 24 h.
- `POST /api/users/:id/invite` same body, link valid 7 days (`invite=1` in
  the link). Resending invalidates older links of the same kind.

  Response for both: `{"sent": true, "expiresAt": "...", "link": "...", "error": "..."}`.
  `link` is only present with `returnLink: true` (for copying when email is
  not set up); then a failed send still answers 200 with `sent: false` and
  `error` set to the error code. Without `returnLink`, a failed send is an
  error response (400 `ErrEmailNotConfigured` or 500).
- `POST /api/users/:id/2fa/reset` body (optional) `{"otp": true, "passkeys": true}`
  removes OTP (with recovery codes) and/or all passkeys → 204.

The link points at `<panel.settings.masterUrl>/auth/reset-password?token=...`
(plus `&invite=1`). **The UI needs a page there** that:

1. `POST /auth/password-reset/check` `{"token"}` → `{"valid", "purpose": "reset"|"invite", "email", "expiresAt"}`
   (always 200; `valid: false` for unknown, used or expired tokens),
2. `POST /auth/password-reset` `{"token", "password"}` → 204, or 400
   `ErrPasswordRequirements` (the token is *not* used up then) / 400
   `ErrTokenInvalid`. On success every session of the user ends; send the
   user to the login page.

JS: `api.auth.checkPasswordResetToken(token)`, `api.auth.completePasswordReset(token, password)`.

### Sessions and OAuth2 clients

Own account (`login`):

- `GET /api/self/sessions` → `[Session]`
- `DELETE /api/self/sessions` → 204, ends all other sessions
- `DELETE /api/self/sessions/:sessionId` → 204 / 404

Own OAuth2 clients stay on the upstream `/api/self/oauth2` endpoints.

Other users:

- `GET /api/users/:id/sessions` (`users.sessions.view`) → `[Session]`
- `DELETE /api/users/:id/sessions` (`users.sessions.edit`) → 204 (the caller's own session is kept)
- `DELETE /api/users/:id/sessions/:sessionId` (`users.sessions.edit`) → 204 / 404
- `GET /api/users/:id/clients` (`users.sessions.view`) → `[{"clientId", "name", "description", "serverId"?}]`
- `DELETE /api/users/:id/clients/:clientId` (`users.sessions.edit`) → 204;
  deletes the client, its permissions and its tokens

`Session`:

```json
{"id": 12, "createdAt": "...", "expiresAt": "...", "ip": "192.0.2.4",
 "userAgent": "Mozilla/...", "clientId": "abc", "clientName": "CI", "current": true}
```

`createdAt`, `ip` and `userAgent` are missing for sessions created by code
paths without origin tracking (e.g. SFTP logins). `clientId`/`clientName` are
set for OAuth2 client tokens. `current` marks the session making the request.

### Deleting a user and transferring their servers

Upstream `DELETE /api/users/:id` drops the user's server access with the
account. Fugu adds an optional query parameter:

`DELETE /api/users/:id?transferTo=<userId>` (`users.info.edit` **and**
`users.perms.edit`) → 204.

In one transaction, every per-server permission set of the user moves to
`transferTo` (where that user already has access to the server, the scopes
are merged), then the user is deleted as usual. Global scopes, OAuth2 clients
and their permissions are not moved. Either everything happens or nothing
does.

- Without `transferTo` the endpoint behaves exactly as upstream.
- `transferTo` that is not a number, `0`, an unknown user or the user being
  deleted: 400 `ErrInvalidField` (`metadata.field` = `transferTo`).
- Missing `users.perms.edit`: 403 `ErrMissingScope`.
- The safety rules apply (own account, last admin, admin target).
- A non-admin may only move scopes they hold themselves on that server
  (globally or on the server), else 403 `ErrNoPermission` and nothing changes.
- Audit: `user.servers.transfer` (target: the deleted user, details `to`,
  `toName`, `servers`) and `user.delete` (details add `transferTo`,
  `serverCount`).

Bulk delete takes the same option as `transferTo` in the body (see below).
The UI shows the servers to move from `GET /api/users/:id/servers`.

### Server access overview

`GET /api/users/:id/servers` (`users.perms.view`):

```json
{
  "admin": false,
  "allServers": false,
  "globalScopes": ["login", "server.create"],
  "servers": [{"serverId": "ab12cd34", "serverName": "Survival", "nodeId": 1,
               "nodeName": "node-1", "scopes": ["server.view", "server.console"]}]
}
```

`allServers` is true for `admin` or global `server.admin`; the UI should then
say "all servers" instead of (only) listing `servers`.

### Roles

A role is a named set of **global** scopes. Applying a role copies its scopes
into the user's global permissions, so the upstream permission model keeps
working; the assignment is only remembered for display, filtering and removal.
Editing a role does not change users who already received it (re-apply it).

- `GET /api/roles` (`users.roles.view`) → `[Role]`
- `GET /api/roles/:roleId` (`users.roles.view`) → `Role`
- `POST /api/roles` (`users.roles.edit`) body `{"name", "description", "scopes": ["login", ...]}` → `Role`
- `PUT /api/roles/:roleId` (`users.roles.edit`) same body → `Role`
- `DELETE /api/roles/:roleId` (`users.roles.edit`) → 204 (users keep their scopes)
- `PUT /api/users/:id/roles` (`users.perms.edit`) body `{"roleIds": [1, 2], "mode": "merge"|"replace"}` → 204.
  `merge` adds the roles' scopes; `replace` makes the union of the roles'
  scopes the user's only global scopes and drops other assignments.
- `DELETE /api/users/:id/roles/:roleId` (`users.perms.edit`) → 204; removes the
  scopes only this role granted among the user's roles.
- `GET /api/scopes` (`login`) → `[{"value": "server.view", "forServer": true}, ...]`,
  every scope the panel knows, for role and permission editors.

`Role`: `{"id", "name", "description", "scopes": [...], "userCount", "createdAt", "updatedAt"}`.
Errors: `ErrRoleExists` (400, duplicate name), `ErrUnknownScope` (400,
`metadata.scope`), `ErrFieldRequired`/`ErrFieldLength` (name 1–100 chars,
description max 1000).

### Bulk actions

`POST /api/users/bulk` (`users.info.view` plus the scope of the action):

```json
{"action": "suspend", "userIds": [3, 4], "reason": "...",
 "roleIds": [1], "mode": "merge", "scopes": ["nodes.view"]}
```

| action | needs | uses |
| --- | --- | --- |
| `suspend`, `lock`, `activate` | `users.status.edit` | `reason` |
| `delete` | `users.info.edit` (plus `users.perms.edit` with `transferTo`) | `transferTo` (optional) |
| `assignRoles` | `users.perms.edit` | `roleIds`, `mode` |
| `addScopes`, `removeScopes` | `users.perms.edit` | `scopes` |
| `revokeSessions` | `users.sessions.edit` | |
| `requirePasswordReset` | `users.security.edit` | |

Max 500 users per call. Arguments are validated before any user is touched
(400). `transferTo` is only accepted with `delete`, and must not be one of
`userIds`; each user's servers then move to it as described above. The
answer is 200 with a result per user; the safety rules apply per
entry:

```json
{"results": [{"id": 3, "ok": true}, {"id": 1, "ok": false, "error": {"code": "ErrCannotModifySelf", "msg": "..."}}],
 "succeeded": 1, "failed": 1}
```

### Audit log

`GET /api/audit` (`audit.view`), newest first. Query parameters (optional):
`actor` (user ID), `actorType` (`user`, `client`, `system`, `anonymous`),
`client` (OAuth2 client ID), `action` (exact, or prefix ending in `*`, e.g.
`user.*`), `targetType`, `targetId`, `ip`, `success` (`true`/`false`),
`q` (case-insensitive text search over action, actor, target, IP and
details; at most 200 characters), `since`, `until` (RFC 3339), `order`
(`desc` default / `asc`), `page`, `limit` (max 100). Entries recorded without
a target name get the target's current name in the response.

```json
{"entries": [AuditLogEntry], "paging": {...}}
```

`AuditLogEntry`:

```json
{"id": 1, "createdAt": "...", "actorType": "user"|"client"|"system"|"anonymous",
 "actorId": 1, "actorName": "admin", "actorClientId": "abc",
 "action": "user.status.change", "targetType": "user", "targetId": "4",
 "targetName": "alice", "ip": "192.0.2.4", "userAgent": "...", "success": true,
 "details": {"from": "active", "to": "suspended", "reason": "..."},
 "actorAvatar": {"source": "initials"}}
```

`GET /api/audit/actions` (`audit.view`) → distinct recorded action names, for
a filter dropdown.

`GET /api/audit/actors` (`audit.view`) → everyone who appears in the log, for
the "Who" filter: `[{"type": "user", "id": 1, "name": "admin"},
{"type": "client", "clientId": "abc", "name": "backup script"}]` (users show
their current username; at most 300).

`GET /api/audit/targets?type=&q=` (`audit.view`) → every target in the log,
for the "On" filter: `[{"type": "server", "id": "a1b2c3d4", "name": "Survival"}]`
(current name when the object still exists, else the recorded one; at most
300).

Recorded actions include: `auth.login`, `auth.login.failed`,
`oauth2.token.failed`, `user.create|update|delete`, `user.servers.transfer`,
`user.perms.change`,
`user.status.change`, `user.lock.auto`, `user.password.change|reset|require_reset|reset_email`,
`user.invite`, `user.2fa.reset`, `user.email.change`, `user.sessions.revoke`,
`user.session.revoke`, `user.client.revoke`, `user.roles.assign|remove`,
`user.bulk`, `auth.logout`, `auth.register`, `auth.sftp`, `auth.sftp.failed`,
`self.*` (profile, avatar, OTP, passkeys, passwordless, clients, sessions),
`role.create|update|delete`, `server.create|delete|rename|definition.edit|data.edit|flags.edit|user.edit|user.remove`,
`server.start|stop|restart|kill|reload|install`, `server.console.command`
(first 500 characters), `server.file.write|delete|move|archive|extract`,
`server.slug|banner|icon.change|remove`,
`automation.task.edit|delete|run`, `automation.create|update|delete|import|run|run.cancel`,
`backup.create|delete|restore`, `backup.target.*`, `backup.policy.update`,
`backup.panel.*`, `backup.job.run|restore`, `restic.*`,
`node.create|update|delete|deployment.view`,
`template.edit|delete|repo.create|repo.delete`, `network.*` (Minecraft
network), `settings.update` (keys only, never values).
`audit/labels_test.go` fails when a recorded action has no English label in
`client/frontend/src/lang/en_US/users.json`.

Retention: `panel.audit.retentionDays` (default 90, 0 = keep forever). A
background job prunes the log, expired sessions and spent reset/invite tokens
a minute after start and then every 6 hours.

### Recording from other features

```go
import "github.com/pufferpanel/pufferpanel/v3/audit"

// inside a request handler (actor, IP and user agent come from c):
audit.Record(c, audit.Entry{
    Action:     "backup.schedule.create",
    TargetType: audit.TargetServer,
    TargetId:   serverId,
    Details:    map[string]interface{}{"cron": spec},
})

// background jobs:
audit.RecordSystem(audit.Entry{Action: "automation.run", TargetType: audit.TargetAutomation, TargetId: id})

// whole route, recorded when the response status is < 400; put it before
// middleware.HasTransaction so it runs after the commit:
g.POST("/:serverId/thing", middleware.RequiresPermission(...), audit.OnSuccess("thing.do", audit.TargetServer, "serverId"), ...)

// more control: the target name is looked up before the handler runs (so a
// delete keeps it), Query/Params copy request values into details, Body reads
// selected request fields, Self targets the signed-in user and FromResponse
// takes the target from the created object in the response.
audit.Middleware(audit.Spec{
    Action: "server.file.move", TargetType: audit.TargetServer, TargetParam: "serverId",
    Params: []string{"filename"}, Body: audit.BodyFields("to", "overwrite"),
})
```

Never put secrets in `Details` (capped at 8 KiB). Write failures are logged
and never fail the request.

## Settings

New optional keys, editable through `/api/settings` (`settings.edit`):

| Key | Default | Meaning |
| --- | --- | --- |
| `panel.audit.retentionDays` | 90 | audit log retention in days, 0 = forever |
| `panel.security.lockoutAttempts` | 0 | failed logins before an automatic lockout, 0 = off |
| `panel.security.lockoutMinutes` | 15 | length of an automatic lockout |

## UX notes for the UI

- User list: columns username/email, status badge (with reason tooltip and
  `lockedUntil` for automatic locks), admin badge, roles, last login (time +
  IP), created. Filters map 1:1 to the query parameters; sort by clicking
  columns. Multi-select enables the bulk bar; show the per-user results
  (especially `ErrCannotModifySelf` / `ErrLastAdmin`) after a bulk action.
- User detail page tabs: profile (upstream edit), status (suspend/lock with
  reason, reactivate), security (force password change, send reset/invite
  with "copy link" when email is not configured, reset OTP / passkeys showing
  `otpActive` / `passkeyCount`), sessions and OAuth2 clients (revoke one /
  all), permissions (upstream editor + roles), server access, and an audit
  tab (`/api/audit?targetType=user&targetId=<id>`, and `actor=<id>` for what
  the user did).
- Hide actions the caller lacks the scope for (`api.auth.hasScope`) and
  disable status/delete actions on the caller's own row.
- Confirm destructive actions (suspend, delete, revoke all sessions, reset
  2FA). Suspending ends the user's sessions immediately.
- After login, if `api.auth.isPasswordChangeRequired()` (or any call fails
  with `ErrPasswordChangeRequired`), route to a forced "change password"
  screen that only offers the password form and logout.
- Account settings: a "sessions" section with `api.self.getSessions()`,
  highlighting `current`, with "log out other sessions".
- Settings page: retention and lockout fields under security.
- New error codes to translate: `ErrAccountSuspended`, `ErrAccountLocked`,
  `ErrPasswordChangeRequired`, `ErrCannotModifySelf`, `ErrLastAdmin`,
  `ErrInvalidUserStatus`, `ErrInvalidBulkAction`, `ErrRoleExists`,
  `ErrUnknownScope`, `ErrInvalidField`.
