# Backup, restore and migrating from PufferPanel

Installing and updating Fugu (`install.sh`, tested by `tests/install.sh` /
`make test-install`) is described in [docs/install.md](../docs/install.md).

## Backups

```sh
fugu backup create --output /var/backups/fugu/manual.tar.gz   # config, database, servers, keys
fugu backup verify /var/backups/fugu/manual.tar.gz            # manifest + every sha256
fugu backup restore /var/backups/fugu/manual.tar.gz --dry-run # show what would happen
```

An archive is a `.tar.gz` holding:

| folder      | content                                                                  |
|-------------|--------------------------------------------------------------------------|
| `config/`   | `config.json`, including the session key, token signing key and node credentials |
| `database/` | sqlite: a consistent `VACUUM INTO` snapshot; MySQL/PostgreSQL/SQL Server: one JSON lines file per table (`--db-format jsonl` also works for sqlite) |
| `dataroot/` | `daemon.data.root`: server definitions (`servers/*.json`), server files, backups, binaries, `sftp.key` (cache only with `--include-cache`) |
| `web/`, `email/` | `panel.web.files` and the email template folder when they exist outside the data root |
| `manifest.json` | format version, source product/version, config path, every entry with mode, mtime and sha256 |

Archives are written with mode 0600 (they contain secrets) and never overwrite an existing
file without `--force`. Every entry records its owner (uid/gid and names). Restores verify
the whole archive first, reject absolute paths, `..` segments, hard links, device files,
sparse entries and symlinks that leave their folder, and never restore setuid bits.

`fugu backup restore` puts everything back where it came from. `--target-config` and
`--data-root` (plus `--logs-dir`, `--web-dir`) restore into another location and rewrite
every path in `config.json`. A non-empty target needs `--force`, which first writes a
safety backup of what is about to be replaced.

## Migrating a Debian/Ubuntu PufferPanel install

1. Install the `fugu` package (it does not start the service).
2. Run `sudo fugu migrate --dry-run`, then without `--dry-run`. `fugu migrate` runs this
   script, embedded in the binary (`scripts/migration.go`), and passes its flags on;
   `/usr/share/fugu/migrate-from-pufferpanel.sh` can also be run directly.

The script checks the machine (root, systemd, PufferPanel present; lock
`/run/fugu-migrate.lock`) and shows, before asking to proceed, the size of the data, the
free and the needed disk space per filesystem, an estimated duration (assuming 50 MiB/s and
1000 files/s) and how long PufferPanel and its game servers will be offline. It refuses when
the space is short. Then it stops `pufferpanel.service` and requires a clean stop
(`ActiveState=inactive`, `Result=success`), runs `fugu migrate --copy-only`, which copies
everything straight to `/etc/fugu`, `/var/lib/fugu`, `/var/log/fugu`, `/var/www/fugu` (no
archive in between), disables `pufferpanel.service`, enables and starts `fugu.service` and
waits for `http://127.0.0.1:<port>/api/config`. If anything fails after PufferPanel was
stopped it rolls back on its own.

No backup is taken by default: PufferPanel's files are only read, and a backup would need
as much space again as the copy. `--backup` writes a full backup to `/var/backups/fugu`
first, verifies it and restores the copy from it. Fresh package defaults in the Fugu
target are simply replaced; real Fugu data (e.g. after a rollback) is renamed to
`<path>.replaced-<time>` on the same filesystem (instant, nothing deleted; the output
shows the `rm -rf` to delete it later). Only a path that cannot be renamed is archived
to `fugu-safety-<time>.tar.gz` instead.

Options: `--yes` (no prompt), `--keep-pufferpanel-running` (copy while PufferPanel runs,
stop it only for the switch), `--force` (copy again although already migrated),
`--backup` (full backup first),
`--health-url`, `--health-timeout`, `--to-root`, `--backup-dir`, ...

PufferPanel's files are only read. To go back: `fugu rollback`, which runs the embedded
`rollback-to-pufferpanel.sh` (stops Fugu and checks the shutdown, starts PufferPanel, and
starts Fugu again if PufferPanel does not come up; changes made in Fugu stay in Fugu's
files). It backs Fugu up first only with `--backup`.
Running the migration again after a rollback copies the current PufferPanel data again and
moves the old Fugu data aside.

External MySQL/PostgreSQL databases are shared by both installs rather than copied (the
schema is unchanged); a `--backup` archive holds a JSON lines export of them.

`fugu migrate --copy-only` copies without switching services (offline mode, custom paths),
see `fugu migrate --help`.

## Tests

```sh
go test ./backup/ ./cmd/ ./config/          # Linux only: use Docker on macOS
scripts/test/run-migration-test.sh          # shellcheck + quick test with a fake systemctl
make test-migration                         # shellcheck + full end-to-end test, real systemd
```

`scripts/test/run-migration-test.sh` (about a minute) installs PufferPanel's package scripts
around the Fugu binary with a fake `systemctl`, installs the fugu package files and runs the
dry run (space, time and downtime estimate), the happy path without a backup, rollbacks
without and with `--backup`, a migration with `--backup` that moves the old Fugu data aside,
a failed start and a failed health check (both must roll back) and a migration with
`--keep-pufferpanel-running`. It also checks that the package's database upgrade prints no
SQL.

`make test-migration` (`test/e2e/migration/run.sh`, about five minutes) is the real thing:

- builds the actual upstream PufferPanel binary from commit `296930ac` (`UPSTREAM_REF`) and
  Fugu from the working tree, and packages both as `.deb` exactly like
  `.github/workflows/build.yml` (same layout, config, unit and maintainer scripts)
- boots `debian:bookworm` and `ubuntu:24.04` containers (`E2E_DISTROS`) with systemd as
  PID 1, without `--privileged` (`--cgroupns=host` and a writable `/sys/fs/cgroup`)
- installs PufferPanel as its docs say (`dpkg -i`, `pufferpanel user add`,
  `systemctl enable --now pufferpanel`), seeds it through its API (users, OAuth2 client, a
  server with an install step and 3000+ files), installs the fugu `.deb`
- kills `fugu migrate` with SIGKILL mid-copy, hangs up the session (SIGHUP) mid-copy and
  makes `fugu.service` fail to start: each must roll back on its own, with PufferPanel
  serving the original data and none of its files changed (sha256)
- migrates for real and checks that Fugu serves the same API data, both users log in with
  their PufferPanel passwords, the OAuth2 client still gets tokens, the database rows and
  every server file (path, mode, sha256, symlinks) match, and the migrated server starts
- checks that no backup is written by default, that a failed `fugu rollback --backup`
  writes a verified backup of Fugu, rolls back (without a backup) and checks PufferPanel
  again, then migrates once more with `--backup` (old Fugu data moved aside, not archived),
  upgrades the fugu package in place and purges the pufferpanel package: Fugu must keep
  working on its own

`E2E_KEEP=1` keeps the containers and the build folder for debugging.

### Compatibility with upstream PufferPanel

```sh
scripts/test/run-upstream-compat.sh                        # against the fork point (296930ac)
UPSTREAM_REF=<ref> WITH_POSTGRES=1 scripts/test/run-upstream-compat.sh
```

Builds the upstream ref and the current tree and mixes them: a database created by upstream
is upgraded by Fugu and rolled back to upstream (and the other way round), a panel of one
manages a remote node of the other (server lifecycle, file manager, SFTP, console/status/stats
websocket) and `PUFFER_*`/`FUGU_*` variables are checked. The golden tests in
`web/testdata/routes.golden` (routes and required scopes) and `testdata/contract.golden`
(JSON and database field names) catch most incompatible changes without Docker.
