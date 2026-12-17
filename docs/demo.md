# Fugu demo instance

A throwaway Fugu install you can click through locally. It is one small
container holding the panel and the daemon in one process, backed by sqlite and
filled with demo users, templates and servers. Some of the servers really run:
they are a tiny bash script that pretends to be a game server, so you need no
downloads, no Java and no Docker-in-Docker.

**Never point this at real data.** The demo uses fixed, public passwords, and
the seeder refuses to run unless you tell it explicitly that the instance is a
demo (see [Safety](#safety)).

## Requirements

- Docker with Compose v2 (Docker Desktop on macOS works, Apple Silicon and
  Intel). The container is capped at 256 MB and uses about 30 MB when idle
  (see [Measured numbers](#measured-numbers)).
- `make`.
- For `make demo-dev` only: Node 22 and yarn 1 on the host.

## Quick start

```sh
make demo
```

This builds the image (about 6 minutes the first time, a few seconds after
that), starts it and waits until the healthcheck passes. Then open
<http://localhost:8080> and log in:

| Account               | Password   | What it can do                                                  |
|-----------------------|------------|-----------------------------------------------------------------|
| `admin@fugu.local`    | `fugudemo` | Panel administrator: everything                                 |
| `operator@fugu.local` | `fugudemo` | Can create servers, view templates and nodes, owns 5 servers   |
| `moderator@fugu.local`| `fugudemo` | Start/stop, console and commands on *Pufferfish Survival* only |
| `player@fugu.local`   | `fugudemo` | Read-only console and stats on *Reef Lobby* and *Survival*; view access to *Build Event* that ends 48 h after seeding |
| `newbie@fugu.local`   | `fugudemo` | Can log in, has no servers                                      |

There is also an OAuth2 client for the API, which acts as the admin:
`fugu-demo-admin` / `fugu-demo-secret` (grant type `client_credentials`).
When you seed with your own password (`FUGU_DEMO_PASSWORD` or `--password`),
the client secret is that password instead of `fugu-demo-secret`.

| Command          | What it does                                                          |
|------------------|-----------------------------------------------------------------------|
| `make demo`      | Build and start the demo (data is kept between runs)                  |
| `make demo-down` | Stop and remove the container. The data volume is kept                |
| `make demo-reset`| Delete the data volume and start again from freshly seeded data       |
| `make demo-logs` | Follow the container logs                                             |
| `make demo-dev`  | Demo backend plus the vite dev server with hot reload (see below)     |

Override the ports with `FUGU_DEMO_PORT=9090 make demo` (web) and
`FUGU_DEMO_SFTP_PORT` (SFTP, default 5657).

## What is seeded

| Server                | Template            | State                | Notes                                                       |
|-----------------------|---------------------|----------------------|-------------------------------------------------------------|
| Reef Lobby            | `fugu-demo-game`    | running (autostart)  | Fake game server                                            |
| Pufferfish Survival   | `fugu-demo-game`    | running (autostart)  | Fake game server, shared with moderator and player          |
| Creative Sandbox      | `fugu-demo-game`    | stopped              | Fake game server. Console shows one start/stop cycle        |
| Crashy McCrashface    | `fugu-demo-crashy`  | crashed              | Starts, then "crashes" (exit code 1) after about 18 seconds |
| Vanilla Minecraft     | `minecraft-java`    | not installed        | Real template. Install and start would download Minecraft  |
| Network Proxy         | `minecraft-java`    | stopped              | Minecraft network: Velocity proxy listing the three below   |
| Network Lobby         | `minecraft-java`    | stopped              | Minecraft network: Paper backend with plugins               |
| Network Survival      | `minecraft-java`    | stopped              | Minecraft network: Paper backend with plugins               |
| Build Event           | `minecraft-java`    | stopped              | Minecraft network: temporary ASP backend (7 days)           |
| Terraria Night        | `terraria`          | not installed        | Real template, has no users (only the admin sees it)        |

The states are those right after a start, once the warm-up below is done.

The seeder also creates:

- the four templates above, in the local template repository;
- a second node, *Remote node (offline demo)*, pointing at
  `remote.fugu.invalid`, so you can see what an unreachable node looks like.
  No servers are placed on it;
- the OAuth2 client listed above;
- example files in every server folder, so the file manager has something to
  show: `server.properties`, `whitelist.json`, `ops.json`,
  `banned-players.json`, `logs/latest.log`, a `world/` folder and a plugin
  config on the fake game servers, a crash report on *Crashy McCrashface*,
  `eula.txt` on *Vanilla Minecraft* and `serverconfig.txt` on *Terraria
  Night*. They live in `demo/seed/files/<server id>/` and are only written
  when the server itself is created, so files you delete stay deleted.
- a small Minecraft network for the network screens and the Software tab:
  `velocity.toml` on *Network Proxy*, Paper version files on the lobby and
  survival backends, and small generated jars (the server jar and plugins such as
  LuckPerms, ViaVersion and the BeaconLabs plugins, at slightly old versions
  so updates show up). The jars hold only what Fugu reads (manifest, plugin
  descriptors), so these servers never start: the demo image cannot run
  Java anyway. *Build Event* runs AdvancedSlimePaper (ASP) with the ASP
  plugin, so its Software tab shows ASP builds from InfernalSuite and offers a
  switch to Paper or Purpur. It is a temporary server that expires seven days
  after seeding or after 30 minutes without players.

All servers use the `standard` (host process) environment.

### Console history (warm-up)

Console output only lives in the daemon's memory, so after every container
start the consoles would be empty. Once the panel answers, the entrypoint runs
`fugu demo warmup --password "$FUGU_DEMO_PASSWORD"` in the background (the
client secret derives from the seed password, see above). Through the regular
API, as the demo OAuth2 client, it:

- sends `say` and `op` to *Reef Lobby* and `say`, `tps` and `save` to
  *Pufferfish Survival*;
- starts *Creative Sandbox*, sends `help`, `say` and `save`, then stops it;
- starts *Crashy McCrashface* and leaves it to crash on its own.

It takes about 5 seconds (the crash follows about 18 seconds after the start)
and logs to the container output (`make demo-logs`). Set `FUGU_DEMO_WARMUP=0`
to skip it. Like the seeder, it refuses to run without `FUGU_DEMO=1` or
`--i-know-this-is-demo`.

### The fake game server

`fugu-demo-game` runs `bash fugu-demo-server.sh`. The script is written into
the server folder before every start, so editing it in the file manager has no
lasting effect. It prints startup lines in the style of a Minecraft log, lets
fake players join and leave, posts chat lines, and answers these console
commands:

| Command          | Output                                        |
|------------------|-----------------------------------------------|
| `help`           | List of commands                              |
| `list`           | Players online                                |
| `say <message>`  | `[Server] <message>`                          |
| `tps`            | Fake TPS numbers                              |
| `save`           | Fake save messages                            |
| `kick <player>`  | Kicks a fake player if they are online        |
| `op <player>`    | Fake "made operator" line                     |
| `crash`          | Fake OutOfMemoryError, exits with code 1      |
| `stop`           | Clean shutdown. The panel's Stop button sends this |

The server variables `motd`, `maxplayers` and `world` change what the script
prints. `port` is cosmetic: the script opens no sockets. Environment variables
`FUGU_DEMO_TICK` (seconds between random events, default 6) and
`FUGU_DEMO_CRASH_AFTER` (crash after N ticks, used by the crashy template) can
be set in the template's run environment.

## Using the API

```sh
# Token for the demo admin client
TOKEN=$(curl -s -X POST http://localhost:8080/oauth2/token \
  -d grant_type=client_credentials \
  -d client_id=fugu-demo-admin -d client_secret=fugu-demo-secret \
  | sed -E 's/.*"access_token":"([^"]+)".*/\1/')

# List servers
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/servers

# Start a server, send a command, read the console (logs are base64)
curl -s -X POST -H "Authorization: Bearer $TOKEN" "http://localhost:8080/api/servers/demo-creative/start?wait=true"
curl -s -X POST -H "Authorization: Bearer $TOKEN" --data 'list' http://localhost:8080/api/servers/demo-creative/console
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/servers/demo-creative/console \
  | python3 -c 'import sys,json,base64; print(base64.b64decode(json.load(sys.stdin)["logs"]).decode())'

# Stop it again
curl -s -X POST -H "Authorization: Bearer $TOKEN" "http://localhost:8080/api/servers/demo-creative/stop?wait=true"

# Session login, the way the web UI does it
curl -s -c cookies.txt -X POST http://localhost:8080/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@fugu.local","password":"fugudemo"}'
```

Live console output comes over a websocket at
`ws://localhost:8080/api/servers/<id>/socket?console&stats&status`, with the
session cookie or the bearer token. Messages look like
`{"type":"console","data":{"logs":"<base64>","epoch":0}}`. For example with
Node 22 (its built-in `WebSocket` accepts headers):

```sh
node -e '
const ws = new WebSocket("ws://localhost:8080/api/servers/demo-survival/socket?console",
  { headers: { Authorization: "Bearer " + process.env.TOKEN } })
ws.onmessage = e => { const m = JSON.parse(e.data); if (m.type === "console") process.stdout.write(Buffer.from(m.data.logs, "base64")) }
setTimeout(() => process.exit(0), 15000)'
```

## Frontend development: `make demo-dev`

```sh
make demo-dev
```

This starts (or reuses) the demo container, installs the client dependencies
if needed, builds `client/api`, then runs the vite dev server in the
foreground at <http://localhost:5173>. Edits under `client/frontend/src` reload
in the browser right away.

If another vite dev server already uses port 5173 (vite binds `localhost`,
so two of them can end up on `127.0.0.1` and `::1` without noticing), pick
another port with `make demo-dev VITE_PORT=5174`.

The dev server proxies backend routes to the container: `/api` (with
websockets, so the console works), `/auth`, `/oauth2`, `/daemon`, `/theme`,
`/swagger` and `/manifest.json`. Browser page loads (`GET` with
`Accept: text/html`) are still served by vite, so SPA routes such as
`/auth/login` keep working. The proxy target defaults to
`http://localhost:8080`. Set `FUGU_DEV_BACKEND` to use another panel, for
example `FUGU_DEV_BACKEND=http://192.168.1.10:8080 yarn vite` in
`client/frontend`.

If you change `client/api`, rebuild it with `cd client && yarn --cwd api build`
(vite then picks up the new build). Changes to Go code need `make demo` again
to rebuild the image.

## How it works

- `demo/Dockerfile.demo` is a three-stage build: `node:22-alpine` builds the
  frontend (without source maps), `golang:1.27-alpine` builds a stripped
  `fugu` binary with the frontend embedded, and the runtime is `alpine` plus
  `bash` and CA certificates. The yarn cache, Go module cache and Go build
  cache are BuildKit cache mounts, so they survive layer invalidation.
- The image builds natively on Apple Silicon (arm64) and on x86_64. The
  frontend stage runs on the build platform, so a cross build such as
  `docker buildx build --platform linux/amd64 -f demo/Dockerfile.demo .` on
  an arm64 Mac only emulates the Go build (cgo for sqlite), not yarn.
- The Go stage copies the repository without `client/`, `docs/` and the
  top-level Markdown files, so frontend or docs edits do not invalidate the
  Go build layer.
- `GOMEMLIMIT=48MiB` and `GOGC=50` keep the Go heap small. Compose caps the
  container at 256 MB and runs it with `init: true`, so tini is PID 1 and
  reaps the detached warm-up and any orphaned game server processes.
- `demo/entrypoint.sh` copies `demo/config.demo.json` into the data volume on
  first start (it turns the Minecraft network screen on, which Fugu leaves
  off by default), runs `fugu demo seed`, starts `fugu demo warmup` in the
  background, then execs `fugu run`. Seeding is idempotent, so it runs on
  every start and only fills in what is missing.
  Set `FUGU_DEMO_SEED=0` to skip it, and `FUGU_DEMO_PASSWORD` to choose the
  password for new demo accounts (both are passed through by
  `demo/compose.yaml`, e.g. `FUGU_DEMO_PASSWORD=secret make demo-reset`;
  the login hint `make demo` prints still says `fugudemo`).
- All state (sqlite database, server folders, logs) lives in the
  `fugu-demo_fugu-demo-data` volume, mounted at `/var/lib/fugu`.
- The seeder (`demo/seed`) creates everything through the regular services:
  users, permissions, templates, nodes, servers and OAuth2 clients. Server
  definitions on disk are written with the daemon's own server loader. The
  result is the same as clicking through the UI, and is compatible with
  upstream PufferPanel v3.

## Measured numbers

Measured on 2026-12-15 on an Apple Silicon Mac (M1 Pro, Docker Desktop
29.10.1, VM with 8 CPUs and 7.7 GiB), building `linux/arm64`:

| What                                                         | Result                                                  |
|--------------------------------------------------------------|---------------------------------------------------------|
| Cold build: new BuildKit builder, no caches, base images pulled | 6 min 17 s (yarn install 116 s, `go mod download` 111 s and `go build` 115 s; frontend and Go stages run in parallel) |
| `make demo` again, nothing changed                            | 8 to 20 s (base image metadata lookups vary), healthy 1.3 s after the container started |
| `make demo` after a Go change                                 | 31 s                                                    |
| `make demo` after a frontend change                           | 59 s (frontend rebuild, then Go relink)                 |
| `make demo-reset` (wipe, seed, start)                         | 5 s, warm-up done 4 s later                             |
| `make demo-down`                                              | 2.5 s                                                   |
| Image size                                                    | 135 MB on disk, 38.5 MB compressed; the `fugu` binary is 82 MB of that |
| Idle memory, 2 servers running, 3 min after start              | 30 MiB (`docker stats --no-stream fugu-demo`), CPU under 0.3 % |
| Cross build `--platform linux/amd64` on the same Mac          | 11 min 21 s, almost all of it the emulated `go build`   |

## Safety

`fugu demo seed` and `fugu demo warmup` refuse to run unless one of these is
true:

- you pass `--i-know-this-is-demo`;
- the environment variable `FUGU_DEMO` is `1`, `true`, `yes` or `on`.

The demo image sets `FUGU_DEMO=1`. Nothing else in Fugu reads it.

Independently of the flag and the variable, the seeder refuses to touch a
database that holds any account or server it did not create itself, unless that
database was seeded before (then accounts and servers added while trying out the
demo are fine). So it cannot add the well-known demo logins to an installation
that is in use. The offline demo node gets a random secret.

You can seed an existing (non-production!) install directly:

```sh
fugu demo seed --i-know-this-is-demo [--password secret] [--no-server-files]
```

`--no-server-files` writes database rows only and skips the daemon's server
definitions. Use it when the daemon runs on another host. Existing users keep
their passwords. The demo scopes are added to the existing permissions, and
nothing is ever removed.

## Tests

```sh
make test-go                                   # all Go tests, in Docker
docker run --rm -v "$PWD":/src -w /src golang:1.27 go test ./demo/...
```

`demo/seed/seed_test.go` seeds a temporary sqlite database and checks the
record counts, the permissions of every demo user, that the passwords and the
OAuth2 client work, that a second run changes nothing, the server definitions
and example files on disk, the production guard, and the fake server script
itself (by running it with bash). `demo/seed/warmup_test.go` runs the warm-up
against a fake panel and checks the order of the API calls, retries while the
panel or a server is not ready yet, and error handling.
