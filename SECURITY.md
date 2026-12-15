# Security Policy

Fugu is a personal-use fork of PufferPanel, maintained in spare time. Security
reports are welcome and taken seriously, but there are no guaranteed response
times.

## Supported Versions

Only the latest commit on the default branch (`v3`) gets security fixes.

## Reporting a Vulnerability

Please report vulnerabilities privately through GitHub's private vulnerability
reporting on this fork: https://github.com/TheBeaconCrafter/pufferpanel/security/advisories/new

Do not open a public issue for security problems.

If the vulnerability is also present in unmodified upstream PufferPanel, please
**also report it to the PufferPanel project** following their security policy
(https://github.com/pufferpanel/pufferpanel/security), since upstream users are
affected too.

## What to include

- A clear subject and description of the problem and its impact.
- Steps to reproduce, ideally with a proof of concept.
- The affected version or commit.

Permissions that require creating servers or editing server definitions or
templates are "administrative" permissions. Issues that need them (for example
installing arbitrary binaries through a template) are expected behaviour, not
vulnerabilities.

## Process

1. The report is reviewed from the point of view of a typical administrator
   and user.
2. If it is valid, a fix is developed together with tests that reproduce the
   issue and show it is resolved.
3. The fix is committed to the repository. Tests that spell out how to exploit
   the issue may be pushed later.
