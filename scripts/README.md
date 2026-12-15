# Backup, restore and migrating from PufferPanel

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
file without `--force`. Restores verify the whole archive first, reject absolute paths, `..`
segments, hard links, device files and symlinks that leave their folder, and never restore
setuid bits.

`fugu backup restore` puts everything back where it came from. `--target-config` and
`--data-root` (plus `--logs-dir`, `--web-dir`) restore into another location and rewrite
every path in `config.json`. A non-empty target needs `--force`, which first writes a
safety backup of what is about to be replaced.

## Migrating a Debian/Ubuntu PufferPanel install

1. Install the `fugu` package (it does not start the service).
2. Run `/usr/share/fugu/migrate-from-pufferpanel.sh --dry-run`, then without `--dry-run`.

The script checks the machine (root, systemd, PufferPanel present, free disk space of at
least twice the data size), stops `pufferpanel.service`, runs `fugu migrate` (which always
writes a full backup to `/var/backups/fugu` first and copies everything to `/etc/fugu`,
`/var/lib/fugu`, `/var/log/fugu`, `/var/www/fugu`), verifies the backup, disables
`pufferpanel.service`, enables and starts `fugu.service` and waits for
`http://127.0.0.1:<port>/api/config`. If anything fails after PufferPanel was stopped it
rolls back on its own.

Options: `--yes` (no prompt), `--keep-pufferpanel-running` (copy while PufferPanel runs,
stop it only for the switch), `--force` (copy again although already migrated),
`--health-url`, `--health-timeout`, `--to-root`, `--backup-dir`, ...

PufferPanel's files are only read. To go back: `/usr/share/fugu/rollback-to-pufferpanel.sh`
(stops Fugu, starts PufferPanel; changes made in Fugu in the meantime stay in Fugu).
Running the migration again after a rollback copies the current PufferPanel data again.

External MySQL/PostgreSQL databases are shared by both installs rather than copied (the
schema is unchanged); the backup holds a JSON lines export of them.

`fugu migrate` can also be used on its own, see `fugu migrate --help`.

## Tests

```sh
go test ./backup/ ./cmd/ ./config/          # Linux only: use Docker on macOS
scripts/test/run-migration-test.sh          # shellcheck + end-to-end test in debian:bookworm
```

The end-to-end test installs a real PufferPanel (same binary, upstream package scripts) with a
fake `systemctl`, installs the fugu package files and runs the dry run, the happy path, the
rollback script, a failed start and a failed health check (both must roll back) and a
migration with `--keep-pufferpanel-running`.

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
