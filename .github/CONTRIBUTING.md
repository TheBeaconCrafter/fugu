# Contributing to Fugu

Fugu is a personal-use fork of [PufferPanel](https://github.com/pufferpanel/pufferpanel).
Bug reports, ideas and pull requests are welcome, but it is maintained in spare
time with no support guarantees.

**Please report Fugu problems here, not to the PufferPanel team.** Upstream
does not support Fugu. If a bug also happens on an unmodified PufferPanel
install, it is worth reporting upstream too, following their guidelines.

# Reporting bugs

A bug is when the software does not behave as expected. A configuration that
leaves the panel broken is **not** a bug.

Report bugs on the fork's [issue tracker](https://github.com/TheBeaconCrafter/pufferpanel/issues). Check that the bug has
not already been reported; if it has, add your details to the existing issue
instead of opening a new one.

A good bug report has:
* A title that **clearly** and **quickly** explains the problem, for example
  "Cannot delete IPs from node if it has 2 or more ports".
* A description with:
  * What you expected to happen and what actually happened.
  * Steps to reproduce.
  * The Fugu version (`fugu version`), OS, and whether you migrated from
    PufferPanel.

Security problems: do **not** open a public issue, see [SECURITY.md](../SECURITY.md).

# How to contribute code

Read [AGENTS.md](../AGENTS.md) first. It covers the architecture, how to build
and test, and the rules below in more detail.

* **Compatibility comes first.** The HTTP API, OAuth2 flow, websocket messages,
  database schema and migrations, server/template JSON formats, `config.json`
  keys and on-disk data layout must stay compatible with upstream PufferPanel
  v3. You can add things; you can't remove or rename them.
* **One change per PR.** PRs should hold **1** feature, fix or enhancement.
  Kitchen-sink PRs will be sent back.
* **Tests.** Behaviour changes need tests (Go: table-driven `*_test.go`;
  frontend logic: vitest).
* **Commit messages** use `type(optional-scope): short description`, for
  example `fix(sftp): handle empty path`. Types: feat, fix, docs, perf,
  refactor, test, build, ci, chore, style.
* **Licensing.** Contributions are made under the Apache License 2.0. Keep
  existing copyright and license headers, don't use PufferPanel logos or
  trademarks as Fugu branding, and add a line to [FORK.md](../FORK.md) for
  notable changes to upstream behaviour.
