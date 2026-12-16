# Installing and updating Fugu

Fugu runs on Debian 12+, Ubuntu 22.04+, Fedora, RHEL/Rocky/Alma 9 (amd64 and
arm64). One command installs it, and the same command upgrades it later:

```bash
curl -fsSL https://raw.githubusercontent.com/TheBeaconCrafter/pufferpanel/v3/scripts/install.sh | sudo bash
```

The script ([`scripts/install.sh`](../scripts/install.sh)):

1. detects the distribution family (apt or dnf/yum) and the CPU architecture;
2. adds the signed Fugu package repository
   (`https://thebeaconcrafter.github.io/pufferpanel`): the key goes to
   `/etc/apt/keyrings/fugu.asc` plus `/etc/apt/sources.list.d/fugu.sources`, or
   `/etc/yum.repos.d/fugu.repo` on dnf systems;
3. installs the `fugu` package from it.

After that, Fugu updates with the rest of the system:

```bash
sudo apt update && sudo apt upgrade     # Debian, Ubuntu
sudo dnf upgrade                        # Fedora, RHEL, Rocky, Alma
```

If the repository can't be reached (or you pass `--no-repo`), the script
downloads the package from the GitHub release instead, checks it against the
release's `SHA256SUMS` and only installs it if the checksum matches. In that mode
you update by running the script again, or with `sudo fugu update`.

The binary is `/usr/sbin/fugu`, like upstream. Because `/usr/sbin` is not on a
normal user's PATH on Debian, the package also links `/usr/bin/fugu` to it
(skipped where both are the same folder, and removed with the package).
Commands that change the system (`migrate`, `rollback`, `update`) say so and
ask for `sudo` when run without root.

The package doesn't enable or start the service. After the first install:

```bash
sudo systemctl enable --now fugu
sudo runuser -u fugu -- fugu --config /etc/fugu/config.json user add --admin
```

Upgrades keep `/etc/fugu/config.json`, back up config, database and keys to
`/var/backups/fugu` first and restart the service only if it was running (see
[packaging/README.md](../packaging/README.md)).

## Options

Pass options after `bash -s --`:

```bash
curl -fsSL .../install.sh | sudo bash -s -- --dry-run
```

| Option | What it does |
| --- | --- |
| `--version X` | install release `X` (e.g. `3.1.0`) instead of the latest; also downgrades |
| `--no-repo` | don't add the apt/dnf repository; use the GitHub release and verify `SHA256SUMS` |
| `--dry-run` | print what would happen and change nothing (works without root) |
| `--migrate` | after installing, migrate an existing PufferPanel install with `/usr/share/fugu/migrate-from-pufferpanel.sh` |
| `--backup` | with `--migrate`: write a full backup of PufferPanel first (needs as much free space again as its data) |
| `-y`, `--yes` | don't ask questions (also passed on to the migration) |

Without `--migrate`, the script only points out an existing PufferPanel install
(`/etc/pufferpanel/config.json`), and asks whether to migrate when it runs in a
terminal. The migration shows the data size, the free disk space and an estimated
duration (and downtime) before it stops anything, and refuses when the disk is too
small. It copies the data directly and leaves PufferPanel's files alone, so it needs no
backup to go back; pass `--backup` for one anyway. See [migration.md](migration.md).

`FUGU_REPO_URL` and `FUGU_RELEASES_URL` point the script at a mirror.

## Updating

```bash
sudo fugu update
```

downloads the install script from this repository (HTTPS, refused unless it
really is the Fugu install script) and runs it, the same as the one-line
install. `--version 0.1.2` installs a given version, `--dry-run` only shows what
would happen, `--yes` skips questions. `FUGU_INSTALL_SCRIPT_URL` points it at a
mirror.

## Checking for updates

```bash
fugu version --check     # or: fugu update --check
```

prints the installed version, asks the GitHub releases API for the latest one
(5 second timeout, `--timeout` to change it) and prints the command that updates
this installation. It only runs when asked: Fugu never contacts GitHub at startup
and never updates itself. Exit status 1 means the check itself failed.
`FUGU_UPDATE_CHECK_URL` overrides the endpoint.

## Adding the repository by hand

```bash
# Debian, Ubuntu
sudo install -d /etc/apt/keyrings
sudo curl -fsSL -o /etc/apt/keyrings/fugu.asc https://thebeaconcrafter.github.io/pufferpanel/fugu.asc
sudo curl -fsSL -o /etc/apt/sources.list.d/fugu.sources https://thebeaconcrafter.github.io/pufferpanel/fugu.sources
sudo apt update && sudo apt install fugu

# Fedora, RHEL, Rocky, Alma
sudo curl -fsSL -o /etc/yum.repos.d/fugu.repo https://thebeaconcrafter.github.io/pufferpanel/fugu.repo
sudo dnf install fugu
```

## Uninstalling

```bash
sudo apt remove fugu        # or: sudo dnf remove fugu (data stays)
sudo apt purge fugu         # Debian/Ubuntu only: also deletes data and the fugu user
sudo rm -f /etc/apt/sources.list.d/fugu.sources /etc/apt/keyrings/fugu.asc /etc/yum.repos.d/fugu.repo
```

## For maintainers: the package repository

`build.yml` publishes the repository on every stable `v*` tag (not `-rc`,
`-beta`, `-alpha`), after the release job:

- it downloads the `.deb` and `.rpm` files of the newest three stable releases,
- runs [`packaging/repo/build-repo.sh`](../packaging/repo/build-repo.sh)
  (`apt-ftparchive` for a signed `InRelease`, `createrepo_c` plus a signed
  `repomd.xml`, every `.rpm` signed with `rpmsign`),
- and deploys the result with `install.sh` to GitHub Pages.

Setup, once:

1. Create a signing key without expiry trouble, e.g.
   `gpg --quick-generate-key "Fugu packages <you@example.com>" rsa4096 sign 5y`.
2. Add the armored private key (`gpg --armor --export-secret-keys <id>`) as the
   repository secret `FUGU_GPG_PRIVATE_KEY`, and its passphrase, if any, as
   `FUGU_GPG_PASSPHRASE`.
3. Settings > Pages > Source: **GitHub Actions**.

Without `FUGU_GPG_PRIVATE_KEY` the job prints a notice and publishes nothing;
releases and the `--no-repo` path work either way. Rotating the key means users
re-run the install script (it rewrites `/etc/apt/keyrings/fugu.asc`; on dnf,
`rpm --import` the new key).

## Tests

```bash
make test-install    # needs Docker
```

runs [`scripts/tests/install.sh`](../scripts/tests/install.sh): it packages two
versions, builds a signed repository with `build-repo.sh` and a throwaway key,
serves it next to a fake GitHub release server, and drives `curl ... | bash` in
`debian:bookworm`, `ubuntu:24.04`, `fedora:latest` and `rockylinux:9`: dry runs
change nothing, fresh install, upgrade by re-running and by `apt/dnf upgrade`,
a tampered package is rejected, fallback from an unreachable repository,
`--migrate` and `fugu version --check`. `IMAGES="debian:bookworm"` limits it to
one image.
