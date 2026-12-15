# Fugu fork modification log

Fugu is a fork of [PufferPanel](https://github.com/pufferpanel/pufferpanel)
v3, licensed under the Apache License 2.0. This file is a high-level summary of
how Fugu differs from upstream, as required by section 4(b) of the license
("You must cause any modified files to carry prominent notices stating that You
changed the files"). The git history is the complete, file-by-file record of
what changed.

- **Forked from:** `pufferpanel/pufferpanel`, branch `v3`.
- **Compatibility promise:** HTTP API, OAuth2 flow, websocket messages, database
  schema and migrations, server/template JSON formats, `config.json` keys and
  on-disk data layout stay compatible with upstream PufferPanel v3. Changes are
  only additions.
- **Unchanged on purpose:** the Go module path
  (`github.com/pufferpanel/pufferpanel/v3`), `LICENSE`, and all existing
  copyright and license headers.

## How to add an entry

When a change affects upstream code or behaviour in a way users would notice,
add a bullet under the matching area below (create a new area if none fits).
Keep it short and high level, say what changed and why, and optionally name
the main files or packages. Don't remove entries; if something is reverted,
add a note saying so.

## Modifications

### Documentation and licensing

- Rewrote `README.md` to describe Fugu as a personal fork, credit PufferPanel,
  and state that it is not affiliated with upstream; removed upstream logo and
  release badges.
- Added `NOTICE` (Apache-2.0 attribution) and this `FORK.md`.
- Added `AGENTS.md` (guide for coding agents and contributors), `docs/migration.md`
  and `docs/demo.md`.
- Pointed `.github/CONTRIBUTING.md`, the issue/PR templates and `SECURITY.md` at
  this fork's issue tracker instead of upstream's; removed upstream funding
  entries from `.github/FUNDING.yml`.
- Removed the "AI generated content" notices from the README and PR template.

### Branding

- _Pending:_ binary, command and service renamed to `fugu`; Fugu name and
  artwork replace PufferPanel branding in the UI. `FUGU_*` environment
  variables added as aliases next to the existing `PUFFER_*` ones.

### Frontend / UI

- _Pending:_ modern UI refresh inspired by Pelican Panel.

### Backup and migration tooling

- _Pending:_ `fugu backup create` / `fugu backup restore`, `fugu migrate`, and
  `scripts/migrate-from-pufferpanel.sh` for Debian hosts.

### Packaging

- `.deb` and `.rpm` packages named `fugu` (amd64, arm64) from a single nfpm
  definition (`packaging/nfpm.yaml`) replace upstream's separate deb/rpm build
  actions. Install paths, user and unit are `fugu`; the packages coexist with
  `pufferpanel` (no Conflicts). `make packages`, `make test-packages`.

### Performance

- _Pending:_ API and daemon performance improvements.

### Local demo

- _Pending:_ `make demo` / Docker Compose setup under `demo/`.
