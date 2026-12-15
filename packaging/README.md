# Packaging

Fugu ships as `.deb` (Debian, Ubuntu) and `.rpm` (Fedora, RHEL, Rocky, Alma) for
amd64 and arm64. Both formats come from one definition, [`nfpm.yaml`](nfpm.yaml),
built with [nfpm](https://nfpm.goreleaser.com).

```bash
make packages          # binaries + 4 packages into out/ (needs Docker)
make test-packages     # install/upgrade/remove tests in debian, ubuntu, fedora, rocky
```

`make packages` builds the binaries in `golang:1.27-bookworm` (cross compiling
the other architecture, CGO is needed for sqlite), so they need at most
`GLIBC_2.34` and run on Debian 12, Ubuntu 22.04+, RHEL/Rocky 9 and current Fedora.
Then it runs nfpm (`goreleaser/nfpm`) for each architecture and format. CI
(`.github/workflows/build.yml`) runs the same steps on every push to `v3` and on
tags, and attaches the packages and a `SHA256SUMS` file to the release of a `v*` tag.

## Version

[`version.sh`](version.sh) derives the version from git tags: `v3.1.0` on HEAD
gives `3.1.0`, later commits give `3.1.0+git12.1a2b3c4d` (sorts after 3.1.0 and
before 3.1.1), and without any `v*` tag `0.0.0+git<commits>.<sha>`. Set
`VERSION=...` (or `make packages PKG_VERSION=...`) to override it.

## What gets installed

| Path | Notes |
| --- | --- |
| `/usr/sbin/fugu` | the binary |
| `/usr/lib/systemd/system/fugu.service` | not enabled or started on install |
| `/etc/fugu/config.json` | `conffile` / `%config(noreplace)`: never overwritten on upgrade |
| `/var/lib/fugu`, `/var/log/fugu`, `/var/www/fugu` | data, owned by `fugu:fugu` |
| `/var/backups/fugu` | pre-upgrade backups (root only), created by the scripts |
| `/usr/share/fugu/*-pufferpanel.sh` | migration and rollback helpers |
| `/etc/apparmor.d/fugu` | deb only, unconfined profile like upstream's |

The `fugu` system user and group are created on install (`useradd`/`groupadd`, which
both families ship), with `/var/lib/fugu` as home and no login shell.

## Maintainer scripts

[`scripts/`](scripts) holds one script per phase, shared by both formats; each one
tells install, upgrade, remove and purge apart from its arguments (dpkg passes
words like `configure` or `purge`, rpm passes the number of installed instances).

- **install**: create user and group, fix folder ownership, run `fugu db upgrade`
  as `fugu`, `systemctl daemon-reload`. The service is not enabled or started.
- **upgrade**: before the files are replaced, a running service is stopped and a
  backup of config, database and keys is written to `/var/backups/fugu` (the five
  newest are kept). Afterwards the database is migrated and the service is started
  again, but only if it was running before.
- **remove**: stop and disable the service. Config, database, servers and logs stay
  (on rpm a modified config is kept as `config.json.rpmsave`), so does the user.
- **purge** (deb only, `apt purge fugu`): delete `/etc/fugu`, `/var/lib/fugu`,
  `/var/log/fugu`, `/var/www/fugu` and the `fugu` user. Backups in
  `/var/backups/fugu` are kept. RPM has no purge, so data is never deleted there.

`systemctl` is only called when systemd is running (`/run/systemd/system` exists),
so the packages also install in containers and chroots.

## Coexistence with PufferPanel

The package does not declare `Conflicts`, `Breaks`, `Replaces` or `Obsoletes` on
`pufferpanel`, and shares no files with it (different binary, unit, config, data
folders, user and AppArmor profile). Both can be installed at the same time, which
is what [`scripts/migrate-from-pufferpanel.sh`](../scripts/migrate-from-pufferpanel.sh)
and the rollback script rely on. The install message points at the migration script
when `/etc/pufferpanel/config.json` exists. Note that both listen on port 8080 by
default; the migration script stops PufferPanel before it starts Fugu.

## AppArmor and SELinux

- **AppArmor** (Debian, Ubuntu): `/etc/apparmor.d/fugu` is the same unconfined
  profile upstream ships for PufferPanel; postinstall loads it when AppArmor is
  active.
- **SELinux** (Fedora, RHEL family): there is no policy module, as upstream had none.
  The binary in `/usr/sbin` and the unit run as `unconfined_service_t`, which works
  in enforcing mode. postinstall runs `restorecon` on the fugu folders when SELinux
  is enabled so folders that existed before get their default labels. If you move
  the data root elsewhere, label it yourself (`semanage fcontext` + `restorecon`).

## Testing

[`scripts/tests/packages.sh`](../scripts/tests/packages.sh) builds the packages for the
Docker host architecture as an old and a new version, plus a tiny stand-in
`pufferpanel` package, and runs
[`scripts/tests/helpers/packages-in-container.sh`](../scripts/tests/helpers/packages-in-container.sh)
in `debian:bookworm`, `ubuntu:24.04`, `fedora:latest` and `rockylinux:9`
(override with `IMAGES=...`). systemd is not PID 1 there, so
[`scripts/test/fake-systemctl`](../scripts/test/fake-systemctl) stands in: it really
starts `fugu` and logs every call, which lets the test check that an upgrade restarts
a running service, leaves a stopped one alone, and that remove stops it.
