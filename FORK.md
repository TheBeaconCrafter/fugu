# Fugu fork modification log

Fugu is a fork of [PufferPanel](https://github.com/pufferpanel/pufferpanel)
v3, licensed under the Apache License 2.0. This file is a high-level summary of
how Fugu differs from upstream, as required by section 4(b) of the license
("You must cause any modified files to carry prominent notices stating that You
changed the files"). The git history is the complete, file-by-file record of
what changed.

- **Forked from:** `pufferpanel/pufferpanel`, branch `v3`.
- **Compatibility promise:** HTTP API, OAuth2 flow, websocket messages, database
  schema and migrations, server/template JSON formats, `config.json` keys and
  on-disk data layout stay compatible with upstream PufferPanel v3. Changes are
  only additions.
- **Unchanged on purpose:** the Go module path
  (`github.com/pufferpanel/pufferpanel/v3`), `LICENSE`, and all existing
  copyright and license headers.

## How to add an entry

When a change affects upstream code or behaviour in a way users would notice,
add a bullet under the matching area below (create a new area if none fits).
Keep it short and high level, say what changed and why, and optionally name
the main files or packages. Don't remove entries; if something is reverted,
add a note saying so.

## Modifications

### Documentation and licensing

- Rewrote `README.md` to describe Fugu as a personal fork, credit PufferPanel,
  and state that it is not affiliated with upstream; removed upstream logo and
  release badges.
- Added `NOTICE` (Apache-2.0 attribution) and this `FORK.md`.
- Added `AGENTS.md` (guide for coding agents and contributors), `docs/migration.md`
  and `docs/demo.md`.
- Pointed `.github/CONTRIBUTING.md`, the issue/PR templates and `SECURITY.md` at
  this fork's issue tracker instead of upstream's; removed upstream funding
  entries from `.github/FUNDING.yml`.
- Removed the "AI generated content" notices from the README and PR template.

### Branding

- The CLI is called `fugu` (`cmd/main.go`), `fugu version` prints
  `Fugu <version> (<hash>)` (`version.go`), and the Swagger title/contact
  name Fugu (`web/loader.go`).
- New installs default `panel.settings.companyName` to `Fugu`; stored values
  are kept. `panel.settings.defaultTheme` stays `PufferPanel` because it is the
  identifier of the bundled theme.
- `FUGU_*` environment variables work as aliases of every `PUFFER_*` variable
  and win when both are set (`config/env.go`). Both prefixes are kept away
  from game server processes (`servers/tty.go`, `servers/docker.go`).
- Config lookup without `--config`: `$FUGU_CONFIG`, `$PUFFER_CONFIG`,
  `/etc/fugu/config.json`, `/etc/pufferpanel/config.json`, `./config.json`.
- The Docker image ships `/pufferpanel/bin/fugu` with a `pufferpanel` symlink
  and keeps the upstream volume paths.

### Frontend / UI

- The Minecraft network screen adds original software pictograms, grouped server inventory, proxy capacity and backend lists, and a collapsible job tray.

- _Pending:_ modern UI refresh inspired by Pelican Panel.
- File manager uploads (buttons and drag and drop) ask before replacing files
  that already exist (overwrite all, pick files, skip existing, cancel);
  upstream overwrote silently. See `docs/features/file-manager.md`.
- Login: the one-time code is a single labelled field
  (`autocomplete="one-time-code"`, numeric keyboard) instead of six boxes, so
  password managers and phone code suggestions fill it; it submits once six
  digits are in. Email and password fields carry `username` /
  `current-password` autocomplete and the form has a real submit button.
- Server list: the grid/list switch is available on phones too, the list
  drops columns to fit narrow screens.

### Profile and panel settings

- Personal profile (`/api/self/profile`, `/api/users/{id}/profile`): display
  name, timezone, locale, date/time format, theme, sidebar mode, console and
  notification preferences, stored as `fugu.*` user settings. Profile
  pictures (`/api/self/avatar`, `/api/users/{id}/avatar`) are validated by
  magic bytes, re-encoded to at most 256x256 and stored in the new
  `fugu_user_avatars` table; Gravatar stays the default. Optional email on
  login from a new IP. See `docs/features/profile-settings.md`.
- `GET /api/settings` returns a grouped settings schema with metadata
  (secrets write-only). New enforced settings: default locale, password
  length/complexity, session lifetime, admin two-factor enforcement, login
  rate limit, allowed server types, backups per server, allow user avatars.
  Setting writes are validated and applied all or nothing
  (`config/settings.go`).
- The schema also lists the user management settings (lockout attempts and
  minutes, audit log retention); the configured session lifetime applies to
  sessions that record their origin, and admin two-factor enforcement works
  with routes accepting several scopes. Merged into `v3` on 2026-12-15.
- The admin settings page (`client/frontend/src/views/Settings.vue`) is a set
  of tabs (General, Security, Email, Servers, Backups, Integrations,
  Appearance, Audit) built from that schema, with inline validation, one
  unsaved-changes bar with save and discard, write-only secret fields and a
  leave warning. The Backups tab manages backup targets (with a connection
  test) and the panel backup schedule and history; the Integrations tab
  holds the BeaconLabs settings and its database test. Panels without the
  schema get the upstream keys only. Frontend only. Merged into `v3` on
  2026-12-15.
- Contextual sidebar: on server and account pages the sidebar switches to
  that context's navigation with a back button; a Classic/Contextual sidebar
  mode is a user preference. Account settings are split into Profile (with
  avatar upload and cropper), Appearance, Console and Notifications pages
  backed by the profile API above. Frontend only. See
  `docs/features/account-preferences.md`. Merged into `v3` on 2026-12-15.

- Panel icon and palettes: admins can upload a panel icon (PNG, JPEG or WebP,
  scaled to a 96x96 PNG) on the Appearance tab. It is stored as `panelIcon`
  inside the existing `panel.settings.themeSettings` JSON, served through the
  public `GET /api/config`, and replaces the Fugu mark and the favicon; reset
  removes the key. The built-in theme gained a `palette` class setting whose
  presets also set the accent colour. Personal appearance settings now store
  only what differs from the panel defaults and are applied on top of them,
  so admin changes reach users who did not override a setting. No backend or
  schema change (`client/frontend/src/utils/panelAppearance.js`).
- Grouped the sidebar by Overview, Operations and Administration. Desktop
  collapse is in the sidebar header and logout is in the account menu. Compact
  server tiles show usage when available. Panel search supports keyboard
  selection and ignores stale results. Server list failures offer a retry.

### Backup and migration tooling

- `fugu backup create|verify|restore`: full installation archives with a
  checksummed manifest, path traversal protection and relocation on restore
  (`backup/`, `cmd/backup.go`).
- `fugu migrate`: copies a PufferPanel install to `/etc/fugu`,
  `/var/lib/fugu`, `/var/log/fugu` and `/var/www/fugu` without modifying the
  PufferPanel files (`backup/migrate.go`, `cmd/migrate.go`).
- `database.Models()` (additive) exposes the model list so JSON lines imports
  into MySQL/PostgreSQL follow the foreign key order.
- `scripts/migrate-from-pufferpanel.sh` and `scripts/rollback-to-pufferpanel.sh`
  for Debian hosts, with automatic rollback, and an end-to-end test in
  `scripts/test/`. Both are embedded in the binary: `fugu migrate` and
  `fugu rollback` (clean-shutdown check, backup of Fugu, automatic return to
  Fugu if PufferPanel does not come up).
- A separate `fugu` package (`packaging/`, `systemd/fugu/`,
  `systemd/servicefiles/fugu.service`), see Packaging below.
- Hardening: `fugu migrate` refuses an unrelated target before recording any
  state, takes a lock against concurrent runs and writes its state file
  through a random `O_EXCL` temp file; restores back up a replaced database,
  check free space first, keep archived file owners, fsync what they write and
  never clear what a link to a system folder points at; backups never follow
  symlinks or block on fifos and export JSON lines from a single database
  snapshot. The migration scripts never execute `web.host` values and clear
  fugu's failed state on rollback (`systemctl reset-failed fugu`).
- `make test-migration` (`test/e2e/migration/`): end-to-end Debian/Ubuntu
  migration test with real systemd, the real upstream PufferPanel package,
  forced failures and rollback.
- `fugu migrate` now does the systemd handoff by default: it runs the migration
  script embedded in the binary (`scripts/migration.go`, same file as the
  packaged script), which stops PufferPanel, requires a clean stop
  (`Result=success`), copies with `fugu migrate --copy-only`, verifies the
  backup, switches the services and checks health, rolling back on any
  failure or signal. `--copy-only` keeps the previous offline copy behaviour
  (and is required for custom target paths, `--owner` and
  `--skip-db-upgrade`). The script holds `/run/fugu-migrate.lock` for the whole
  switch, accepts `--service`, `--from-base-dir` and `--include-cache`, and
  refuses to run without a PufferPanel systemd unit. The copied config keeps
  PufferPanel's `web.host`, so Fugu answers on the same address and port.
- Migration disk use: `fugu migrate` no longer writes a full backup by
  default (it tripled the disk use of large installs). The data is streamed
  straight into the Fugu layout; `--backup` (also in the script, `fugu migrate`
  and `install.sh --migrate --backup`) restores the old backup-first path.
  Before asking to proceed it shows the data size, free and needed space per
  filesystem, an estimated duration with its assumptions and the downtime, and
  refuses when the space is short (`backup/estimate.go`). Fresh package
  defaults in the target are replaced without a safety backup; real Fugu data
  is renamed to `<path>.replaced-<time>` instead of archived (a
  `fugu-safety-*.tar.gz` only when a rename is impossible), and the report
  shows where it went and how to delete it (`backup/moveaside.go`). The copy
  of a failed switch-over (Fugu never served) is replaced on the next attempt
  instead (`fugu migrate --mark-rolled-back --switch-failed`, state field
  `switchFailed`).
  `fugu rollback` backs Fugu up only with `--backup` (`--no-backup` is still
  accepted and is now the default).
- `fugu db upgrade` and every Fugu database connection keep SQL logging off
  even where gorm's sqlite driver calls `db.Debug()` (`database/logger.go`),
  and `db upgrade` only shows its progress bar on a terminal: the fugu
  package's postinstall prints a summary instead of pages of
  `PRAGMA_index_list` queries. The upstream `pufferpanel` package scripts are
  unchanged.
- Daemon-only nodes and relative databases: when PufferPanel's config keeps
  its database next to the config (`file:pufferpanel.db`), the migrated
  config points at `/etc/fugu/pufferpanel.db`, and the fresh package's own
  empty `/var/lib/fugu/database.db` (with its `-shm`/`-wal` files) still
  counts as a default file instead of blocking the migration
  (`packageDatabase` in `backup/migrate.go`). The migration and rollback
  scripts accept `/daemon` as well as `/api/config` for their default health
  check, so a node with `panel.enable` false no longer rolls back after 90s.
- `fugu update` (`cmd/update.go`) downloads `scripts/install.sh` over HTTPS,
  checks that it is the Fugu install script and runs it; `--check` is
  `fugu version --check`. `migrate`, `rollback` and `update` ask for sudo
  when not run as root. The package links `/usr/bin/fugu` to `/usr/sbin/fugu`
  (Debian has no `/usr/sbin` in a normal user's PATH), and `install.sh`
  offers the migration again after a failed attempt (state `switchFailed`).

### Scheduled backups

- Scheduled and manual server backups with cron or interval schedules,
  retention (keep last N / max age), optional pre/post console commands,
  stop-during-backup, archive formats and restores, plus scheduled panel
  database + config backups and a job history API (`backup/jobs`,
  `backup/target`, `web/api/backups.go`, `docs/features/backups.md`).
- Backup targets: a local folder or WebDAV (streamed uploads, size/sha256
  verification, retries, retention on the target); passwords are write-only
  and encrypted with `panel.backups.secretKey`.
- New tables `fugu_backup_targets`, `fugu_backup_policies`, `fugu_backup_jobs`
  (migration `fugu-backups-20261215-tables`), new scopes
  `backups.targets.view|edit`, `backups.panel`, `server.backup.schedule`, new
  optional config keys `panel.backups.*`.
- Daemon: backups are written to the server's backup folder even before the
  first restore, restores refuse a missing archive instead of wiping the
  server, optional `?format=`/`?live=true` on backup creation and new
  `backup/status` and `backup/upload` endpoints advertised as the
  `fugu-backups` feature. Upstream nodes keep working with reduced features.
- The JS API client gains `client/api/src/backups.js`. Merged into `v3` on
  2026-12-15.
- Web UI: the server Backup tab adds the schedule and retention form
  (presets or cron, time zone, target, format, keep-local, stop-server,
  console commands; options the node cannot honour are disabled), "Back up
  now" and a job history with restore. `/backups` (sidebar entry for
  `backups.targets.view`) manages targets with a test-connection button,
  the panel backup schedule with downloads, and the history of all jobs.
  Frontend only. Merged into `v3` on 2026-12-15.

### Minecraft network screen (0.2.0)

- New, disabled-by-default screen for Minecraft networks (`network/`,
  `web/api/network*.go`, `views/Network.vue`, `components/network/`), turned
  on with `panel.network.enable` (new config keys `panel.network.*`, safe
  defaults). It has its own sidebar like a server page; the BeaconLabs page
  moves into it. See `docs/features/network.md`.
- Detects proxies (Velocity, BungeeCord, Waterfall) and backends (Paper,
  Purpur, Folia, Fabric, Forge, NeoForge, vanilla, NanoLimbo) from their
  files, follows conditional template run commands, reads proxy server lists
  and plugin versions.
- Jobs with a reviewed plan (plan hash), per-server locks, logs and rollback:
  software and plugin upgrades (servers picked by group, software or version
  expression such as `26.0+`, optional backup right before the upgrade),
  config sets with format-preserving patches and templates, blueprints with
  import from a server, spin-up and teardown of (temporary) servers on the
  proxies, BeaconLabs server access and LuckPerms groups, bulk power, network
  backups and restic, and a declarative `fugu-network.yaml` (export, plan,
  apply).
- New tables `network_*` (additive migrations), new global scopes
  `network.view`, `network.edit`, `network.servers.create`. New routes under
  `/api/network`; nothing existing changes.
- Proxy entries map to servers through every known node address (public and
  private host, per-node extra addresses in the new table
  `network_node_addresses`, the panel's interface addresses for its local node,
  DNS, private addresses learned from entries), never by port alone. Spin-up
  registers on every proxy with the address that proxy already uses for the
  node. New routes `GET /api/network/nodes`, `PUT /api/network/nodes/:id/addresses`.
- Servers can be excluded from the network screen (`network_members.excluded`,
  additive migration; `GET/POST /api/network/excluded`,
  `DELETE /api/network/excluded/:serverId`).
- Blueprints can track the newest compatible release of their catalog plugins
  (`spec.autoUpdate`, `plugins[].autoUpdate`); the network ticker runs the new
  `plugin-autoupdate` action every `panel.network.pluginAutoUpdateHours`
  (new config key, default 24) using Paper's update folder, and
  `GET /api/network/autoupdate` reports pending and held updates.
- Built-in blueprint templates (`GET /api/network/blueprint-templates`,
  `POST /api/network/blueprint-templates/:id`), starting with a Paper backend
  behind Velocity. Spin-up templates may now reference network secrets; plans
  and jobs store a placeholder and the value is filled in when files are
  written.
- AdvancedSlimePaper (ASP) is its own software (`asp`) with downloads from the
  InfernalSuite build API; ASP builds and the ASP plugin are matched by the
  sha256 of their jars (new optional fields `sha256` / `jarSha256`). The
  Software tab can switch a server between Paper, Purpur and ASP (new optional
  request field `software`, view field `update.switch`). More plugins are in
  the built-in registry, and `prerelease` lets Modrinth/Hangar beta builds
  count.
- Temporary servers can have only an empty timeout, only a lifetime or both,
  with presets (`GET /api/network/temporary/presets`). Their teardown can be
  changed, extended, paused, made permanent, re-armed or run now
  (`/api/network/temporary/...`); members carry a `temporary` state. Additive
  migration `fugu-network-20261217-temporary-finalize` adds
  `network_members.teardown_paused` and `network_jobs.finalized_at`. Automatic
  teardowns re-check the stored state before deleting, so a cancel wins.
- `POST /api/network/jobs/:id/finalize` confirms a job and deletes its rollback
  files under `.fugu/previous/`; jobs and steps show `rollbackAvailable` and
  `finalizedAt`.
- Every network mutation is recorded in the audit log (`network.*` actions);
  automatic teardowns and plugin auto-updates as system actions.
- LuckPerms databases on the panel's own node are read through 127.0.0.1 when
  the config names the node's public address; proxies sharing a database read
  it once.
- The network inventory is warmed right at startup, never blocks long when an
  older snapshot exists, and detection reads plugin descriptors with one query
  per server and asks status while it reads files.
- Blueprint inputs (`spec.inputs`: string, version, select, bool, number)
  usable as `{{ .Inputs.<name> }}` in software and plugin versions, config
  patches and template files; spin-up takes `inputs` and free-form
  `variables` (`{{ .Vars.<name> }}`, never rendered as templates), validated
  with `400`s, shown in the plan and stored on the member (new column
  `network_members.spin_up_args`, additive migration; optional `spinUp` field
  in member views). Built-in templates gained inputs, and a new
  `beaconlabs-paper-backend` template installs BeaconLabsCore and
  BeaconLabsVelocityLink from GitHub releases.
- GitHub releases as a plugin source with tag versions, asset regexes,
  prerelease opt-in, an optional `panel.network.githubToken` (new config key,
  empty default), ETag revalidation and rate-limit backoff for every catalog
  host (`ErrNetworkCatalogRateLimited`, `429`).
- One-step plugin updates: a built-in per-software plugin registry
  (LuckPerms, Via*, Geyser/Floodgate, TAB/TAB-Bridge, …), remembered
  per-plugin sources (new table `network_plugin_mappings`, additive
  migration), `GET /api/network/plugins/updates`,
  `GET|POST /api/network/plugins/resolve`, `GET /api/network/plugins/registry`,
  `GET /api/network/plugins/mappings`, `PUT|DELETE
  /api/network/plugins/mappings/:plugin`, the `plugin-update` action, and
  `plugin-install`/`plugin-upgrade` without a source. Updates never cross a
  major version without `allowMajor` and never pick a release that lists
  other Minecraft versions.

### Network server details

- The network screen's server detail sheet is docked to the side, shows the
  proxies the server is on with **Add to proxy** (new action
  `proxy-register`), the facts in a compact grid, and folds plugins,
  settings and key files away. The row menu gained details, open server
  and add to proxy entries.
- Blueprint auto-update counts registry (`auto`) and InfernalSuite plugins as
  catalog plugins and follows versions taken from spin-up inputs that are
  latest by default, as the panel already did.

### Server Software tab

- New **Software** tab on server pages for supported Minecraft servers (Paper,
  Spigot, Purpur, Folia, Velocity, BungeeCord, Waterfall, Fabric, Forge,
  NeoForge): update the server software within its Minecraft version, change to
  a newer Minecraft version, and update, install (registry, Modrinth, Hangar)
  or remove plugins and mods. Every change is confirmed in plain words with an
  optional backup and a restart choice, and can be kept ("Looks good") or undone.
  See `docs/features/server-software.md`.
- New per-server routes under `/api/servers/:serverId/software` that reuse the
  network engine (`network/server_software.go`, `network/server_scope.go`,
  `web/api/server_software.go`) with the selector forced to that one server.
  They work with `panel.network.enable` off and never touch other servers.
- New server scopes `server.software.view` and `server.software.edit`: part of
  the owner defaults for new servers; the additive migration
  `fugu-software-20261218-owner-scopes` grants them to existing owners (rows that
  hold `server.users.edit` and `server.files.edit`). Sub-users get them only
  when granted in the server's Users tab. Applies, rollbacks and finalizes are
  audited as `server.software.apply|rollback|finalize`.
- The plugin install/update/remove actions accept an optional `backup` flag
  (also usable from the network screen).
- `Tabs.vue` picks up tabs that appear after mounting (and opens one named by
  the location hash once it appears); this also fixes a `toLowercase` typo for
  tabs without an id.

### Time-limited server access

- Access to any server can be shared for a limited time from the server's Users
  tab (1 hour to 30 days or a date) and from a temporary server's menu on the
  network screen ("Share access…"). The panel removes the permission set (and
  the user's OAuth2 clients for the server) when the time is up, audits it as
  `server.user.expire` and sends the "removed from a server" email. See
  `docs/features/server-access.md`.
- Additive API fields: `expiresAt` / `permanent` on `Permissions` (server user
  edit, and the caller's own end on `GET /api/servers/{id}?perms`), `expiresAt`
  on server users, `temporary` on server views. New table
  `fugu_server_access_expiries` through the migration
  `fugu-access-20261218-expiry`.
- The server list marks servers the network screen tears down.
- Per-user backup limits on a server, set in its Users tab: how many backups a
  user may keep and how much space their backups may take. Both backup routes
  (`POST /api/servers/{id}/backup/create` and `.../backups/jobs`) refuse a new
  backup at the limit with `400 ErrBackupUserLimitReached` or
  `ErrBackupStorageLimitReached`. Additive fields `maxBackups` /
  `maxBackupStorageMb` on `Permissions` and server users; new tables
  `fugu_server_user_limits` and `fugu_backup_owners` through the migration
  `fugu-limits-20261218-backups`.

### Restic backups and network backups

- Restic profiles per node (`restic/`, `restic/panel/`, `web/api/restic.go`):
  repository, write-only encrypted password, rclone config and env, paths
  checked against the servers folder or explicit allowed roots, excludes,
  allowlisted flags, optional cron schedule and keep-last/daily/weekly/monthly
  retention (`forget --prune`), run history with snapshot id, bytes added,
  duration and log, cancel, and a bash script importer that parses (never runs)
  an existing restic script. Scope `backups.restic`. See
  `docs/features/network.md` ("Restic").
- Daemon: new panel-token-only routes `/daemon/restic/capabilities` and
  `/daemon/restic/runs[/:id[/cancel]]` advertised as the `fugu-restic`
  feature; the daemon runs `restic` with the password and rclone config in the
  environment / a 0600 temp file and keeps the last 20 runs in memory. Upstream
  daemons are reported as unsupported (409 `ErrResticNodeUnsupported`).
- Additive migration `fugu-restic-20261216-profile-columns` adds schedule,
  retention, allowed roots, flags and run result columns.
- Network actions `restic-backup` (runs profiles as a network job) and
  `backup` (fans "back up now" out over the existing scheduled backup jobs
  for a member selection, `network/action_backup.go`). No new `/api/network`
  route. The JS API client gains `cancelRun` in `client/api/src/restic.js`.

### Moving servers between nodes

- Panel admins (global `admin` scope only) can move a server to another node
  from the server's Admin tab or the Minecraft network screen
  (`docs/features/server-move.md`): files, tasks and backups are copied with
  SHA-256 checks, the panel switches the server's node, and the old copy stays
  parked on the old node for a rollback until it is removed. Failures before
  the switch are undone, also after a panel restart. New `/api/moves` routes,
  the `fugu_server_moves` table, network action `move`, package `servermove`.
- Nodes report a new `fugu-move` feature and gain
  `GET/PUT /daemon/server/:id/scheduler` (export and replace a server's tasks
  and scheduler settings).
- Every move and rollback re-addresses the server in the network screen's
  proxy configs and, with BeaconLabsVelocity 1.9.0+, at runtime. Temporary
  network servers can be moved; their teardown waits for the move.
- While a server moves, the panel answers `409 ErrServerMoving` to requests
  that change it, refuses SFTP logins and skips its scheduled backups and
  automations; SFTP logins to an old copy on a local node are refused.
- `GET /daemon/server/:id/tasks/:taskId` returns the requested task; upstream
  returned an arbitrary one of the server's tasks.

### Compatibility tests

- Golden files pin the route table with required scopes
  (`web/testdata/routes.golden`) and the JSON/gorm field names of API, node
  and database structs (`testdata/contract.golden`);
  `database/compat_test.go` keeps upstream migrations first.
- `make test-upstream-compat` (`scripts/test/run-upstream-compat.sh`) mixes
  Fugu with upstream PufferPanel binaries in Docker: shared database upgrades
  and rollbacks, panel and node of different kinds.
- `make test-server-move` (`scripts/test/run-server-move-e2e.sh`,
  `tools/movecheck`) moves a server between two real Fugu nodes and back.

### Packaging

- `.deb` and `.rpm` packages named `fugu` (amd64, arm64) from a single nfpm
  definition (`packaging/nfpm.yaml`) replace upstream's separate deb/rpm build
  actions. Install paths, user and unit are `fugu`; the packages coexist with
  `pufferpanel` (no Conflicts). `make packages`, `make test-packages`; the
  Debian migration end-to-end test (`test/e2e/migration/`) installs the nfpm
  package.
- `scripts/install.sh` (`curl | sudo bash`) installs and upgrades the package
  from a signed apt/dnf repository (`packaging/repo/build-repo.sh`, published
  to GitHub Pages by `build.yml` on stable tags when `FUGU_GPG_PRIVATE_KEY` is
  set; not published yet) or from the GitHub release with `SHA256SUMS`
  verification, which is what installs use today;
  `fugu version --check` (`updatecheck/`) asks GitHub for a newer release on
  request only. `make test-install`; see `docs/install.md`. Merged into
  `v3` on 2026-12-15.
- CI: `ci.yml` runs Go and frontend checks on pull requests, `build.yml`
  builds binaries, both package formats and the image and publishes releases
  to GHCR/GitHub releases, `dependabot.yml` covers actions, Go modules and
  frontend packages. Upstream-only workflows run only in the upstream
  repository.
- The fork's GitHub repository is `TheBeaconCrafter/fugu` (renamed from
  `TheBeaconCrafter/pufferpanel` on 2026-12-16; still a fork of
  `pufferpanel/pufferpanel`). Installer, update check, package metadata,
  image (`ghcr.io/thebeaconcrafter/fugu`) and docs point to the new name.
  GitHub redirects the old URLs, so releases up to 0.1.2 can still update.
  The Go module path stays `github.com/pufferpanel/pufferpanel/v3`.

### User management and audit log

- Accounts can be suspended or locked (with a reason); blocked accounts cannot
  log in (web, SFTP, OAuth2 client credentials) and their sessions and tokens
  are rejected at once. Optional automatic lockout after failed logins
  (`panel.security.lockoutAttempts`, off by default). Last login time and IP
  are tracked. New data lives in new tables, upstream tables are untouched.
- Admin actions: force a password change on next login, reset OTP/passkeys,
  send invite and password reset emails (new `/auth/password-reset`
  endpoints), list and revoke a user's sessions and OAuth2 clients, bulk
  actions, a server access overview, an extended searchable user list
  (`/api/users/details`) and permission roles (named scope sets that expand
  into the existing global permissions). Users can list and revoke their own
  sessions (`/api/self/sessions`).
- Nobody can suspend, lock or delete themselves, and no action (including the
  upstream user delete and permission edit) may remove the last active admin.
- Audit log of security-relevant and admin actions (`audit` package,
  `/api/audit`, retention `panel.audit.retentionDays`). New scopes
  `users.status.edit`, `users.security.edit`, `users.sessions.view|edit`,
  `users.roles.view|edit`, `audit.view`. See `docs/features/users.md`.
  New tables come from the additive migrations
  `fugu-users-20261215-security-tables` and `fugu-audit-20261215-audit-log`;
  the JS API client gains `client/api/src/roles.js` and `client/api/src/audit.js`.
  Merged into `v3` on 2026-12-15.
- The audit log also records logout, registration, SFTP logins, profile and
  avatar changes, file writes/moves/deletes/archives, console commands,
  server slugs, banners and icons, automations, backup targets and jobs and
  restic profiles, and names every target. It can be searched (`q`) and
  filtered by actor type, OAuth2 client and target; new read-only endpoints
  `/api/audit/actors` and `/api/audit/targets` (`audit.view`).
- The user management UI is frontend only: user list with filters, sorting,
  paging, bulk actions and invites; a tabbed user page (profile, permissions
  and roles, servers, sessions, security, activity); roles and audit log
  pages; set-password pages for reset and invite links and for a required
  password change; own sessions on the account page; lockout and audit
  retention fields in the settings. Merged into `v3` on 2026-12-15.
- Deleting a user can move their server access to another user first:
  `DELETE /api/users/:id?transferTo=<id>` and `transferTo` on bulk delete
  (needs `users.perms.edit` too, one transaction, audit
  `user.servers.transfer`). Without the parameter the upstream delete is
  unchanged. The delete dialogs list the user's servers and offer a
  searchable user picker.
- User lists show profile pictures: an optional `avatar` field on
  `/api/users/details`, `/api/users/:id/details` and `/api/servers/:id/user`,
  and `actorAvatar` on audit entries, computed per page without extra
  requests. `/api/users/:id/avatar` also serves the picture uploaded in the
  web UI (kept in the user settings).

- Admins can change or remove another user's profile picture:
  `POST`/`PUT`/`DELETE /api/users/:id/avatar` (`users.info.edit`, same
  validation as the own upload, audit `user.avatar.change` /
  `user.avatar.remove`, non-admins cannot touch admins), with a picture row
  and cropper in the admin user editor. Additive routes only.
### Performance and cleanup

- Static frontend assets are cached and served precompressed (`web/static.go`),
  with `X-Content-Type-Options: nosniff` and without content sniffing to HTML.
- Fewer database queries: no N+1 permission lookups in the server list, no
  association preloads in permission checks, cached template repository
  lists, new indexes on `server_id` for backups and clients on SQLite and
  PostgreSQL (additive migration).
- SQLite in WAL mode uses `synchronous=NORMAL`; `db upgrade` only pauses for
  the progress bar when run interactively.
- Server stats are only collected for servers with websocket listeners;
  websocket messages are delivered in order through a per-socket queue, and
  server websockets close when the client goes away.
- File manager listings stat entries relative to the listed directory;
  `Lstat` reports the correct file mode.
- Files can be moved and renamed: `POST /api/servers/{id}/file/{path}` with
  `{"action":"move","to":...,"overwrite":false}` is implemented by the daemon
  (upstream answers `501`; the route, scope and other methods are unchanged),
  advertised as the `fugu-file-move` feature. The file manager moves rows by
  drag and drop onto folders and breadcrumbs, has a *Move or rename* action,
  and uploads empty folders dropped from the OS. Row menus open next to
  their button on every screen width. See `docs/features/file-manager.md`.
- Fixes: console buffer panic on oversized writes, failure to reopen a cached
  download. Linux build constraints on kernel feature detection.
- Sessions are validated without association preloads, sqlite connections
  cache prepared statements, `RequiresPermission` checks the server and the
  global permission set with one query, scopes are looked up in a map and the
  server list does not load timestamps. Load test, benchmarks and profiles
  against upstream are in [docs/performance.md](docs/performance.md), the
  tools in `tools/loadtest/`; `go build -tags pprof ./cmd` adds a pprof
  endpoint.
- `web/tests` waits for conditions instead of sleeping, finds downloaded JDKs
  on `PATH` and restarts a real server in the restart test.
- The one-query permission check also covers routes that accept several
  scopes and feeds the global set to the admin two-factor check
  (`services.Permission.HasAnyPermission`). Merged into `v3` on 2026-12-15.
- Second round (page loads and node calls, numbers in
  [docs/performance.md](docs/performance.md#page-loads-and-node-calls)): the
  locale files load in parallel and at the same time as `/api/config`; the
  1.6 MB condition evaluator wasm loads when a form with conditional variable
  groups first needs it; `/api/self` is requested once on startup; the server
  view fetches its code while the server resolves; the panel search reuses the
  node list and template catalog for 30 s; the file manager lists a folder
  once when it opens; the theme's 161 icons come from a 10 KB subset of the
  icon font (`yarn subset-icons`, the full font stays the fallback for other
  glyphs via `unicode-range`).
- Panel API responses (`/api`, `/auth`, `/oauth2`) are gzipped for clients
  that accept it (JSON of 1 KB or more, `web/compress.go`); daemon responses
  are not, so panels that read daemon answers themselves keep working.
- Proxied calls to remote nodes reuse the cached http/https probe instead of
  probing before every request; a transport error or a daemon that switched
  to https drops it.
- Host (tty) servers report CPU usage since the previous sample instead of
  sleeping one second per stats request, and the intended stats cache works
  (it never stored its time).

### Server start commands

- Template variables in a server's start command are inserted as plain text
  again, as PufferPanel did before upstream commit `2b4c01ce` (July 2026)
  started shell-quoting them (`utils.ShellReplace`). Host servers run the
  command as an unquoted expansion (`bash -c '${PUFFERPANEL_SERVER_COMMAND}'`)
  that never removes quotes, so the quoting turned an empty variable into a
  literal `""` argument (java: "Could not find or load main class """) and
  several flags in one variable into one argument. Neither host nor docker
  servers run the command through a full shell parse, so values still cannot
  inject shell commands; `TestShellReplaceArgv` starts both paths for real.
- An `option` variable with an empty value decodes again (upstream commit
  `d8fb4b8d` rejects it on every read). Templates such as dontstarvetogether
  and unturned ship without a default, and data saved before that commit holds
  `""`; one such variable made the whole local template list, the panel search
  and repo listings fail with "unknown value". Other values that aren't one of
  the options are still rejected, now naming the value and the options. The
  local template list also lists a template that still can't be decoded by
  its name instead of failing (`services.Template.GetAllFromRepo`).
- A restart waits for the stopped server's post-execution steps before it
  starts it again. Upstream started once as soon as the process was gone and
  could lose the restart with "server running" while those steps still held
  the run lock (`startWhenStopped` in `web/daemon/server.go`).
- The template `download` operation writes through the sandboxed file server
  (upstream commit `528ce67b`), with changes: no 30-second limit on the whole
  download, an error status fails the operation instead of saving the error page
  as the file, the file name comes from the final URL after redirects, and a
  malformed `Content-Disposition` header can't crash the daemon
  (`DownloadFile` in `download.go`). Mojang server jars use the same function.

### Server and node identity

- Node nicknames (`nickname`, `displayName` on node views), server slugs with
  `GET /api/servers/by-slug/{slug}`, and custom per-server banner and icon
  uploads (`/api/servers/{id}/banner|icon`, re-encoded or rebuilt without
  metadata, no SVG). Additive migration
  `fugu-identity-20261215-nickname-slug-images`, new scope
  `server.identity.edit`, optional config key `panel.data.images`.
  `POST /api/nodes` now returns the created node view instead of `{}`.
  See `docs/features/identity.md` (`identity/`, `web/api/identity.go`).
- The local node (the panel's own node, which is not stored in the database)
  can have a nickname too: `PUT /api/nodes/0` saves `nickname` to the new
  config key `panel.localNode.nickname`; its other fields still come from the
  panel settings and are now ignored there (upstream changed them in memory
  until the next restart). The node page shows only the nickname field for it.
- The JS API client (`client/api/src`) gains `getBySlug`, `setSlug`,
  `removeSlug`, `uploadImage`/`resetImage` and exposes `slug`, `bannerUrl`,
  `iconUrl` and `defaultBannerUrl` on opened servers. Merged into `v3` on
  2026-12-15.
- UI for identity: node nicknames in the node list, node page, server tiles,
  server header and global search (technical name and host as the second
  line); a server settings card for the slug and for banner and icon uploads
  with drag and drop, crop (PNG/JPEG on a canvas; GIF/WebP uploaded as they
  are) and reset; server tiles and the server header show the custom
  pictures; server links use the slug and `/servers/view/<slug>` resolves via
  `api.server.resolve` (new in the JS client, tries the id first). Opened
  servers emit `identity` when their slug or pictures change.
- Node page: the deploy dialog became an inline setup guide (Fugu or
  PufferPanel daemon, copy/download of the generated config, connection
  check).
- Server creation is a six step flow: game (template tiles with banners and
  search; templates no node can run are set apart), node (status,
  compatibility reason, environment), resources (Docker memory/CPU limits in
  `hostConfig`, memory-like template variables), ports, settings, review
  (name, optional slug, users, summary). Legacy `standard`/`tty` template
  environments count as host. The request sent is unchanged in shape.
- Nodes management with nicknames, server settings with slug and
  banner/icon upload, and the multi-step server creation above are frontend
  only. Merged into `v3` on 2026-12-15.

### Local demo

- `make demo` starts a single-container demo (`demo/`) seeded by
  `fugu demo seed` (`demo/seed/`) with demo users, templates, servers (a fake
  game server script, no downloads), example files in the server folders, an
  offline node and an OAuth2 client. `fugu demo warmup` then starts, commands
  and stops a few servers through the API so their consoles have history.
  Both refuse to run without `--i-know-this-is-demo` or `FUGU_DEMO=1`, and the
  seeder always refuses a database with accounts or servers it did not create
  (unless that database was seeded before). With a custom password the demo
  OAuth2 client secret is that password, and the offline node secret is random.
- `make demo-dev` runs the vite dev server against the demo backend
  (`client/frontend/vite.config.js` proxies backend routes).
- `Makefile` with `help`, `demo*`, `build-frontend`, `test` and `test-go`
  targets.

### Automations

- Global, multi-step automation engine (`automations/`, see
  `docs/features/automations.md`): automations with cron, manual and event
  triggers (`panel.startup`, `server.started`, `server.stopped`), targets by
  server, node, type or "all accessible servers", and ordered steps (console
  commands, broadcasts, waits, wait until online/offline, power actions,
  backups, conditions, nested automations) with per-step timeouts and
  on-error policies, run sequentially or in parallel across servers.
- Durable run records with per-step, per-server status and logs, cancel,
  concurrency limit, retention, and runs interrupted by a panel restart are
  marked `interrupted`.
- New endpoints under `/api/automations`, new global scopes
  `automations.view`, `automations.edit` and `automations.run`, new tables
  through the additive migration `fugu-automations-20261215-tables`, and the
  optional `panel.automations.*` config keys. The engine only uses existing
  daemon endpoints, so upstream nodes keep working; the daemon's per-server
  schedules are unchanged. The JS API client gains `client/api/src/automations.js`.
  Merged into `v3` on 2026-12-15.
- Web UI under `/automations` (sidebar entry for users with
  `automations.view`): list with on/off switches and run history, a step
  builder (palette from the schema endpoint, drag or arrow keys to reorder,
  forms generated from each step's JSON schema, variable picker), trigger
  editor with cron presets, a readable description and the next fire times,
  target picker, "New from template" (e.g. "Restart with warning"), a run now
  dialog and a live run view per target server with step status and logs. Frontend
  only. Merged into `v3` on 2026-12-15.
- YAML export and import (`GET /api/automations/export`, `POST
  /api/automations/import` with `dryRun`, format `fugu.automations/v1`):
  servers referenced by id plus name, nested automations by name, matched by
  name on import, all-or-nothing in one transaction. Export and Import
  buttons on the automations list. Additive (Fugu 0.2).

### BeaconLabs integration

- Optional, disabled-by-default integration with the BeaconLabsVelocity proxy
  plugin under `/api/beaconlabs` (`beaconlabs/`, `web/api/beaconlabs.go`):
  reads and writes the plugin's MariaDB database with parameterized queries,
  runs validated plugin commands on the proxy console, reads/edits the
  plugin's YAML files (secrets redacted) and filters its log lines. Everything
  goes through the upstream daemon API, so upstream daemons keep working.
- New table `fugu_beaconlabs_settings` (additive migration
  `fugu-beaconlabs-20261215-settings`); the database password is stored
  AES-GCM sealed and never returned. Read-only safety mode is on by default.
- New global scopes `beaconlabs.view`, `beaconlabs.ips.view`,
  `beaconlabs.manage`, `beaconlabs.settings`. See
  `docs/features/beaconlabs.md`.
  The JS API client gains `client/api/src/beaconlabs.js`. Merged into `v3`
  on 2026-12-15.
- BeaconLabs page in the frontend (`views/BeaconLabs.vue`,
  `components/beaconlabs/`, `utils/beaconlabs.js`): listed under Overview only
  while the integration is on and the user has `beaconlabs.view`. Tabs for
  overview, players (profile drawer), punishments, reports, whitelist, legal,
  anti-abuse, config files and logs; a setup screen while the proxy or database
  is missing; the settings live in Settings, Integrations (`#integrations`).
  Hotkey `g v`. Frontend only. Merged into `v3` on 2026-12-15 (the
  Integrations form from the admin-settings merge is kept; it now refreshes
  the sidebar entry after saving).
- BeaconLabs insights: the plugin's YAML is read the way SnakeYAML reads it
  (surrogate pair escapes, duplicate keys) and the plugin folder is matched
  case-insensitively, so "Import from config.yml" works on the default plugin
  config; the import takes an unsaved `pluginDir` and reports errors with the
  file path. New read endpoints `/players/:uuid/details`, `/players/:uuid/alts`,
  `/names` (optional cached Mojang lookup for online-mode UUIDs), `/ips/:ip`
  and `/activity`; IP lists carry the parsed AbuseIPDB answer as `info`. The
  page shows player heads (mc-heads.net, then minotar.net, then a local
  initial), a fuller player drawer, an IP drawer, resolved names and an
  activity section on the overview. Additive only.
- The BeaconLabs overview no longer runs a console command when it opens: the
  live proxy numbers load only when the user clicks the load button.

### Status page

- New admin page `/status` (sidebar *Overview*, hotkey `g h`): a summary
  strip, a "needs attention" list shown only when a node is offline, a server
  crashed or a disk, memory or CPU runs high, one row per node with trend
  line and bars, and a sortable server table that defaults to running
  servers; refreshes every 15 s only while visible (`views/Status.vue`,
  `utils/status.js`). See `docs/features/status.md`.
- New panel endpoint `GET /api/status` behind the new global scope
  `status.view`, and new daemon endpoint `GET /daemon/overview` (node token,
  feature flag `fugu-overview`). The panel asks each node once, concurrently,
  with a 4 s timeout and a 5 s shared cache on both sides (`overview/`); nodes
  without the endpoint (upstream PufferPanel) are shown as "limited" from
  `/daemon/features`. Stats are collected on demand only for running servers;
  the websocket-driven stats loop is unchanged. Minecraft player counts use a
  server list ping with a 1 s timeout (`query.MinecraftWithTimeout`).
- The daemon remembers in memory when a server started and whether its last
  exit was an unrequested crash (`servers/overview.go`); nothing is persisted.
- `services.Node.CallNodeBounded`: a node call whose whole duration, including
  the http/https probe (cached per node for 10 minutes), honours its context.
  The upstream `CallNode` is unchanged.

### Security hardening

- Archive compression and extraction (`files/compression.go`) go strictly through
  `FileServer` (`openat2` `RESOLVE_BENEATH` / `O_NOFOLLOW`): symlinks are never
  followed or archived (upstream stored nested symlinks as links), entries with
  `..` segments abort the extraction, setuid/setgid bits are not restored, and a
  failed archive leaves no partial file. Like upstream, creating an archive never
  overwrites an existing file. Server backups keep the upstream layout (one top
  folder named after the server).
- Panel-to-daemon server proxying (`web/api/servers.go`) answers 400 for request
  paths with `..` segments (upstream forwarded them; the daemon then cleaned the
  path) and escapes the forwarded path, so file names containing `?`, `#`, `%`
  or spaces reach the daemon intact. Daemon `DeleteBackup` (`servers/server.go`)
  only accepts plain backup file names inside the server's own backup folder.
- Non-admin users with `users.info.edit` / `users.perms.edit` /
  `users.roles.edit` can no longer edit, delete or strip permissions/roles from
  admin accounts, nor create, modify or delete roles containing scopes they do
  not hold (`web/api/users.go`, `web/api/usersadmin.go`, `web/api/roles.go`).
  Admins are unaffected.
- Automations (`automations/`) do not run for owners that are suspended,
  permanently locked or lack the `login` scope, and nested runs also need the
  scopes of every ancestor automation's owner.
- New template repositories (`services/templates.go`) need an `http://`/`https://`
  URL without embedded credentials and not pointing at link-local/metadata IPs.
  Repos added before keep loading unchecked. Template JSON and `README.md` are
  read strictly inside the repo folder (`os.OpenRoot`).
- Pointing a WebDAV target that has a stored password at another scheme or host,
  or turning off TLS verification (`services/fugubackup.go`), and changing the
  BeaconLabs database host or port or lowering its TLS mode
  (`beaconlabs/service.go`), now requires entering the password again (or
  removing it); the web UI asks for it. In the BeaconLabs `config.yml` editor,
  changing the database/Redis host keeps the redacted password only if it is
  typed again (`beaconlabs/configfiles.go`). WebDAV refuses HTTPS-to-HTTP
  redirects and link-local/cloud metadata addresses (`backup/target/webdav.go`).
  BeaconLabs YAML redaction follows aliases and `<<` merge keys, refuses anchored
  or non-scalar secrets instead of leaking them, and quotes flow indicators.
- Backup CLI restore (`backup/restore.go`) walks symlink chains component by
  component (also dangling ones) and rejects non-file entries in file components.
- Auth cookies (`web/auth/login.go`, `web/auth/logout.go`) use
  `panel.web.cookies.sameSite` (default `Strict`) and set `Secure` when the
  request is TLS or `panel.web.cookies.secure` is on (default off, so plain-http
  LAN logins keep working). 2FA and passkey login state is cleared after login
  and passkey challenges expire after 5 minutes. The password reset endpoints
  share the login rate limit and cap their body size.
- WebSocket upgrades (panel `/api/servers/:id/socket` and daemon socket) refuse a
  browser `Origin` that matches neither the request `Host`, `X-Forwarded-Host`
  nor `panel.settings.masterUrl`; requests without `Origin` (panel-to-daemon,
  also from upstream panels) are unaffected. `ValidateNode` compares in constant
  time and rejects empty tokens.
- BeaconLabs and daemon file-move JSON endpoints cap their body size, and
  `fugu.avatar` user settings must be a small (at most 512x512) image data URL.
- `fugu update` (`cmd/update.go`) and `scripts/install.sh` refuse HTTPS-to-HTTP
  redirects; `scripts/install.sh` uses a safe `EXIT` cleanup and stricter
  `SHA256SUMS` file name matching; `packaging/scripts/` no longer follow
  symlinks as root inside `/var/lib/fugu`. The web console escapes
  `companyName` in `[DAEMON]` markers and resolves `\r` before ANSI-to-HTML
  conversion (`client/frontend/src/utils/consoleLine.js`).
- Network catalog, spin-ups and the Software tab resolve "latest" Paper/Folia
  to the newest stable build instead of the newest alpha or beta build.
- The panel serves `/sw.js` (registered by the frontend) as JavaScript instead
  of answering with `index.html`, which logged a script error on every page.
- Deleting a passkey (`services/user.go`) only works for its owner, as upstream
  since commit `528ce67b`; database errors are reported instead of answering
  as if the passkey were gone. Passkeys also work when `panel.settings.masterUrl`
  has a port or a path or is `http://localhost` (upstream commit `d6a02715`); a value
  without a scheme gives a clear error.
