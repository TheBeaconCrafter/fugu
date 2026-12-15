# Fugu

Fugu is a personal-use fork of [PufferPanel](https://github.com/pufferpanel/pufferpanel),
a web-based game server management panel. The name is the Japanese word for
pufferfish, a nod to the project it comes from.

> **Thank you, PufferPanel.** Fugu exists because the PufferPanel authors and
> contributors spent years building and maintaining a great, free, open-source
> panel. All of the hard parts (daemon, server templates, SFTP, OAuth2,
> permissions and more) are their work. If you want a supported, community-backed
> panel, use upstream:
>
> - Upstream source: <https://github.com/pufferpanel/pufferpanel>
> - Upstream website and docs: <https://pufferpanel.com> / <https://docs.pufferpanel.com>

**Fugu is not affiliated with, endorsed by, or supported by the PufferPanel
project.** "PufferPanel" and its logos are the property of their respective
owners and are used here only to describe where Fugu comes from. Please do not
report Fugu issues to the PufferPanel team.

## What is Fugu?

Like PufferPanel, Fugu lets you manage many game servers (Minecraft, Steam
games, and anything else a template can describe) from one web interface. You
can host servers yourself and give other users access to them. It is one Go
binary that serves the panel (web UI and API) and the daemon (runs the servers,
SFTP).

Fugu stays **compatible with PufferPanel v3**. The HTTP API, OAuth2 flow,
websocket messages, database schema, server and template JSON formats,
`config.json` keys and on-disk data layout are unchanged. Fugu only adds things.
Existing clients, templates and data should keep working.

## What's different?

Fugu is a hobby fork. These are the areas it focuses on (some still in
progress, see [FORK.md](FORK.md) for what has actually changed):

- **Modern UI**: a refreshed frontend, inspired by
  [Pelican Panel](https://pelican.dev).
- **Migration and backup tooling**: a `fugu backup create` / `fugu backup restore`
  CLI, `fugu migrate`, and a Debian helper script to move an existing
  PufferPanel install over to Fugu. See [docs/migration.md](docs/migration.md).
- **Performance work**: fewer redundant queries and lighter hot paths in the API
  and daemon.
- **Local demo instance**: one command to start a throwaway panel to look around.
  See [docs/demo.md](docs/demo.md).
- **Fugu naming**: the binary, command and service are called `fugu`.
  `FUGU_*` environment variables work next to the existing `PUFFER_*` ones
  (`FUGU_*` wins when both are set), so upstream setups keep working.

## Quick start

Install or upgrade on Debian, Ubuntu, Fedora, RHEL, Rocky or Alma (amd64, arm64):

```bash
curl -fsSL https://raw.githubusercontent.com/TheBeaconCrafter/pufferpanel/v3/scripts/install.sh | sudo bash
```

It adds the signed Fugu apt/dnf repository, so later updates come with
`apt upgrade` / `dnf upgrade`; `fugu version --check` tells you when one is out.
Options (`--dry-run`, `--version`, `--no-repo`, `--migrate`) and manual setup:
[docs/install.md](docs/install.md).

Packages: `.deb` and `.rpm` for amd64 and arm64 are built by CI and attached to
tagged releases (or build them yourself with `make packages`, see
[packaging/README.md](packaging/README.md)). They install next to an existing
`pufferpanel` package. To build from source:

```bash
# 1. Build the frontend (Node 22 + yarn 1)
cd client
yarn install --frozen-lockfile
yarn build
cd ..

# 2. Build the binary (Linux only, see "Development" below for macOS/Windows)
go build -o fugu ./cmd

# 3. Create the database and an admin user, then start the panel
./fugu db upgrade
./fugu user add --admin   # prompts for anything not given via --name/--email/--password
./fugu run
```

The panel listens on `http://localhost:8080` by default and SFTP on port `5657`.
Settings are read from `config.json`: the path passed with `--config`, else
`$FUGU_CONFIG`, else `$PUFFER_CONFIG`, else the first of
`/etc/fugu/config.json` and `/etc/pufferpanel/config.json` that exists, else
`./config.json`. The keys are the same as in PufferPanel, so the
[upstream configuration docs](https://docs.pufferpanel.com) still apply.

A container image can be built with the included `Dockerfile`
(`docker build -t fugu .`). It runs `/pufferpanel/bin/fugu` (with a
`pufferpanel` symlink) and keeps the upstream volume paths
(`/etc/pufferpanel`, `/var/lib/pufferpanel`, `/var/log/pufferpanel`).

Run `./fugu --help` for all commands. Besides the upstream ones (`run`, which
the help list hides, `runService`, `user`, `db`, `version`) Fugu adds
`backup`, `migrate`, `rollback` and `demo`.

## Migrating from PufferPanel

Fugu reads PufferPanel v3 data as-is. `fugu migrate` takes a full backup,
then copies a PufferPanel install to Fugu's own paths (`/etc/fugu`,
`/var/lib/fugu`, ...) without modifying the original, so you can roll back.
On a packaged install, `sudo fugu migrate` does the whole switch from
`pufferpanel.service` to `fugu.service`, with automatic rollback;
`fugu migrate --copy-only` only copies the data. `sudo fugu rollback`
switches back to PufferPanel the same way (Fugu is backed up first, and
started again if PufferPanel does not come up).
`fugu backup create|verify|restore` handles full backups. See
[docs/migration.md](docs/migration.md).

## Local demo

To try Fugu without touching a real install, run `make demo` (Docker Compose
v2 required). It builds a single small container with seeded demo users and
servers at <http://localhost:8080> (login `admin@fugu.local` / `fugudemo`).
`make demo-down`, `make demo-reset`, `make demo-logs` and `make demo-dev`
(vite dev server with hot reload against the demo backend) manage it; `make
help` lists all targets. See [docs/demo.md](docs/demo.md).

## Development

- **Go backend**: the code is Linux-only (it uses `openat2` and other Linux
  syscalls), so on macOS/Windows run Go tooling in Docker:

  ```bash
  # web/loader.go embeds client/frontend/dist; this builds it first if missing,
  # then runs go vet and go test in a golang:1.27 container
  make test-go
  ```

  The same by hand:

  ```bash
  docker run --rm -v "$PWD":/src -v pp-gomod:/go/pkg/mod \
    -v pp-gocache:/root/.cache/go-build -w /src golang:1.27 \
    sh -c 'go vet ./... && go test ./...'
  ```

- **Frontend**: Vue 3 + Vite in `client/` (yarn workspaces: `client/frontend`
  for the UI and `client/api` for the JS API client). Use `yarn build` or
  `yarn dev` from `client/`.

- **Coding agents and contributors**: read [AGENTS.md](AGENTS.md) for the
  architecture, the compatibility rules and the commit message format.

Issues and pull requests go to this fork's GitHub repository, not to upstream.
See [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md).

## License

Fugu is licensed under the [Apache License 2.0](LICENSE), the same as
PufferPanel. It includes software from the PufferPanel project, Copyright
PufferPanel and contributors. See [NOTICE](NOTICE) for attribution and
[FORK.md](FORK.md) for a summary of what Fugu has changed. Original copyright
and license headers are kept in all files.

Some JavaScript and CSS is licensed under MIT, Apache 2.0, or GPL licenses;
see the headers in those files. Some images are Copyright (c) their respective
owners.
