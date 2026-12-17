# Server Software tab (Fugu)

Owners of Minecraft servers can update their server software and plugins
from the server page, without the network screen and without knowing what a
catalog, a build or a jar is. The tab brings the network engine's software and
plugin actions (`docs/features/network.md`) to a single server:

- update the server software within its Minecraft version (Paper build 123 →
  130), or change to a newer Minecraft version after a plain warning about
  worlds and plugins;
- switch between Paper, Purpur and AdvancedSlimePaper (ASP), which run the
  same plugins and worlds, on the server's Minecraft version;
- see every plugin (mods on Fabric, Forge and NeoForge) with its update status,
  update one or all of them, update a held major release on purpose ("8.0 is a
  big update and may break things. Update anyway"), remove one, or search and
  install a new one (known plugins first, then Modrinth and Hangar);
- confirm every change in a dialog that lists what changes, with **Take a
  backup first** (on by default, needs `server.backup.create`) and **Restart
  now** / **Next restart** (the default is the next restart while players are
  online);
- follow the change, then keep it (**Looks good**, deletes the files kept for
  undo) or **Undo** it; recent changes are listed next to it.

Everything is additive: new routes, new scopes, one new migration that only
adds scopes. Nothing network-wide happens from this tab, and it works with
`panel.network.enable` off.

## Eligibility

The tab is shown when the user has `server.software.view` on the server and
`GET /api/servers/:id/software/status` answers `eligible: true`. Eligible
software: Paper, Spigot, Purpur, ASP, Folia, Velocity, BungeeCord, Waterfall,
Fabric, Forge, NeoForge. Detection reads the server's files the same way the
network screen does (a network member's software override wins). Answers are
cached for 10 minutes; servers whose template type is not Minecraft are
answered from the type without touching the node, and unreachable nodes are
not cached.

Software updates come from the download catalogs for Paper, Purpur, ASP
(InfernalSuite; builds matched by the jar's sha256), Folia, Velocity, Waterfall
and Fabric. Forge and NeoForge (installer) and Spigot
(BuildTools) show their plugins or mods but explain why the software itself
can't be updated here (`update.reason`: `installer`, `buildtools`; also
`unavailable` and `unknown-version`).

## Permissions

| Scope | Allows |
| --- | --- |
| `server.software.view` | the tab, the status, the software view and the history (`GET` routes) |
| `server.software.edit` | search, plan, apply, undo and "Looks good" |

- Owners: both scopes are part of the default scopes of a new server's
  owner. The migration `fugu-software-20261218-owner-scopes` adds them to the
  existing per-server permission rows of users that hold both
  `server.users.edit` and `server.files.edit` (the owner set); rows that would
  pass the 1000 character limit are skipped.
- Admins (`admin`, `server.admin`) have them like every other server scope.
- Users given access to a server: both scopes are part of the default access.
  The first time someone gets access (`PUT /api/servers/:id/user/:email`), they
  are added unless the request names either scope; a sharer who isn't an admin
  can only hand them out when they hold them. They can be turned off in the
  server's **Users** tab like every other scope. The migration
  `fugu-software-20261217-user-scopes` adds both to existing per-server rows
  with `server.view` that hold neither (rows with one of them were set by hand
  and are left alone).
- `backup: true` additionally needs `server.backup.create` (else 403
  `ErrServerSoftwareBackupDenied`); the dialog disables the switch then.

## API

All routes are under `/api/servers/:serverId/software`, resolved by the usual
server middleware, and only ever act on that server: request bodies are
decoded strictly (unknown fields such as `selector`, `servers` or `serverId`
are a 400), plans are built from a one-server inventory, and a plan step on
any other server is refused (`ErrOutOfScope`).

| Method | Path | Scope | Answer |
| --- | --- | --- | --- |
| GET | `/status` | view | `{ eligible, reason?, software?, version?, addons? }`; `reason` is `not-minecraft`, `unsupported` or `unreachable`; `addons` is `plugins` or `mods` |
| GET | `/` (`?search=false` skips the catalog search for unknown plugins) | view | the software view (below); 409 `ErrServerSoftwareUnsupported` when not eligible |
| GET | `/search?q=` | edit | `{ results: [{ name, description, author, downloads, iconUrl, plugin?, source?, installed }], warnings }` |
| POST | `/plan` | edit | the plan (below), changes nothing |
| POST | `/apply` | edit | 202 with the job (`network.JobView`); 409 `ErrServerSoftwareBusy` while a change of the server runs, 409 `ErrNetworkPlanChanged` when `planHash` no longer matches |
| GET | `/jobs?limit=10` | view | the newest jobs of the tab (max 50) |
| GET | `/jobs/:id` | view | one job with step logs |
| POST | `/jobs/:id/rollback` | edit | the job after the undo |
| POST | `/jobs/:id/finalize` | edit | `{ job, servers }`, the rollback files are deleted |

Only jobs of the actions `software-upgrade`, `plugin-update`,
`plugin-install` and `plugin-remove` whose every step is on this server are
listed or reachable here; other jobs answer 404 `ErrNetworkJobNotFound`.

### Request

```json
{
  "kind": "software | plugins | install | remove",
  "version": "1.21.5",          // software: target version, empty = newest of the current line
  "build": "7",                 // software: optional build
  "newMinecraft": true,         // software: allow another Minecraft line (never older)
  "software": "purpur",         // software: switch to paper, purpur or asp (from one of them), on the
                                //   installed Minecraft version unless "version" says otherwise
  "plugins": ["luckperms"],     // plugins: ids from the view, or
  "all": true,                  //   every plugin with an update
  "allowMajor": true,           // plugins: include held major releases
  "plugin": "chunky",           // install (registry key) / remove (plugin id)
  "source": { "source": "modrinth", "id": "swbUV1cr" }, // install from a search result (modrinth, hangar, github)
  "backup": true,               // back up the server first
  "restart": "now | next",      // restart right away, or let the next restart pick it up
  "planHash": "…"               // apply only: the hash of the reviewed plan
}
```

### Software view

```json
{
  "eligible": true, "software": "paper", "version": "26.3", "addons": "plugins",
  "serverId": "…", "name": "Survival", "build": "123", "jar": "paper.jar", "confidence": "high",
  "running": true, "players": 4, "detectedAt": "…", "checkedAt": "…", "busy": false, "warnings": [],
  "update": {
    "supported": true, "reason": "", "line": "26.3", "available": true,
    "latest": { "version": "26.3", "build": "130", "channel": "default" },
    "versions": [{ "version": "26.3", "line": "26.3", "stable": true }],
    "newer": [{ "version": "26.4", "line": "26.4", "stable": true }],
    "installedBuild": "",       // ASP: the build the installed jar's sha256 matches
    "switch": [{ "software": "purpur", "name": "Purpur", "version": "26.3", "build": "2400", "channel": "" }]
  },
  "plugins": [{
    "id": "viaversion", "name": "ViaVersion", "file": "ViaVersion.jar", "version": "5.2.1",
    "status": "held", "major": true, "latest": { "version": "8.0.1", "number": "8.0.1" },
    "target": null, "message": "", "source": { "source": "modrinth", "id": "…" }, "known": true
  }],
  "updates": 2, "held": 1,
  "jobs": [ /* network.JobView, newest first */ ]
}
```

`update.switch` lists the software the server can switch to (Paper, Purpur
and ASP, the ones with a build for its Minecraft version). A switch replaces the
jar like an update and keeps plugins, worlds and settings; when the server's
install steps download the old software, the plan says that a reinstall brings
it back.

Plugin `status`: `update`, `held` (only a major release is newer),
`current`, `unknown`/`unresolved` (no certain download source), `none`,
`error` (unreadable jar or failed lookup).

### Plan

```json
{
  "kind": "plugins", "action": "plugin-update", "hash": "…",
  "items": [{ "change": "update", "name": "LuckPerms", "from": "5.4.141", "to": "5.4.145", "nextRestart": true }],
  "skipped": [{ "change": "update", "name": "ViaVersion", "from": "5.2.1", "to": "8.0.1", "reason": "…" }],
  "nothing": false, "warnings": [], "notes": [], "backup": true, "restart": "next", "running": true,
  "summary": "Software: update LuckPerms to 5.4.145"
}
```

`change` is `software`, `update`, `upgrade`, `install` or `remove`. The
summary becomes the job's summary and the audit entry's detail.

## Audit log

`server.software.apply` (the whitelisted request fields, the summary and the
job id), `server.software.rollback` and `server.software.finalize` (job id,
deleted file count), all with the server as the target.

## Frontend

`client/frontend/src/components/server/Software.vue` with
`software/SoftwareConfirm.vue` and `software/PluginSearch.vue`; the logic
(labels, row states, requests, job states) lives in
`src/utils/serverSoftware.js` with vitest tests. The tab and the sidebar entry
(`SERVER_SECTIONS` in `utils/contextNav.js`) appear once the status call says
the server is eligible; `components/ui/Tabs.vue` picks up tabs that appear
after mounting and opens `#software` when the URL names it. Strings are in
`src/lang/en_US/software.json`.

Backend: `network/server_software.go` (status, view, plans, jobs, search),
`network/server_scope.go` (one-server inventory, `Env.Scope`),
`web/api/server_software.go`, tests in `network/server_software*_test.go`,
`database/software_scopes_migration_test.go` and
`web/tests/server_software_test.go`.
