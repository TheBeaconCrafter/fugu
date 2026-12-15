# Migrating from PufferPanel to Fugu

Fugu keeps PufferPanel v3's database schema, `config.json` keys, server
definitions, templates and on-disk layout. Migrating does not convert your
data. You stop PufferPanel, take a backup, put the `fugu` binary and service in
its place, and start it against the same config and data.

> **Status:** the migration tooling (`fugu backup`, `fugu migrate`,
> `scripts/migrate-from-pufferpanel.sh`) is still being built. This page
> describes how it is meant to work. **For exact flags and options, see
> `fugu backup --help` and `fugu migrate --help`**; the CLI help is the source
> of truth, not this page.

## Supported source versions

- PufferPanel **v3.x**: supported.
- PufferPanel v2 or older: upgrade to the latest PufferPanel v3 with upstream's
  own tools first, check that it works, then migrate to Fugu.

## What gets migrated

The paths below are the defaults for a Debian/Ubuntu package install. If your
`config.json` sets other paths, those are used.

| What | Default location (Debian package) |
| --- | --- |
| Config | `/etc/pufferpanel/config.json` |
| Database (SQLite default; MySQL/Postgres/SQL Server via `panel.database.*`) | `/var/lib/pufferpanel/database.db` |
| Server definitions and files | `/var/lib/pufferpanel/servers/` (`daemon.data.servers`) |
| Server backups | `/var/lib/pufferpanel/backups/` (`daemon.data.backups.folder`) |
| Binaries / cache | `/var/lib/pufferpanel/binaries/`, `/var/lib/pufferpanel/cache/` |
| SFTP host key | `sftp.key` in the data root (`daemon.sftp.key`) |
| Logs | `/var/log/pufferpanel/` |

Fugu keeps reading the existing `config.json` keys and `PUFFER_*` environment
variables, so these paths can stay where they are.

## Overview of the flow

1. **Back up the PufferPanel install.**
   `fugu backup create` writes one archive with the config, the database
   (a SQLite file copy, or a dump for external databases where supported) and
   the data directories. Keep this archive somewhere other than the server.
2. **Stop PufferPanel.** For example `systemctl stop pufferpanel`. Make sure no
   game servers are running and nobody is writing files over SFTP.
3. **Install Fugu.** Put the `fugu` binary and service in place. On Debian
   you can let `scripts/migrate-from-pufferpanel.sh` do steps 1–5 for you (see
   below).
4. **Run `fugu migrate`.** This points Fugu at the existing config and data,
   runs the usual database upgrade (`fugu db upgrade`, the same migrations as
   upstream) and checks that servers, templates and users load.
5. **Start Fugu** (for example `systemctl start fugu`) and log in with your
   existing accounts. OAuth2 clients, API tokens and daemon nodes keep working
   because the API and OAuth2 flow have not changed.
6. **Check, then clean up.** Once everything works, disable the old
   `pufferpanel` service. Keep the backup until you are sure you won't need it.

## Debian / Ubuntu helper script

`scripts/migrate-from-pufferpanel.sh` automates the steps above on a
Debian-based host that has the official PufferPanel package installed: it
checks the existing install, takes a backup, stops the old service, installs
the Fugu binary and service, runs `fugu migrate` and starts Fugu. Read the
script and its `--help` before you run it, and run it as root.

## Rolling back

Fugu adds no destructive schema changes. To go back:

1. Stop Fugu.
2. Restore the backup with `fugu backup restore` (or unpack the archive by
   hand into the original paths).
3. Start the `pufferpanel` service again.

Database migrations that already ran are shared with upstream, so the
PufferPanel version you came from can open the database again. If you have
since upgraded to a newer upstream release, use the backup taken before the
migration.

## Moving to a new machine

The same tools work across hosts: run `fugu backup create` on the old machine,
copy the archive over, then on the new machine install Fugu and run
`fugu backup restore` followed by `fugu migrate`. If the hostname changes,
update `panel.settings.masterUrl` and `daemon.auth.url` in `config.json`.
