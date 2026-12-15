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
- **Fugu naming**: the binary, command and service are called `fugu`. For
  compatibility, the existing `PUFFER_*` environment variables still work, and
  `FUGU_*` aliases are being added next to them.

## Quick start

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
`$PUFFER_CONFIG`, else `/etc/pufferpanel/config.json` if it exists, else
`./config.json`. The keys are the same as in PufferPanel, so the
[upstream configuration docs](https://docs.pufferpanel.com) still apply.

A container image can be built with the included `Dockerfile`
(`docker build -t fugu .`).

## Migrating from PufferPanel

Fugu reads PufferPanel v3 data as-is, so moving over means backing up the old
install, putting Fugu in place, and pointing it at the same config and data.
The recommended steps and tools are in [docs/migration.md](docs/migration.md).
**Always take a backup first.**

## Local demo

To try Fugu without touching a real install, start the local demo instance
(`make demo`, using Docker Compose under `demo/`). See [docs/demo.md](docs/demo.md).

## Development

- **Go backend**: the code is Linux-only (it uses `openat2` and other Linux
  syscalls), so on macOS/Windows run Go tooling in Docker:

  ```bash
  # web/loader.go embeds client/frontend/dist, so build the frontend first
  (cd client && yarn install --frozen-lockfile && yarn build)

  docker run --rm -v "$PWD":/src -v fugu-gomod:/go/pkg/mod \
    -v fugu-gocache:/root/.cache/go-build -w /src golang:1.27 go test ./...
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
