# Migrating from PufferPanel to Fugu

Fugu keeps PufferPanel v3's database schema, `config.json` keys, server
definitions, templates and on-disk layout, so nothing is converted. The
migration **copies** a PufferPanel install into Fugu's own locations and leaves
the PufferPanel files as they are. This means you can always go back.

The CLI help is the full reference: `fugu backup --help`,
`fugu backup <create|verify|restore> --help`, `fugu migrate --help` and
`/usr/share/fugu/migrate-from-pufferpanel.sh --help`.

In short: `sudo fugu migrate` switches a packaged install from
`pufferpanel.service` to `fugu.service` with automatic rollback;
`fugu migrate --copy-only` only copies the data (offline mode). No backup is
taken unless you pass `--backup`: PufferPanel's files are only read, so going
back never needs one, and the copy alone already needs as much disk space as
the data.

## Supported source versions

- PufferPanel **v3.x**: supported.
- PufferPanel v2 or older: first upgrade to the latest PufferPanel v3 with
  upstream's own tools, check that it works, then migrate to Fugu.

## Paths

| What | PufferPanel (Debian package) | Fugu (after `fugu migrate`) |
| --- | --- | --- |
| Config | `/etc/pufferpanel/config.json` | `/etc/fugu/config.json` |
| Data root (`daemon.data.root`): SQLite database, `servers/`, `backups/`, `binaries/`, `cache/`, `sftp.key` | `/var/lib/pufferpanel` | `/var/lib/fugu` |
| Logs | `/var/log/pufferpanel` | `/var/log/fugu` |
| Web files (`panel.web.files`) | `/var/www/pufferpanel` | `/var/www/fugu` |
| systemd unit | `pufferpanel.service` | `fugu.service` (`/usr/sbin/fugu runService`) |
| Backups (`--backup`, safety backups) | | `/var/backups/fugu` |

`fugu migrate` rewrites every path in the copied `config.json` to point at the
new locations. External MySQL/PostgreSQL/SQL Server databases are **not**
copied: both installs keep using the same database (the schema is unchanged).
With `--backup` the backup holds a JSON lines export of it.

When no `--config` is given, Fugu looks for its config in this order:
`$FUGU_CONFIG`, `$PUFFER_CONFIG`, `/etc/fugu/config.json`,
`/etc/pufferpanel/config.json`, `./config.json`. `FUGU_*` environment variables
override the matching `PUFFER_*` ones, which keep working.

## Packaged installs: `fugu migrate`

This is the recommended path for a host where PufferPanel runs as the
packaged `pufferpanel.service` (Debian/Ubuntu `.deb`, or the `.rpm`).

1. Install the `fugu` package (see [install.md](install.md)). Installing it
   does not start Fugu and does not touch PufferPanel. It installs
   `/usr/sbin/fugu`, `fugu.service`, an empty Fugu config in `/etc/fugu` and
   the scripts in `/usr/share/fugu/`.
2. Check what would happen, how much disk space it needs and how long it
   takes:

   ```sh
   sudo fugu migrate --dry-run
   ```

3. Run it (asks for confirmation; `--yes` for unattended runs):

   ```sh
   sudo fugu migrate
   ```

Before it asks to proceed, the migration shows what it will cost:

```text
Disk space and time:
  data to copy:   41.4 GiB in 183204 files and folders
  space needed:   42.3 GiB on /var/lib/fugu (copy 41.5 GiB + 849.0 MiB headroom), 118.2 GiB free
  backup:         none (pass --backup for a full backup of PufferPanel first)
  estimated time: about 18 minutes
  (an estimate, assuming 50 MiB/s and 1000 files/s for the copy; the real speed depends on the disks)
  free space:     enough

Downtime: PufferPanel and all its game servers are offline while the data is copied
(about 18 minutes) and while Fugu starts (usually under a minute; if Fugu does not
answer within 90s, PufferPanel is started again). Game servers set to start
automatically come back up with Fugu.
No backup is taken (PufferPanel's files are only read; add --backup for one).
```

The space needed is the data to copy plus headroom (2% of it, at least
256 MiB), per filesystem; with `--backup` the backup is counted too (as large
as the data, to be safe). If a filesystem is too small, the migration stops
here with `not enough free disk space` and changes nothing. The time is a
deliberately conservative estimate (50 MiB/s and 1000 files per second, plus
25 MiB/s for a backup); a fast SSD is usually quicker, a busy disk slower.

By default `fugu migrate` hands the whole switch-over to systemd. It runs the
migration script that is built into the binary (the same script as
`/usr/share/fugu/migrate-from-pufferpanel.sh`, so both give the same result).
The process is replaced by the script, so Ctrl-C, SIGTERM or a lost SSH
session go straight to its rollback trap. The script:

1. checks the machine: root, systemd, a PufferPanel install with its
   `pufferpanel.service` unit, `fugu.service` installed and not running, and
   enough free disk space for the copy (and the backup with `--backup`); it
   shows the size, space, time and downtime estimate above and takes the lock
   `/run/fugu-migrate.lock`, so only one switch-over runs at a time;
2. stops `pufferpanel.service` and checks that it shut down cleanly
   (`ActiveState=inactive`, `Result=success`). A crash, a kill after a stop
   timeout or any other unclean stop aborts before anything is copied, and
   PufferPanel is started again;
3. runs `fugu migrate --copy-only`, which copies everything straight to the
   Fugu paths (no archive in between) and runs the database migrations on the
   copy. With `--backup` it first writes a full backup to `/var/backups/fugu`
   and restores the copy from it;
4. with `--backup`, verifies the backup (`fugu backup verify`);
5. disables `pufferpanel.service` (only if it was enabled), enables and starts
   `fugu.service`;
6. waits until `http://<web.host>/api/config` answers. The copied
   `config.json` keeps every PufferPanel setting except the paths, so Fugu
   listens on the same address and port as PufferPanel did (`0.0.0.0` and
   `::` are checked on `127.0.0.1`), and the panel stays reachable under the
   same URL.

If anything fails after PufferPanel was stopped, or the run is interrupted,
the script rolls back on its own: Fugu is stopped, its failed state is
cleared, it is disabled again (unless it was enabled before), PufferPanel is
re-enabled if it was enabled and started if it was running. The migration is
marked as rolled back, so the next run copies the current data again. The Fugu
copy is left in `/var/lib/fugu` for inspection.

`fugu migrate` flags in this mode: `--dry-run`, `-y`/`--yes`, `--force`,
`--backup`, `--from-config`, `--from-base-dir`, `--backup-dir`, `--service`,
`--include-cache`, `--health-url`, `--health-timeout` (default 90 seconds).
Custom target paths (`--to-config`, `--to-root`, `--to-logs`, `--to-web`),
`--owner` and `--skip-db-upgrade` are refused here, because the `fugu`
service expects the packaged layout; use `--copy-only` for those.
`--stop-service=false` is refused as well: the handoff always stops
PufferPanel.

If PufferPanel has no systemd unit (a container, a hand-made install, a
stopped machine) the handoff refuses to start and points to `--copy-only`, see
[Offline copy](#offline-copy-fugu-migrate---copy-only).

### What happens to an existing Fugu target

- **Fresh package defaults** (the empty config, database and folders the
  `fugu` package creates) are replaced without a backup: there is nothing in
  them worth keeping.
- **Real Fugu data**, for example when you migrate again after
  `fugu rollback`, or with `--force`, is **moved aside** on the same
  filesystem: `/var/lib/fugu` becomes `/var/lib/fugu.replaced-<time>`,
  `/etc/fugu/config.json` becomes `/etc/fugu/config.json.replaced-<time>`
  (and `/var/www/fugu` likewise). Renaming is instant and needs no space;
  nothing is deleted. The report lists where everything went and the
  `rm -rf -- ...` command to delete it once you no longer need it. The new
  copy needs its own space, so on a small disk delete the old data first.
- Only if a path cannot be renamed (it is a mount point or on another
  filesystem) is it archived to `/var/backups/fugu/fugu-safety-<time>.tar.gz`
  instead, and the output says so.
- The copy of a **failed attempt** (interrupted, or Fugu did not start or
  answer, so the script rolled back on its own) was never used. A retry
  replaces it like a fresh install instead of keeping a second full copy.

### The script directly

The packaged script can also be run by hand. It takes a few options that
`fugu migrate` does not pass on, such as `--keep-pufferpanel-running` and
custom target paths:

```sh
sudo /usr/share/fugu/migrate-from-pufferpanel.sh --dry-run
sudo /usr/share/fugu/migrate-from-pufferpanel.sh
```

Options:

| Option | Meaning |
| --- | --- |
| `--dry-run` | Run all checks and show what would happen, change nothing |
| `-y`, `--yes` | Do not ask for confirmation |
| `--keep-pufferpanel-running` | Copy while PufferPanel keeps running, stop it only for the switch-over. Shorter downtime, but changes made during the copy are not carried over |
| `--force` | Copy again even if a migration was already completed (the existing Fugu data is moved aside) |
| `--backup` | Write a full, verified backup of PufferPanel to `--backup-dir` before copying. Needs as much free space again as the data |
| `--from-config PATH` | PufferPanel config (default `/etc/pufferpanel/config.json`) |
| `--to-config PATH` | Fugu config (default `/etc/fugu/config.json`) |
| `--to-root PATH` | Fugu data root (default `/var/lib/fugu`) |
| `--backup-dir PATH` | Where the `--backup` archive goes (default `/var/backups/fugu`) |
| `--fugu-bin PATH` | Fugu binary (default `/usr/sbin/fugu`) |
| `--health-url URL` | URL that must answer after the switch |
| `--health-timeout SECONDS` | How long to wait for the health check (default 90) |

Log in with your existing accounts afterwards. OAuth2 clients, API tokens and
daemon nodes keep working because the API and OAuth2 flow are unchanged. If
the panel URL changes, update `panel.settings.masterUrl` (and `daemon.auth.url`
on remote nodes) in the config.

## Rolling back

```sh
sudo fugu rollback --dry-run   # checks only
sudo fugu rollback             # asks once, then switches
```

Steps:

1. Preflight: root, systemd, PufferPanel's config and `pufferpanel.service`
   still installed, and the same lock as `fugu migrate`. If PufferPanel is
   already running and Fugu is stopped, there is nothing to do.
2. Stop `fugu.service` and check that it shut down cleanly (`ActiveState`
   inactive, `Result` success). If not, Fugu is started again and the
   rollback stops; `--force` switches anyway.
3. Only with `--backup`: back up Fugu with `fugu backup create` to
   `/var/backups/fugu/fugu-before-rollback-<time>.tar.gz` and verify it (the
   panel's server backups folder is left out, the server files are not). By
   default there is no backup: Fugu's files stay where they are.
   (`--no-backup` is still accepted and is the default.)
4. Disable Fugu, enable and start PufferPanel, and wait for its health check.
5. If PufferPanel fails to start or answer, or the rollback is interrupted,
   PufferPanel is stopped again and Fugu is started as it was.
6. Mark the migration as rolled back (`fugu migrate --mark-rolled-back`).

PufferPanel's files were never modified, so it comes back as it was at the
time of the migration. Changes made in Fugu are not carried over; they stay
in Fugu's files in `/etc/fugu` and `/var/lib/fugu` (and in the backup with
`--backup`).
With an external MySQL/PostgreSQL database both installs share the same
database, so panel changes are visible on both sides.

Other options: `--backup`, `--backup-dir`, `--service`, `--pufferpanel-config`,
`--fugu-config`, `--health-url`, `--health-timeout` (see `--help`). The
packaged `/usr/share/fugu/rollback-to-pufferpanel.sh` is the same script.

### Switching back and forth

`sudo fugu migrate` after a rollback switches to Fugu again. Because
PufferPanel ran last, it copies PufferPanel's current data again; the Fugu
data it replaces is moved aside to `/var/lib/fugu.replaced-<time>` (and
`/etc/fugu/config.json.replaced-<time>`), not deleted. So the two commands can
be run as often as needed (delete the moved-aside copies you no longer need):

```sh
sudo fugu migrate     # PufferPanel -> Fugu
sudo fugu rollback    # Fugu -> PufferPanel
```

## Offline copy: `fugu migrate --copy-only`

`--copy-only` copies the data without touching any service. Use it without
systemd, for a PufferPanel install that is not running, to prepare a copy on
another machine, or for custom target paths:

```sh
fugu migrate --copy-only --dry-run
fugu migrate --copy-only --stop-service
```

Steps: detect the install (`--from-config`), check the free space and show the
estimate (refused when too small), optionally stop the PufferPanel service
(`--stop-service`, `--service`; nothing is started again afterwards), with
`--backup` write a full backup first (`--backup-dir`), copy config, database
and data to `--to-config`, `--to-root`, `--to-logs` and `--to-web`, then run
the database migrations on the copy (skip with `--skip-db-upgrade`). The download cache is only copied
with `--include-cache`. `--owner user[:group]` sets the owner of the copied
files (default `auto`: `fugu:fugu` when running as root and that user exists).

Running it again after a successful migration does nothing; after an
interruption it resumes. A target holding unrelated data is refused before
anything is written, and only one migration can run at a time (a lock in
`--backup-dir`). `--force` migrates again, moving the existing target aside
(`<path>.replaced-<time>`) first. The state is kept in
`migrated-from-pufferpanel.json` next to the Fugu config.

## Backups

```sh
fugu backup create --output /var/backups/fugu/manual.tar.gz
fugu backup verify /var/backups/fugu/manual.tar.gz
fugu backup restore /var/backups/fugu/manual.tar.gz --dry-run
```

`fugu backup create` writes one `.tar.gz` (mode 0600, because it contains
secrets) with `config.json`, a consistent database snapshot (SQLite
`VACUUM INTO`, or one JSON lines file per table for external databases), the
data root (server definitions and files, server backups, binaries,
`sftp.key`), and a `manifest.json` with a sha256 for every entry. Useful
flags: `--include-cache`, `--include-servers=false`, `--include-backups=false`,
`--include-binaries=false`, `--db-format sqlite|jsonl`, `--force` (overwrite
the output file), `--json`. The installation is chosen with the global
`--config` flag or the config lookup order above.

`fugu backup verify` checks the manifest and every checksum.

`fugu backup restore` verifies the archive first, then puts everything back
where it came from. To restore into another place, use `--target-config` and
`--data-root` (plus `--logs-dir`, `--web-dir`); every path in `config.json` is
rewritten. A non-empty target needs `--force`, which first writes a safety
backup (`--safety-dir`). If that safety backup has to replace a database, it
is written next to it as `*-database.tar.gz`. Before clearing anything, the
restore checks that the data fits on the target disks. Other flags: `--dry-run`,
`--owner user[:group]`, `--base-dir`, `--skip-db-import`. When it runs as root
without `--owner`, files get back the owners recorded in the archive (by user
name, else by uid, like `tar`). `--owner` chowns only what the restore wrote,
and never system folders. Stop the panel service before restoring over an
existing install.

## Moving to a new machine

Run `fugu backup create` on the old machine and copy the archive over. On the
new machine, install Fugu, stop it, and run `fugu backup restore <archive>`
(add `--target-config /etc/fugu/config.json --data-root /var/lib/fugu
--logs-dir /var/log/fugu --web-dir /var/www/fugu --owner fugu:fugu` to restore
a PufferPanel archive into Fugu's paths). Then start Fugu. If the hostname
changes, update `panel.settings.masterUrl` and `daemon.auth.url` in the
config.

## Tests

```sh
go test ./backup/ ./cmd/ ./config/     # Linux only: run in Docker on macOS
scripts/test/run-migration-test.sh     # shellcheck + quick test with a fake systemctl
make test-migration                    # upstream PufferPanel .deb -> Fugu .deb -> rollback,
                                       # real systemd, debian:bookworm and ubuntu:24.04
```

See [`scripts/README.md`](../scripts/README.md) for what the end-to-end tests
cover.
