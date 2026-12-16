<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
  <img alt="Fugu" src="docs/images/logo-light.svg" width="260">
</picture>

**A modern, self-hosted game server panel.**<br>
A personal-use fork of [PufferPanel](https://github.com/pufferpanel/pufferpanel) with a new UI, automations,
scheduled backups and a one-command migration path, while staying compatible with PufferPanel v3.

[![CI](https://github.com/TheBeaconCrafter/pufferpanel/actions/workflows/ci.yml/badge.svg?branch=v3)](https://github.com/TheBeaconCrafter/pufferpanel/actions/workflows/ci.yml)
[![Build](https://github.com/TheBeaconCrafter/pufferpanel/actions/workflows/build.yml/badge.svg?branch=v3)](https://github.com/TheBeaconCrafter/pufferpanel/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/TheBeaconCrafter/pufferpanel?label=release)](https://github.com/TheBeaconCrafter/pufferpanel/releases/latest)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

[Install](#install) · [Migrate from PufferPanel](#migrating-from-pufferpanel) · [Try the demo](#try-it-locally) · [Docs](docs/) · [What changed](FORK.md)

<br>

<img alt="The Fugu server list with game banners, live status and quick actions" src="docs/images/servers.png" width="900">

</div>

## Why Fugu?

Fugu (Japanese for pufferfish) keeps everything that makes PufferPanel good, the daemon, templates,
SFTP, OAuth2 and permissions, and focuses on the parts you touch every day: the interface and running
a panel over time.

It is a **drop-in replacement for PufferPanel v3**. The HTTP API, OAuth2 flow, websocket messages,
database schema, server and template formats, `config.json` keys and on-disk layout are unchanged;
Fugu only adds things. Existing clients, templates, nodes and data keep working, and you can switch
back at any time.

## Features

**A new interface**
- Server tiles with game banners, live CPU and memory, and start, stop and console from the list
- A server view with its own sidebar (console, files, statistics, backups, settings, users), revertable per user
- Custom banner images and icons per server, readable slugs in URLs, and nicknames for nodes
- Four colour themes (Fugu, Harbor, Woodland, Ember) in light and dark, and a custom panel icon
- Panel-wide search (<kbd>/</kbd>), keyboard shortcuts and a responsive layout down to phone size

**Day-to-day management**
- **File manager** with drag and drop uploads (folders included), drag-to-move and bulk actions ([docs](docs/features/file-manager.md))
- **Automations**: multi-step workflows on a schedule or an event, such as broadcast a warning, wait, stop, back up and start again ([docs](docs/features/automations.md))
- **Scheduled backups** of servers and the panel to a local folder or WebDAV, with retention that drops old backups ([docs](docs/features/backups.md))
- **Users and roles**: invitations, roles, per-server permissions, admin controls and an audit log ([docs](docs/features/users.md))
- **Account settings**: profile picture, time zone, language, date format, theme and sessions ([docs](docs/features/profile-settings.md))
- **BeaconLabs** (optional): a full UI for the [BeaconLabsVelocity](https://github.com/TheBeaconCrafter/BeaconLabsVelocity) proxy plugin, behind its own permission ([docs](docs/features/beaconlabs.md))

**Operations**
- One-command install and updates through apt or dnf, with `.deb` and `.rpm` packages for amd64 and arm64
- `fugu migrate` and `fugu rollback` switch between PufferPanel and Fugu in one command each, with a disk space and time check up front and automatic recovery
- `fugu backup create | verify | restore` for full backups of config, database, servers and keys
- Faster API hot paths (the server list serves about 10x more requests per second, see [docs/performance.md](docs/performance.md))
- `FUGU_*` environment variables next to the existing `PUFFER_*` ones

## Screenshots

<table>
  <tr>
    <td width="50%"><img alt="Server console" src="docs/images/console.png"><br><sub><b>Console</b>: live output, command history and resource usage</sub></td>
    <td width="50%"><img alt="File manager" src="docs/images/files.png"><br><sub><b>Files</b>: drag and drop, move, edit and archive (light theme)</sub></td>
  </tr>
  <tr>
    <td width="50%"><img alt="Automation editor" src="docs/images/automations.png"><br><sub><b>Automations</b>: a nightly backup that warns players first</sub></td>
    <td width="50%"><img alt="Panel settings" src="docs/images/settings.png"><br><sub><b>Settings</b>: organised into tabs</sub></td>
  </tr>
</table>

## Install

On Debian 12+, Ubuntu 22.04+, Fedora or RHEL/Rocky/Alma 9 (amd64 or arm64):

```bash
curl -fsSL https://raw.githubusercontent.com/TheBeaconCrafter/pufferpanel/v3/scripts/install.sh | sudo bash
```

The script installs the `fugu` package from the Fugu apt/dnf repository, or from the latest GitHub
release (checked against its `SHA256SUMS`) when the repository is not available. Update later
with `sudo fugu update` (it runs the same script); `fugu update --check` only tells you whether a
new version is out. Then:

```bash
sudo systemctl enable --now fugu
sudo runuser -u fugu -- fugu --config /etc/fugu/config.json user add --admin
```

The panel listens on `http://localhost:8080`, SFTP on port `5657`. Options (`--dry-run`,
`--version`, `--no-repo`, `--migrate`) and manual setup: [docs/install.md](docs/install.md).
Packages can also be downloaded from the [releases](https://github.com/TheBeaconCrafter/pufferpanel/releases)
or built with `make packages` ([packaging/README.md](packaging/README.md)).

<details>
<summary>Docker and building from source</summary>

A container image can be built with the included `Dockerfile` (`docker build -t fugu .`). It runs
`/pufferpanel/bin/fugu` (with a `pufferpanel` symlink) and keeps the upstream volume paths
(`/etc/pufferpanel`, `/var/lib/pufferpanel`, `/var/log/pufferpanel`).

```bash
# 1. Build the frontend (Node 22 + yarn 1)
cd client && yarn install --frozen-lockfile && yarn build && cd ..

# 2. Build the binary (Linux only; see Development for macOS/Windows)
go build -o fugu ./cmd

# 3. Create the database and an admin user, then start the panel
./fugu db upgrade
./fugu user add --admin
./fugu run
```

Settings are read from `config.json`: the path passed with `--config`, else `$FUGU_CONFIG`, else
`$PUFFER_CONFIG`, else the first of `/etc/fugu/config.json` and `/etc/pufferpanel/config.json` that
exists, else `./config.json`. The keys are the same as in PufferPanel, so the
[upstream configuration docs](https://docs.pufferpanel.com) still apply.

</details>

## Migrating from PufferPanel

Install the `fugu` package next to your existing PufferPanel, then:

```bash
sudo fugu migrate --dry-run   # checks everything, changes nothing
sudo fugu migrate             # PufferPanel -> Fugu
sudo fugu rollback            # Fugu -> PufferPanel, if you want to go back
```

Before anything is stopped, `fugu migrate` shows the size of the data, the free and needed disk
space, an estimated duration and how long PufferPanel and its game servers will be offline, and
refuses if the disk is too small. It then stops PufferPanel cleanly, copies the installation to
Fugu's paths with the same config and port, and starts Fugu. If Fugu does not come up, PufferPanel
is started again automatically. PufferPanel's own files are never modified, so no backup is taken
unless you pass `--backup` (it needs as much space again as the data).

`fugu rollback` does the reverse: it starts PufferPanel and returns to Fugu if PufferPanel fails to
start; Fugu's files stay on disk (`--backup` to also archive them). You can switch back and forth as
often as you like; migrating again moves the previous Fugu data aside to `/var/lib/fugu.replaced-<time>`
instead of deleting it. Details, options and the offline `--copy-only` mode:
[docs/migration.md](docs/migration.md).

## Try it locally

```bash
make demo
```

This starts one small container with demo users and servers at <http://localhost:8080>
(login `admin@fugu.local` / `fugudemo`). `make demo-dev` adds a hot-reloading frontend,
`make demo-reset` starts over and `make help` lists all targets. See [docs/demo.md](docs/demo.md).

## Development

- **Go backend**: Linux-only (`openat2` and other syscalls), so on macOS or Windows run it in Docker.
  `make test-go` builds the frontend if needed, then runs `go vet` and `go test` in a `golang:1.27`
  container.
- **Frontend**: Vue 3 + Vite in `client/` (`client/frontend` for the UI, `client/api` for the JS API
  client). `yarn dev`, `yarn build` and `yarn workspace frontend test` from `client/`.
- **Contributors and coding agents**: read [AGENTS.md](AGENTS.md) for the architecture, the
  compatibility rules and the commit message format.

Issues and pull requests go to this repository, not to upstream. See
[.github/CONTRIBUTING.md](.github/CONTRIBUTING.md).

## Thank you, PufferPanel

Fugu exists because the PufferPanel authors and contributors spent years building and maintaining a
great, free, open-source panel. The hard parts (daemon, server templates, SFTP, OAuth2, permissions
and much more) are their work. If you want a supported, community-backed panel, use upstream:

- Source: <https://github.com/pufferpanel/pufferpanel>
- Website and docs: <https://pufferpanel.com> / <https://docs.pufferpanel.com>

**Fugu is not affiliated with, endorsed by, or supported by the PufferPanel project.** "PufferPanel"
and its logos are the property of their respective owners and are only used here to describe where
Fugu comes from. Please don't report Fugu issues to the PufferPanel team.

## License

Fugu is licensed under the [Apache License 2.0](LICENSE), the same as PufferPanel. It includes
software from the PufferPanel project, Copyright PufferPanel and contributors. See [NOTICE](NOTICE)
for attribution and [FORK.md](FORK.md) for a summary of what Fugu changed. Original copyright and
license headers are kept in all files.

Some JavaScript and CSS is licensed under MIT, Apache 2.0, or GPL licenses; see the headers in those
files. Some images are Copyright (c) their respective owners.
