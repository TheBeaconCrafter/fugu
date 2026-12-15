# BeaconLabs integration

Fugu can add an optional **BeaconLabs** page for networks that run the
[BeaconLabsVelocity](https://github.com/TheBeaconCrafter/BeaconLabsVelocity)
proxy plugin (version 1.8.x, `velocity-plugin.json` id `beaconlabsvelocity`) on a
Velocity proxy managed by Fugu. The integration is **off by default**. An
admin turns it on in the panel settings, picks the Fugu server(s) that run the
proxy, and enters the plugin's MariaDB credentials.

This document is for the UI agents that will build the page. It has three
parts:

1. [How the plugin works](#1-the-plugin): every feature, and how Fugu can reach it.
2. [Feature map](#2-feature-map): each plugin feature, how Fugu covers it, and the endpoint.
3. [API reference](#3-api-reference): endpoints, payloads, scopes, errors and UX notes.

Backend code: `beaconlabs/` (store, console actions, config and log helpers),
`web/api/beaconlabs.go` (HTTP layer), `models/beaconlabs.go` +
`database/beaconlabs.go` (settings table, migration
`fugu-beaconlabs-20261215-settings`), `scopes/scopes.go` (scopes). JS client:
`client/api/src/beaconlabs.js` (`api.beaconlabs.*`). Tests:
`beaconlabs/*_test.go` (SQLite always, MariaDB when
`BEACONLABS_TEST_MYSQL_DSN` is set) and `web/contract/beaconlabs_test.go`.

---

## 1. The plugin

### 1.1 How Fugu can reach it

The plugin has **no REST API, no RCON and no web interface**. It exposes its
state in four places, and Fugu uses all four:

| Channel | What is there | How Fugu uses it |
| --- | --- | --- |
| **MariaDB/MySQL database** (`database.*` in `config.yml`, HikariCP, `jdbc:mariadb://host:port/db`) | Punishments, reports, whitelist, playtime, sessions, logins, IP history, legal acceptance, friends, player settings, profiles, anti-abuse IP cache and counters | Direct connection from the panel with the go-sql-driver (parameterized queries only). Read everything; write only where the plugin has no command (revoke/delete one punishment, reset legal acceptance) |
| **Proxy console** (Velocity console source has every permission) | All plugin commands | Validated actions are turned into one console line and sent through the upstream daemon console API (`POST /daemon/server/:id/console`). Output is collected from the console buffer |
| **Files in the proxy server folder** (`plugins/BeaconLabsVelocity/`) | `config.yml`, `punishments.yml`, `badwords.yml`, `servers.yml`, `abuse.yml`, per-player chat logs `logs/<uuid>.log` | Read and write through the upstream daemon file API, allowlisted names only, secrets redacted |
| **Console output and `logs/latest.log`** | log4j2 lines from logger `beaconlabsvelocity` | Filtered to the plugin's records (level, search, tail via console epoch) |

Plugin messaging channels (`beaconlabs:report_dialog`, `info_dialog`,
`ipinfo_dialog`, `punishments_dialog`, `friend_*`, `settings_dialog`,
`settings_update`, `server_info`, `visual_state`, `goto_tp`, `proxy_command`,
`protocol_version`, `protocol_request`) and Redis pub/sub (cross-proxy) are
between the proxy, backend servers and other proxies. Fugu does not join them;
it gets the same data from the database or by running the matching command.

Because everything goes through the **upstream daemon API**, a proxy server on
a remote upstream PufferPanel daemon works too. No daemon change is needed.

### 1.2 Database schema

Tables the plugin creates (verbatim DDL in
`beaconlabs/beaconlabstest/fixture.go`). Times are Unix milliseconds unless
noted.

| Table | Columns | Written by |
| --- | --- | --- |
| `punishments` | id, player_uuid, player_name, issuer_uuid, issuer_name, type (`ban`/`mute`/`kick`/`warn`), reason, duration (ms, `-1` or `0` = permanent), start_time, end_time (NULL = permanent; old rows may hold a `yyyyMMddHHmmss` timestamp number written by unban), active | PunishmentService |
| `player_reports` | id, reported_uuid/name, reporter_uuid/name, reason, server_name, report_time, status (`OPEN`/`IN_PROGRESS`/`RESOLVED`/`REJECTED`), handled_by, handled_by_name, resolution_note, resolution_time | ReportService |
| `proxy_whitelist` | id, player_uuid, player_name (unique), added_by, added_at | WhitelistService |
| `player_stats` | player_uuid, player_name, total_playtime (ms), first_join, last_seen, last_proxy (newer versions) | PlayerStatsService |
| `player_sessions` | id, player_uuid, start_time, end_time, duration | PlayerStatsService |
| `login_history` | id, player_uuid, timestamp | PlayerStatsService |
| `ip_history` | id, player_uuid, ip_address, timestamp, was_kicked (added later) | PlayerStatsService |
| `player_profiles` | uuid, username, last_seen | FriendService (name cache) |
| `friends` | id, player_uuid, friend_uuid, status (`pending`/`accepted`), created_at | FriendService |
| `player_settings` | uuid, setting_key, setting_value | PlayerSettingsService (`/settings`) |
| `legal_acceptance` | player_uuid, accepted_at | LegalService |
| `antibot_ip_cache` | ip_address, confidence_score, is_whitelisted, is_blacklisted, data_json (AbuseIPDB response), last_checked | AntiBotService |
| `antibot_api_usage` | usage_date (DATE), request_count | AntiBotService |
| `screening_passes` | id, player_uuid, ip_address, timestamp | ScreeningService |
| `force_screen` | player_uuid | ScreeningService (`/screen force`) |

Schema handling: the store reads `information_schema` (or
`pragma_table_info` on SQLite) once per connection, so **missing tables** (an
older plugin version, or a module that never ran) give `404
ErrBeaconLabsTableMissing` on the endpoints that need them, and optional
columns (`last_proxy`, `was_kicked`) are left out of queries when absent.
`active` is reported as stored (`storedActive`) and as effective (`active`:
stored active and not expired), because the plugin expires punishments lazily.

### 1.3 Every plugin feature

Grouped as in the plugin README, plus the features the README does not list
(anti-abuse, screening, limbo, friends, settings, F3 brand, GrimAC bridge,
`/ig`, `/pstats`, `/nicklist`, `/scb`).

**Core and MOTD.** MiniMessage MOTD (title, subtitle, per-host MOTDs
`motd.hosts`), max players and version line, maintenance MOTD, prefix and
legacy prefix, lobby server (`lobby-server`), limbo server (`limbo-server`),
`/labsvelocity` (version), custom F3 brand (`f3-brand`, CustomF3Brand
compatible), GrimAC/ViaVersion protocol bridge (`beaconlabs:protocol_version`,
automatic).

**Maintenance and whitelist.** `maintenance.enabled` with kick message and MOTD
override, bypass `beaconlabs.maintenance.bypass`; `/maintenance on|off`.
Proxy whitelist (`whitelist.enabled`, DB table) with bypass
`beaconlabs.whitelist.bypass`; `/proxywhitelist on|off|add|remove|list`.

**Punishments** (DB). `/ban`, `/mute` with durations (`30s`, `10m`, `2h`,
`7d`, `1mo`, `1y`, or permanent), `/kick`, `/warn <player> <reason-key>` using
`punishments.yml` `predefined-reasons` (each key maps to a type, duration and
reason, so warns escalate), `/unban`, `/unmute`, `/cpunish` (clear), history
`/punishments` / `/banlog`, `/info <player>`, ban broadcast and messages in
`punishments.yml`, bypass `beaconlabs.punish.ban.bypass`.

**Reports** (DB). `/report <player> [reason]` with cooldown
(`reports.cooldown-seconds`), staff notifications
(`beaconlabs.reports.notify`, cross-proxy), `/reports list|view|player|status`
with statuses OPEN, IN_PROGRESS, RESOLVED, REJECTED and a resolution note;
in-game dialog via `beaconlabs:report_dialog`.

**Legal (TOS/privacy)** (DB). Book GUI on first join (bundled PacketEvents),
optional enforced accept with kick timeout, `/legal`, `/legal accept`,
`/legal reset confirm` (everyone must accept again).

**Messaging and chat.** `/msg` (`/tell`, `/w`, `/whisper`, `/m`), `/reply`,
`/teamchat` (`/tc`), `/broadcast` (`/bc`), `/chatreport [player]` (uploads the
proxy-side chat log written by FileChatLogger to `plugins/BeaconLabsVelocity/logs/<uuid>.log`
to hst.sh / paste.md-5.net). Message privacy per player via `/settings`.

**Chat filter.** `badwords.yml` list, blocked messages and clickable staff
alerts (`beaconlabs.chatfilter.alert`).

**Server guard.** `servers.yml`: `default-action` ALLOW/BLOCK,
`always-allowed`, server to permission map; `beaconlabs.admin` bypass;
`/serverguard reload`.

**Navigation.** `/lobby` (`/l`, `/hub`), `/limbo`, `/joinme` (cooldown,
`joinme.*`), `/send <player|all|current> <server>`, `/goto <player>`.

**Player stats and info** (DB). Playtime tracking and `/playtime [player|top]`,
sessions, login history, IP history (`/ips`, `/ipinfo`), `/info`, `/ig`
(in-game info dialog), `/pstats` (network statistics), `/plist`, `/ping`,
`/proxies`.

**Friends and settings** (DB). `/friend add|accept|deny|remove|list` with
requests and notifications, `/settings` (message privacy and other per-player
toggles), `/nicklist`.

**Staff and admin.** `/staff` (`/team`, visual groups
`beaconlabs.visual.staff|mod|admin`), `/servermetrics` (`/sm`), `/skin`,
`/ente`, `/featherdebug on|off` (console).

**Anti-abuse** (`abuse.yml`, DB). Module toggle, defense mode
`normal|elevated|attack`, AbuseIPDB lookups with daily limit, block / force-ban
/ screening score thresholds, data-center and country screening, captcha
screening on the limbo/screening server with timeout, Discord webhook alerts,
`/aa whitelist|blacklist <ip|player> [true|false]`, `/aa history`,
`/aa requests`, `/aa status`, `/aa mode <mode>`, `/screen clean|force`,
`/scb` (screening bypass).

**Feather.** Server list background image (`feather/` folder), Discord Rich
Presence texts with placeholders, debug logging.

**Cross-proxy (Redis).** Shared secret, `proxy-id`, duplicate session
prevention (`allow-double-join`), `/proxy <id>` and `/proxies send` transfers
(1.20.5+ transfer packets, `public-hostname`), cross-proxy messaging, team
chat, reports, player lists.

---

## 2. Feature map

Legend: **DB-R** read from the database, **DB-W** written to the database,
**CMD** console command (action), **LIVE** read-only console query, **CFG**
config file read/write, **LOG** log view, **n/a** not reachable from a panel
(player-only or client-side).

| Plugin feature | Coverage | Endpoint(s) |
| --- | --- | --- |
| Dashboard numbers (players, logins, playtime, bans, mutes, reports, whitelist, legal, screening) | DB-R | `GET /metrics` |
| Plugin toggles (DB, maintenance, whitelist, legal, Feather, Redis, proxy id, lobby/limbo, abuse mode, predefined reasons) | CFG (parsed) | `GET /state` |
| Plugin version, online players, proxies, staff online, server metrics, anti-abuse status/requests | LIVE | `GET /live`, `GET /live/:query` |
| Player search, profile, playtime, first join, last seen, last proxy | DB-R | `GET /players`, `GET /players/:uuid`, `GET /lookup` |
| Sessions, playtime leaderboard (`/playtime top`) | DB-R | `GET /players/:uuid/sessions`, `GET /playtime/top` |
| IP history, alt accounts by IP (`/ips`, `/ipinfo`) | DB-R (`beaconlabs.ips.view`) | `GET /players/:uuid/ips`, `GET /ips/:ip/players` |
| Friends and requests | DB-R | `GET /players/:uuid/friends` |
| Player `/settings` values | DB-R | `GET /players/:uuid/settings` |
| Chat log used by `/chatreport` | file read | `GET /players/:uuid/chatlog` |
| Ban, mute (timed/permanent), kick, warn (predefined reason), unban, unmute, clear punishments | CMD | `POST /actions` (`ban`, `mute`, `kick`, `warn`, `unban`, `unmute`, `clearPunishments`) |
| Punishment history and filters (`/punishments`, `/banlog`, `/info`) | DB-R | `GET /punishments`, `GET /punishments/:id`, `GET /players/:uuid/punishments` |
| Revoke or delete one punishment row (no plugin command exists) | DB-W | `POST /punishments/:id/revoke`, `DELETE /punishments/:id` |
| Reports list/view/filter | DB-R | `GET /reports`, `GET /reports/:id`, `GET /players/:uuid/reports` |
| Report status + note | CMD | `POST /actions` (`reportStatus`) |
| Whitelist list | DB-R | `GET /whitelist` |
| Whitelist on/off, add, remove | CMD | `POST /actions` (`whitelist`, `whitelistAdd`, `whitelistRemove`) |
| Maintenance on/off | CMD | `POST /actions` (`maintenance`) |
| Legal acceptances | DB-R | `GET /legal` |
| Legal reset (everyone or one player) | DB-W | `POST /legal/reset` |
| Broadcast | CMD | `POST /actions` (`broadcast`) |
| Send players to a server, transfer to another proxy | CMD | `POST /actions` (`send`, `proxyTransfer`) |
| Server guard rules / reload | CFG + CMD | `GET/PUT /config/servers.yml`, `POST /actions` (`serverGuardReload`) |
| Chat filter words | CFG | `GET/PUT /badwords` (and raw `badwords.yml`) |
| Anti-abuse overview, IP cache, flagged players (`/aa history`) | DB-R + CFG | `GET /antiabuse`, `GET /antiabuse/ips`, `GET /antiabuse/flagged` |
| Anti-abuse IP/player whitelist/blacklist, defense mode, screening clean/force | CMD | `POST /actions` (`antiAbuseWhitelist`, `antiAbuseBlacklist`, `antiAbuseMode`, `screenClean`, `screenForce`) |
| MOTD, prefix, lobby/limbo, database, Redis, legal, joinme, reports cooldown, Feather, F3 brand | CFG | `GET/PUT /config/config.yml` |
| Punishment messages, predefined reasons | CFG | `GET/PUT /config/punishments.yml` |
| Anti-abuse thresholds, screening, AbuseIPDB key, webhook | CFG | `GET/PUT /config/abuse.yml` |
| Apply `config.yml` changes that support reload (prefix, F3 brand) | CMD | `POST /actions` (`reloadProxy`, runs `velocity reload`) |
| Feather debug logging | CMD | `POST /actions` (`featherDebug`) |
| Plugin log output | LOG | `GET /logs` (console tail or `logs/latest.log`) |
| `/msg`, `/reply`, `/teamchat`, `/report`, `/friend add`, `/settings` changes, `/joinme`, `/lobby`, `/limbo`, `/goto`, `/proxy <id>`, `/ping`, `/skin`, `/ente`, `/scb`, `/legal accept`, `/ig`, in-game dialogs | n/a | Player-only commands (need a player as the source). Shown read-only where data exists |
| Feather background image upload | n/a here | Use Fugu's normal file manager on `plugins/BeaconLabsVelocity/feather/` |
| Redis pub/sub, plugin messaging channels, GrimAC bridge | n/a | Proxy-to-proxy/backend protocols; no panel surface |

---

## 3. API reference

All paths are under `/api/beaconlabs`. All endpoints are Fugu-only (upstream
PufferPanel does not have them). Errors use the usual envelope
`{"error": {"code": "...", "msg": "..."}}`.

### 3.1 Scopes

Global (non-server) scopes; `admin` implies all of them.

| Scope | Allows |
| --- | --- |
| `beaconlabs.view` | Status, plugin data, config files (secrets redacted), live queries, logs, chat logs |
| `beaconlabs.ips.view` | IP addresses: `/players/:uuid/ips`, `/ips/:ip/players`, `/antiabuse/ips` |
| `beaconlabs.manage` | Actions, punishment revoke/delete, legal reset, config and badwords edits |
| `beaconlabs.settings` | Integration settings (proxy servers, DB credentials, read-only mode) |

### 3.2 Guards and status codes

Every data endpoint runs, in order: scope check, `enabled` check (`409
ErrBeaconLabsDisabled` when the page is off), and for writes the read-only
check (`403 ErrBeaconLabsReadOnly`). Then:

| Status | Codes | Meaning |
| --- | --- | --- |
| 400 | `ErrBeaconLabsInvalid*`, `ErrBeaconLabsUnknownFile`, `ErrBeaconLabsUnknownAction`, `ErrBeaconLabsUnknownServer` (server is not a configured proxy), `ErrBeaconLabsTooLarge` | Validation failed |
| 403 | `ErrBeaconLabsReadOnly` | Read-only safety mode is on |
| 404 | `ErrBeaconLabsNotFound`, `ErrBeaconLabsTableMissing` | Row/file missing, or the plugin never created that table |
| 409 | `ErrBeaconLabsDisabled`, `ErrBeaconLabsDatabaseNotConfigured`, `ErrBeaconLabsNoProxyServer` | Setup incomplete |
| 502 | `ErrBeaconLabsDaemon`, others | Proxy daemon or plugin database unreachable |

Lists return `{"items": [...], "total": n}` and accept `limit` (default 50,
max 500) and `offset`. Timestamps are Unix milliseconds or `null`.
Endpoints that touch the proxy accept `?server=<identifier>` to pick one of
the configured proxies (default: the first).

### 3.3 Settings

Stored in table `fugu_beaconlabs_settings` (one row). The DB password is
sealed with AES-256-GCM (key derived with HKDF from the panel's `panel.token`
seed) and is **write-only**: responses only carry `passwordSet`. If the token
seed changes, the password has to be entered again.

`GET /status` (`beaconlabs.view`), works while disabled, so the UI can decide
whether to show the page:

```json
{"enabled": false, "readOnly": true, "dbConfigured": false, "proxyConfigured": false,
 "proxyServers": [{"identifier": "a1b2c3d4", "name": "Velocity", "exists": true}],
 "supportedActions": ["ban", "mute", "..."]}
```

`GET /settings` / `PUT /settings` (`beaconlabs.settings`):

```json
{"enabled": true, "readOnly": true, "proxyServers": ["a1b2c3d4"],
 "pluginDir": "plugins/BeaconLabsVelocity", "logFile": "logs/latest.log",
 "database": {"driver": "mysql", "host": "db", "port": 3306, "name": "beacon",
              "user": "beacon", "tls": "false", "passwordSet": true}}
```

`PUT` is a partial update: send only what changed. `database.password` sets
the password, omit it to keep it, `database.clearPassword: true` removes it.
Validation: proxy servers must exist in Fugu (max 32); `pluginDir` and
`logFile` must be relative paths inside the server folder; `tls` is one of
`false`, `true`, `skip-verify`, `preferred`. Only MariaDB/MySQL is supported
(the plugin supports nothing else). New installs start with `readOnly: true`.

`POST /settings/test` (`beaconlabs.settings`), optional body with unsaved
changes (same shape as `PUT`): `{"ok": true, "error": "...", "tables": {"punishments": true, ...}}`.

`POST /settings/import` (`beaconlabs.settings`), body `{"server": "", "apply": false, "pluginDir": ""}`:
reads the `database` section of the plugin's `config.yml` on the proxy and
returns `{"found": {"enabled", "host", "port", "database", "username", "path", "warning"}, "applied", "settings"}`.
The password is never returned; with `apply: true` it is copied and sealed.
`pluginDir` (optional, relative, 400 when it leaves the server folder) reads
from a folder that is not saved yet. `path` is the file that was read. A
missing file answers 404 `ErrBeaconLabsNotFound` with the path in `msg`;
unreadable YAML answers 400 `ErrBeaconLabsInvalidYAML` with the path and line.

**Plugin folder.** Velocity names the data folder after the plugin id,
`plugins/beaconlabsvelocity`, while the default setting is
`plugins/BeaconLabsVelocity`. On a case-sensitive file system Fugu lists the
parent folder and uses the configured name if it exists, otherwise the first
folder whose name matches case-insensitively (for the default name the
plugin-id folder wins when both exist). The result is cached for a minute and
applies to every plugin file (config files, chat log, `abuse.yml`).
`GET /state` reports the folder found as `pluginDir`.

**YAML like SnakeYAML.** The plugin reads its files with SnakeYAML, which
accepts things Go's YAML parser rejects: surrogate pair escapes such as
`"\uD83D\uDE00"` (emoji in messages) and duplicate keys (last one wins). Fugu
rewrites surrogate pairs to `\U0001F600` before parsing (lone surrogates become
U+FFFD) and keeps the last of duplicate keys, so the default plugin
`config.yml` parses. If the whole file still does not parse, the import reads
the `database` section alone (and says so in `warning`), then falls back to
picking the scalar keys out of that section line by line. Saving a config file
redacts and restores secrets in every duplicate occurrence.

### 3.4 Overview

- `GET /state`: `{"server", "plugin": {databaseEnabled, maintenanceEnabled, whitelistEnabled, legalEnabled, featherEnabled, redisEnabled, proxyId, lobbyServer, limboServer, abuseModuleEnabled, defenseMode, minConfidenceScore, predefinedReasons: [{key, type, duration, reason}]}, "files": {"config.yml": true, ...}, "database": {ok, error, tables}}`
- `GET /metrics`: `{players, uniqueLogins24h, uniqueLogins7d, uniqueLogins30d, logins24h, newPlayers7d, playtime7dMs, playtime30dMs, screeningPasses24h, activeBans, activeMutes, reports: {"OPEN": n, ...}, whitelisted, legalAccepted}`
- `GET /activity?days=7|14|30|90` (default 30): `{days, from, series: [{day, logins, uniquePlayers, newPlayers, playtimeMs, peakOnline, punishments, bans, mutes, reports}], loginsByHour: [24], peakOnline, peakOnlineAt, topPlaytime: [{uuid, name, playtimeMs, sessions}], recent: [{kind: "punishment"|"report"|"newPlayer"|"whitelist", time, playerUuid, playerName, actor, detail, reason, id}], generatedAt}`. Days are local server days starting at `from`. Every query is bounded by an indexed time range (`login_history.timestamp`, `player_sessions.start_time`, `player_reports.report_time`) or a `LIMIT` and aggregated in SQL; peak online is a sweep over the window's sessions (at most 100 000). `punishments.start_time` and `player_stats.first_join` have no index in the plugin schema, so those two counts scan their tables once per computation. Results are cached for one minute per window.
- `GET /names?uuid=a,b&remote=true` (repeatable `uuid`, max 100, 400 on an invalid UUID): `{"<uuid>": "name"}`, `""` when unknown. Names come from `player_profiles`, `player_stats`, `proxy_whitelist`, punishments and reports. With `remote=true`, online-mode (version 4) UUIDs still unknown are looked up at Mojang's session server (at most 10 per call, hits cached 24 h, misses 6 h, errors not cached). Offline-mode UUIDs are never sent.
- `GET /live`: `[{name, command, description}]`. Names: `players`, `proxies`, `staff`, `serverMetrics`, `version`, `antiAbuseStatus`, `antiAbuseRequests`.
- `GET /live/:query?waitMs=1000`: `{"server", "command", "output": ["line", ...]}`. Runs the read-only command and collects console output for `waitMs` (100 to 3000). Allowed in read-only mode. The output can contain unrelated console lines that happened at the same time.

### 3.5 Players

- `GET /players?search=&sort=lastSeen|playtime|name|firstJoin`: list of `Player` `{uuid, name, totalPlaytimeMs, firstJoin, lastSeen, lastProxy}`. `search` matches a name substring or an exact UUID.
- `GET /players/:uuid`: `{player, activeBan, activeMute, punishments, reports, whitelisted, legalAccepted}` (`activeBan`/`activeMute` are `Punishment` or `null`, counts are totals).
- `GET /players/:uuid/punishments` and `/reports`: lists (see below).
- `GET /players/:uuid/sessions`: list of `{id, startTime, endTime, durationMs}`.
- `GET /players/:uuid/friends`: `[{uuid, name, status, direction: "mutual"|"outgoing"|"incoming", createdAt}]`.
- `GET /players/:uuid/settings`: `{"msg": "friends_only", ...}` (raw key/value pairs).
- `GET /players/:uuid/details`: `{knownNames: [{name, source, lastSeen}], sessions: {days: 30, count, totalMs, longestMs, averageMs, lastStart, lastEnd, perDayMs: [30], firstDayAt}, logins30d, lastLogin, punishmentCounts: {"ban": n, ...}, reportsAgainst, reportsBy, friends, screeningPasses, lastScreening, screeningForced}`. Missing tables give zeros.
- `GET /players/:uuid/alts` (`beaconlabs.ips.view`): `[{uuid, name, sharedIps, lastShared, lastSeen, banned, muted}]`, other accounts seen on the player's IPs (the plugin keeps the last 10 IPs per player), most recently shared first, max 100.
- `GET /players/:uuid/ips` (`beaconlabs.ips.view`): list of `{id, ip, timestamp, wasKicked, cached?}`; `cached` is `{confidenceScore, whitelisted, blacklisted, info, lastChecked}` when the IP is in `antibot_ip_cache`.
- `GET /players/:uuid/chatlog?server=`: `{server, uuid, lines, truncated}` (last 512 KiB of the chat log).
- `GET /lookup?name=Alice`: `{name, uuid}` (case-insensitive; stats, profiles, then punishments).
- `GET /ips/:ip/players` (`beaconlabs.ips.view`): `[Player]` that used the IP (max 200).
- `GET /ips/:ip` (`beaconlabs.ips.view`): `{ip, cached, data, players: [{uuid, name, firstUsed, lastUsed, uses, wasKicked, lastSeen, banned}], screeningPasses}`. `data` is the raw stored AbuseIPDB answer, `cached.info` the parsed part.

`info` (here, in `cached` and in `/antiabuse/ips`) is parsed from the stored
AbuseIPDB answer (`{"data": {...}}` or the bare object): `{countryCode,
countryName, isp, domain, usageType, hostnames, isTor, totalReports,
distinctUsers, lastReportedAt, reports: [{reportedAt, comment, categories,
countryCode}]}` with at most 5 reports and comments cut to 300 characters.

The plugin does not store client brand or version, per-server playtime or a
name history; known names are the names the different tables recorded.

### 3.6 Punishments, reports, whitelist, legal

- `GET /punishments?type=ban|mute|kick|warn&active=true&search=&player=<uuid>`: list of `Punishment` `{id, playerUuid, playerName, issuerUuid, issuerName, type, reason, durationMs, permanent, startTime, endTime, active, storedActive}`.
- `GET /punishments/:id`, `POST /punishments/:id/revoke` (sets `active=false`, `end_time=now`; returns the row), `DELETE /punishments/:id` (204).
- `GET /reports?status=OPEN|IN_PROGRESS|RESOLVED|REJECTED&search=`: list of `Report` `{id, reportedUuid, reportedName, reporterUuid, reporterName, reason, serverName, reportTime, status, handledBy, handledByName, resolutionNote, resolutionTime}`. `GET /reports/:id`.
- `GET /whitelist?search=`: list of `{id, playerUuid, playerName, addedBy, addedAt}`.
- `GET /legal?player=<uuid>`: list of `{playerUuid, playerName, acceptedAt}`. `POST /legal/reset` body `{"playerUuid": "..."}` or `{"all": true}` returns `{"removed": n}`.

### 3.7 Anti-abuse and playtime

- `GET /antiabuse`: `{stats: {total, whitelisted, blacklisted, highScore, requestsToday, forcedScreens, screeningPasses}, defenseMode, moduleEnabled, minConfidenceScore}`.
- `GET /antiabuse/ips?filter=whitelisted|blacklisted|flagged&search=` (`beaconlabs.ips.view`): list of `{ip, confidenceScore, whitelisted, blacklisted, data, info, lastChecked}`. `data` is the stored AbuseIPDB JSON, or `null` if the stored value is not valid JSON.
- `GET /antiabuse/flagged`: list of `{uuid, name, lastJoined, maxScore, wasKicked, totalPlaytimeMs}` (players seen on blacklisted or high-score IPs).
- `GET /playtime/top?limit=10`: `[Player]`.

### 3.8 Actions

`GET /actions` lists the action names. `POST /actions` (`beaconlabs.manage`,
blocked in read-only mode) body:

```json
{"action": "ban", "player": "Alice", "duration": "7d", "reason": "griefing",
 "proxyServer": "", "waitMs": 1000}
```

Response `{"server", "command": "ban Alice 7d griefing", "output": [...]}`
(console output collected for `waitMs`, 0 to 5000). Every field is validated
before the command line is built, so input can never add a second command.

| `action` | Fields | Console command |
| --- | --- | --- |
| `ban`, `mute` | `player`, `duration` (`30s`, `10m`, `2h`, `7d`, `1mo`, `1y`, empty or `permanent`), `reason` | `ban <p> [d] [reason]` |
| `kick` | `player`, `reason` | `kick <p> [reason]` |
| `warn` | `player`, `reasonKey` (from `/state` `predefinedReasons`) | `warn <p> <key>` |
| `unban`, `unmute`, `clearPunishments` | `player` | `unban <p>`, `unmute <p>`, `cpunish <p>` |
| `reportStatus` | `reportId`, `status`, `reason` (note) | `reports status <id> <STATUS> [note]` |
| `whitelist`, `maintenance`, `featherDebug` | `enabled` | `proxywhitelist on/off`, `maintenance on/off`, `featherdebug on/off` |
| `whitelistAdd`, `whitelistRemove` | `player` | `proxywhitelist add/remove <p>` |
| `broadcast` | `reason` (message, required) | `broadcast <msg>` |
| `send` | `player` (name or `*`), `server` (backend name) | `send <p> <server>` |
| `proxyTransfer` | `player` (name or `*`), `server` (proxy id) | `proxies send <p> <proxy>` |
| `serverGuardReload` | none | `serverguard reload` |
| `reloadProxy` | none | `velocity reload` |
| `antiAbuseWhitelist`, `antiAbuseBlacklist` | `ip` or `player`, `enabled` (default true) | `aa whitelist/blacklist <target> true/false` |
| `antiAbuseMode` | `mode` (`normal`, `elevated`, `attack`) | `aa mode <mode>` |
| `screenClean` | `ip` or `player` | `screen clean <target>` |
| `screenForce` | `player` | `screen force <p>` |

The command only reaches the proxy if the server is running. The plugin
answers in the console, so show `output` to the user and refresh the
affected lists afterwards.

### 3.9 Config files

- `GET /config`: `[{name, description, reload}]` for `config.yml`, `punishments.yml`, `badwords.yml`, `servers.yml`, `abuse.yml`. No other names are accepted.
- `GET /config/:name?server=`: `{server, name, content, parsed, redacted}`. Secrets (`database.password`, `redis.password`, `redis.shared-secret`, `abuse.antibot.api-key`, `abuse.antibot.webhook-url`) are replaced by `********`, and `redacted` lists their paths.
- `PUT /config/:name?server=` (`beaconlabs.manage`, read-only blocks it) body `{"content": "<yaml>"}`. The YAML must parse and match the plugin's expected types for known keys. Sending `********` back keeps the stored secret. Returns the same shape as `GET`. The `reload` field says how to apply the change (most need a proxy restart).
- `GET /badwords` / `PUT /badwords` body `{"words": [...]}` (max 10000, deduplicated). Rewrites `badwords.yml` (comments are lost).

### 3.10 Logs

`GET /logs?source=console|file&since=<epoch>&level=INFO&search=&limit=500`:
`{server, source, epoch, truncated, entries: [{time, level, logger, message}]}`.
Only records of the plugin's logger are returned; stack traces and
multi-line messages are attached to their record. With `source=console`,
pass the returned `epoch` as `since` on the next call to tail (poll every 2 to
5 seconds). `source=file` reads the end of `logFile` (default
`logs/latest.log`, last 4 MiB).

---

## 4. UX notes for the UI

- **Where**: an admin-only navigation entry "BeaconLabs", shown only when
  `GET /status` returns `enabled: true` and the user has `beaconlabs.view`.
  Settings live in the panel settings page under an "Integrations" or
  "BeaconLabs" section (needs `beaconlabs.settings`).
- **Setup wizard**: pick proxy server(s) (server picker), then "Import from
  config.yml" (`POST /settings/import`), then "Test connection", then enable.
  Show the table checklist from the test result.
- **Read-only banner**: when `readOnly` is true, show a persistent banner and
  disable every action button (the API returns 403 anyway). Turning read-only
  off should need a confirmation.
- **Tabs**: Overview (metrics, plugin toggles, live queries), Players (search,
  profile drawer with punishments, reports, sessions, friends, settings, IPs,
  chat log), Punishments (filters by type/active, revoke/delete), Reports
  (status filter, change status with a note), Whitelist (list, add/remove,
  toggle), Legal (list, reset), Anti-abuse (stats, defense mode switch, IP
  cache, flagged players, whitelist/blacklist), Config (YAML editor per file
  with validation errors, chat filter word list editor, server guard), Logs
  (live tail with level filter and search).
- **Player actions**: from a player row offer ban, mute, kick, warn (dropdown
  of predefined reasons from `/state`), unban/unmute when active, whitelist
  add/remove, send to server. Durations as presets (10m, 1h, 1d, 7d, 30d,
  permanent) plus a custom field.
- **IPs**: hide IP columns and the IP tab unless the user has
  `beaconlabs.ips.view` (the API returns 403 without it).
- **Times**: everything is Unix milliseconds; `permanent: true` means no end.
  Show `active` (effective), not `storedActive`.
- **Several proxies**: if more than one proxy server is configured, show a
  proxy picker; pass it as `server` (or `proxyServer` for actions). Database
  data is shared by all proxies.
- **Errors**: 409 means setup is incomplete (link to settings), 404
  `ErrBeaconLabsTableMissing` means the plugin version or module does not
  have that feature (hide the tab), 502 means the proxy or database is down.

## 5. The page as built

- `client/frontend/src/views/BeaconLabs.vue` holds the header (proxy picker,
  read-only chip and notice), the tab bar (`?tab=`) and the player drawer
  (`?player=<uuid>`); punishment and report drawers use `?punishment=<id>` and
  `?report=<id>`, config files `?file=<name>`. Tabs whose table is missing in
  `/state` are hidden.
- `client/frontend/src/components/beaconlabs/` has one component per tab, the
  action dialog (every `POST /actions` action with field validation and the
  console output). The Settings, Integrations form is
  `views/settings/BeaconLabsSettings.vue`.
- `client/frontend/src/utils/beaconlabs.js` holds the logic (setup state, error
  kinds, action payloads and validation, YAML lint, durations, log filters),
  tested in `beaconlabs.test.js`.
