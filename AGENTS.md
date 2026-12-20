# AGENTS.md: guide for coding agents (and humans)

This repository is **Fugu**, a personal-use fork of
[PufferPanel](https://github.com/pufferpanel/pufferpanel) v3, a game server
management panel. It has a Go backend (panel + daemon in one binary) and a
Vue 3 / Vite frontend in `client/`. Licensed under Apache-2.0.

Read this file before making changes. The **compatibility** and **license**
rules below are mandatory.

---

## 1. Architecture overview

One Go binary (`cmd/`) can run as the **panel** (web UI, REST API, OAuth2
server, database), the **daemon** (runs game servers, files, SFTP), or both.
`panel.enable` and `daemon.enable` in `config.json` control which.

Go module path: `github.com/pufferpanel/pufferpanel/v3`. **Do not rename it.**
The repository root is itself a Go package (`package pufferpanel`), imported
as `github.com/pufferpanel/pufferpanel/v3`.

| Path | What lives there |
| --- | --- |
| `*.go` (repo root) | Core shared types: server definition (`server.go`, JSON `ServerDefinition`), `Variable`, `Environment` / `EnvironmentImpl`, `Operation` / `OperationFactory`, conditions, errors, version (`version.go`: `Version`, `Hash`, `Display`). |
| `cmd/` | Cobra CLI entry point (`main.go`). Commands: `run`, `runService` (systemd notify), `version`, `user add/edit`, `db upgrade` (`db migrate` is a stub), and the Fugu additions `backup create/verify/restore`, `migrate`, `rollback`, `update` (runs `scripts/install.sh`), `demo seed` and `demo warmup`. Commands that read config files themselves set the `skipConfigLoadAnnotation`. |
| `config/` | Config entries on top of viper (`entries.go`: every `config.json` key and its default). Env vars use the `PUFFER_` prefix with `.` → `_` (e.g. `PUFFER_PANEL_DATABASE_URL`); `FUGU_*` aliases are mirrored onto `PUFFER_*` and win (`env.go`, use `config.LookupEnv` / `config.IsPanelEnvVar`). Config file lookup: `--config` → `$FUGU_CONFIG` → `$PUFFER_CONFIG` → `/etc/fugu/config.json` → `/etc/pufferpanel/config.json` → `./config.json` (`LocateConfigFile`). |
| `beaconlabs/` | Optional BeaconLabsVelocity proxy plugin integration (plugin DB store, console actions, config files, logs); API in `web/api/beaconlabs.go`, docs in `docs/features/beaconlabs.md`. |
| `backup/` | Backup archive format, `fugu backup create/verify/restore`, and the PufferPanel → Fugu migration (`migrate.go`). `backup/target` (local/WebDAV backup targets, retention) and `backup/jobs` (scheduled server/panel backups, restores, job history) implement scheduled backups (`docs/features/backups.md`). |
| `demo/` | Demo instance: `Dockerfile.demo`, `compose.yaml`, `entrypoint.sh`, and the seeder (`demo/seed`, `fugu demo seed` and `fugu demo warmup`) with its templates, example server files and fake game server script. |
| `scripts/` | Debian migration and rollback scripts and their quick test with a fake systemctl (`scripts/test/run-migration-test.sh`). See `scripts/README.md`. |
| `test/e2e/migration/` | Full migration end-to-end test (`make test-migration`): upstream PufferPanel and Fugu `.deb`s, real systemd in debian/ubuntu containers, forced failures, rollback. |
| `web/` | Gin HTTP layer. `loader.go` registers all routes and embeds the built frontend (`client/frontend/dist`). Swagger annotations live here. |
| `web/api/` | Panel REST API under `/api` (`/nodes`, `/servers`, `/users`, `/templates`, `/self`, `/settings`, `/userSettings`, `/config`). |
| `web/auth/` | `/auth` login, logout, reauth, register, JWKS. |
| `web/oauth2/` | `/oauth2/token` and related endpoints. |
| `web/daemon/` | Daemon API under `/daemon` (server lifecycle, files, console, stats, backups, websocket at `/daemon/server/:serverId/socket`). |
| `web/tests/` | Integration tests that start the full router against a temporary SQLite DB (tracked even though `.gitignore` lists the folder). |
| `web/swagger/` | Generated Swagger docs (`docs.go` is tracked; regenerate with `swag init --pd --md . -o web/swagger -g web/loader.go`). |
| `middleware/` | Gin middleware: auth/scope checks, DB session, server-node resolution, version headers. |
| `models/` | GORM models and their API/view shapes (`*view.go`, `*api.go`). View structs define the JSON the API returns, so they are part of the compatibility contract. |
| `services/` | Business logic on top of models (users, servers, nodes, permissions, OAuth2, sessions, templates, backups, email, SFTP auth, tokens). |
| `database/` | Connection setup (`loader.go`: sqlite3 default, mysql, postgresql, sqlserver) and migrations (`upgrade.go`: gormigrate migrations + `AutoMigrate` of `dbObjects`). |
| `servers/` | Daemon side: loading server definitions from disk (`server_loader.go`), running them (`server.go`), environments (`env_loader.go`, `docker.go`, `tty.go` for host), install/run operations (`operation_process.go`), scheduler/tasks. |
| `operations/` | One package per install/run operation (`mkdir`, `download`, `mojangdl`, `steamgamedl`, `dockerpull`, …). Each exports a `Factory` with `Key()` and `Create()`; register new ones in `servers/operation_process.go`. The `Key()` strings are part of the template format, so never rename them. |
| `files/` | Sandboxed file system access for server folders (Linux `openat2`), compression, merged/shared FS. |
| `sftp/` | Built-in SFTP server (default `0.0.0.0:5657`). |
| `oauth2/` | OAuth2 helper/client code used by the daemon to validate tokens against the panel. |
| `servermove/` | Moving servers between nodes (panel side, admins only): checks, copy through the nodes' backup endpoints, switch, undo, rollback, cleanup, crash recovery. API in `web/api/moves.go`, network action in `network/action_move.go`; see `docs/features/server-move.md`. |
| `automations/` | Fugu's global automation engine (panel side): triggers, steps, run records, built-in templates. Talks to daemons only through existing daemon endpoints. API in `web/api/automations.go`; see `docs/features/automations.md`. |
| `scopes/` | Permission scope definitions (also listed in the Swagger header in `web/loader.go`). |
| `conditions/` | Expression evaluator used by conditional template steps. |
| `email/`, `assets/email/` | Email providers and HTML templates. |
| `logging/`, `utils/`, `sys/`, `query/`, `groups/`, `response/` | Logging, helpers, syscalls, game query protocols, OS group checks, HTTP response helpers. |
| `tools/` | Auxiliary programs (template tester, formatter, curseforge, unshare). |
| `systemd/` | Packaging: upstream `pufferpanel` package scripts (`systemd/scripts`), the `fugu` package scripts and default config (`systemd/fugu`), and the units (`systemd/servicefiles/pufferpanel.service`, `fugu.service`). |
| `client/frontend/` | Vue 3 SPA (Vite). `src/views` (pages), `src/components` (`ui/`, `server/`, `serverTypes/`, `template/`), `src/router`, `src/plugins` (api, i18n, theme, toast, …), `src/lang/<locale>/*.json` (i18n; managed via Crowdin, `crowdin.yml`), `src/themes/default` (SCSS theme), `public/` (favicon, `img/logo.svg`, fonts). |
| `client/api/` | Small JS API client (`ApiClient`, session stores) consumed by the frontend as the `pufferpanel` workspace package. |

Request flow, roughly: browser → `client/frontend` → `client/api` → `/api/*`
(panel, `web/api` → `services` → `models`/`database`) or `/daemon/*` (daemon,
`web/daemon` → `servers` → `operations`/environments/`files`). The panel and
daemon authenticate each other with OAuth2 client credentials.

## 2. Building and testing

The Go code is **Linux-only** (`openat2` and other syscalls). On macOS or
Windows, run Go tooling in Docker.

### Frontend first

`web/loader.go` embeds `client/frontend/dist`, which is gitignored. Any Go
build or test needs it to exist:

```bash
cd client
yarn install --frozen-lockfile   # Node 22, yarn 1
yarn build                       # builds client/api and client/frontend
```

If you didn't touch the frontend and a built `dist` already exists elsewhere,
copying it to `client/frontend/dist` is enough.

### Go (in Docker)

`make test-go` builds the frontend if `client/frontend/dist` is missing, then
runs `go vet ./...` and `go test ./...` in a `golang:1.27` container. By hand:

```bash
docker run --rm -v "$PWD":/src -v pp-gomod:/go/pkg/mod \
  -v pp-gocache:/root/.cache/go-build -w /src golang:1.27 go test ./...

# vet / build the binary the same way:
docker run --rm -v "$PWD":/src -v pp-gomod:/go/pkg/mod \
  -v pp-gocache:/root/.cache/go-build -w /src golang:1.27 \
  sh -c 'go vet ./... && go build -o /tmp/fugu ./cmd'
```

The named volumes cache modules and build output between runs. Use `--rm`,
and don't run several heavy containers at once on a small Docker VM.

The release build (`Dockerfile`, `.github/workflows/build.yml`) also
regenerates Swagger docs with `swag` and injects the version through
`-ldflags "-X github.com/pufferpanel/pufferpanel/v3.Version=… -X …Hash=…"`.

### Tests

- Go: put `*_test.go` files next to the code, table-driven where it fits
  (see `scopes/scopes_test.go`, `utils/*_test.go`, `files/filesystem_test.go`).
  API-level behaviour belongs in `web/tests/`, which spins up the router with
  SQLite.
- Frontend: there is no test runner yet. If you add real logic (not just
  markup), add vitest and tests for it.
- Shell scripts: add a test script (bats-style or plain `set -e` runner) that
  can run in a container, and keep them clean under shellcheck
  (`docker run --rm -v "$PWD":/mnt -w /mnt koalaman/shellcheck:stable <files>`).
  `scripts/test/run-migration-test.sh` is the example. Changes to the
  migration scripts, the fugu unit or the package scripts must also pass
  `make test-migration` (about five minutes, one heavy container at a time).
  Changes to `servermove/`, the daemon backup or scheduler endpoints must pass
  `make test-server-move` (two real nodes, about two minutes).
  Changes to `scripts/install.sh`, `packaging/repo/` or `updatecheck/` must
  pass `make test-install` (debian, ubuntu, fedora, rocky; see `docs/install.md`).
- `web/tests` takes several minutes; while iterating, run only the packages
  you touched.
- Every behaviour change or new feature needs tests where it makes sense.
  Build and run the tests for what you touched before calling it done, and
  never claim something works unless you ran it.

## 3. Compatibility rules (mandatory)

Fugu must stay a drop-in replacement for PufferPanel v3. All of the following
must stay compatible with upstream:

- **HTTP API**: routes, methods, request/response JSON shapes (`models/*view.go`,
  `models/*api.go`), status codes and error formats.
- **OAuth2 flow** and scopes (`scopes/`, `web/oauth2/`).
- **Websocket messages** on `/daemon/server/:id/socket`.
- **Database schema and migrations** (`database/upgrade.go`): never edit or
  remove an existing migration; only add new ones (new tables/columns that are
  nullable or have defaults).
- **Server definition JSON** (`server.go` and friends) and the **template
  format**, including operation `Key()` names.
- **`config.json` keys** (`config/entries.go`) and the **`PUFFER_*` env vars**.
- **On-disk data layout** (servers, backups, binaries, cache folders, SFTP key).

You **may add** (new endpoints, new optional JSON fields, new config keys with
safe defaults, `FUGU_*` env vars as aliases next to `PUFFER_*`, new CLI
commands). You **may not remove or rename** anything in the list above.

Golden tests guard this: `web/testdata/routes.golden` (routes, handler chains,
required scopes) and `testdata/contract.golden` (JSON/gorm/yaml field names).
An intentional, additive change regenerates them (`go test ./web -run
TestRouteTableGolden -update-routes`, `go test . -run TestWireContractGolden
-update-contract`); any other diff is a break.
`make test-upstream-compat` mixes Fugu with real upstream binaries in Docker.

## 4. Commit messages

Small, logical commits. Format, exactly:

```
type(optional-scope): short description
```

Types: `feat`, `fix`, `docs`, `perf`, `refactor`, `test`, `build`, `ci`,
`chore`, `style`. Examples:

```
feat(backup): add restore command
perf(api): avoid N+1 in server list
docs: add AGENTS.md
```

## 5. License and trademark rules

- The project is Apache-2.0. **Do not modify `LICENSE`.**
- **Keep every existing copyright and license header** in source files.
- `NOTICE` holds the attribution to PufferPanel; keep it and ship it with any
  distribution.
- Record notable changes to upstream behaviour in `FORK.md` (Apache-2.0
  §4(b)). Git history is the detailed record.
- **Do not use PufferPanel logos or trademarks as Fugu branding** (§6 grants
  no trademark rights). Saying "fork of PufferPanel" or "compatible with
  PufferPanel" is fine; PufferPanel artwork as Fugu's logo is not.
- Don't add dependencies with licenses incompatible with Apache-2.0.

## 6. Where branding lives

The backend is already renamed (CLI `fugu`, `Display`, Swagger, `companyName`
default, Docker image, `fugu` package); the frontend is in progress. When
renaming user-visible "PufferPanel" strings to "Fugu", check these places.
Leave identifiers that are part of the compatibility contract alone (module
path, config keys, `PUFFER_*` env vars, `/etc/pufferpanel` and
`/var/lib/pufferpanel` default paths, DB contents, API fields).

- `version.go`: `ProductName` and `Display` (`"Fugu <version> (<hash>)"`).
- `cmd/main.go`: root command `Use` / `Short`.
- `config/entries.go`: defaults for `panel.settings.companyName` (`"Fugu"`)
  and `panel.settings.defaultTheme` (stays `"PufferPanel"`: it is the
  bundled theme's identifier). Existing installs keep their stored values.
- `web/loader.go`: Swagger `@title`, `@description`, `@contact.*` annotations;
  `web/api/config.go` (Swagger example value).
- `cmd/version.go`: command description.
- `groups/const.go`: `PufferPanelGroup` OS group name.
- `client/frontend/src/main.js`: theme name/defaults, `window.pufferpanel`,
  console banner.
- `client/frontend/public/`: `favicon.ico`, `favicon.png`, `img/logo.svg`,
  `img/appicons`, `img/heros`. The PWA manifest (`/manifest.json`, `webManifest`
  in `web/loader.go`) takes its name from `panel.settings.companyName`.
- `client/frontend/src/lang/*/*.json`: UI strings (edit `en_US` first; other
  locales come from Crowdin).
- `assets/email/*.html`, `assets/email/emails.json`: email templates.
- `systemd/` (unit file, Debian scripts), `Dockerfile`, `entrypoint.sh`,
  `config.docker.json`, `config.linux.json`: binary and service names and paths.
- `README.md`, `NOTICE`, `FORK.md`, `docs/`.

## 7. Docs map

- `README.md`: what Fugu is, quick start.
- `docs/migration.md`: moving from PufferPanel to Fugu, backups.
- `docs/demo.md`: local demo instance and `make demo*` targets.
- `docs/features/`: API and UI notes per Fugu feature (e.g. `identity.md`, `automations.md`, `beaconlabs.md`, `backups.md`, `server-move.md`, `profile-settings.md`, `server-software.md`).
- `scripts/README.md`: backup archive format and the Debian migration scripts.
- `Makefile`: developer shortcuts (`make help`).
- `FORK.md`: modification log versus upstream.
- `api.md`: Swagger description markdown (included through `--md .`).
- `.github/CONTRIBUTING.md`, `SECURITY.md`: contributing and security reports
  (go to this fork, not upstream).
