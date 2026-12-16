#!/usr/bin/env bash
# Runs inside a disposable debian/ubuntu/fedora/rocky container (see scripts/tests/install.sh)
# and drives scripts/install.sh the way users do (curl ... | bash) against the local fake
# release server and package repository:
#
#   release mode (--no-repo, and the default without FUGU_REPO_URL): dry run, fresh install, checksum mismatch, upgrade by
#   re-running, re-run when up to date, --migrate, `fugu version --check`
#   repo mode: dry run, fresh install from the repository, upgrade with the normal
#   package manager command, re-run, fallback to the release when the repo is unreachable
#
# Expects /www (the served folder, writable: the test moves releases/latest and repo) and
# SERVER (its URL).

set -u -o pipefail

if [ ! -e /.dockerenv ] && [ "${FUGU_INSTALL_TEST_CONTAINER:-}" != 1 ]; then
	echo "refusing to run outside a disposable container (see scripts/tests/install.sh)" >&2
	exit 1
fi

WWW=${WWW:-/www}
SERVER=${SERVER:?}
OLD=$(cat "$WWW/VERSION_OLD")
NEW=$(cat "$WWW/VERSION_NEW")
OLD_UP=${OLD%-1}
NEW_UP=${NEW%-1}
PASS=0
FAIL=0
export FUGU_REPO_URL=$SERVER/repo FUGU_RELEASES_URL=$SERVER/releases

step() { printf '\n### %s\n' "$*"; }
ok() {
	PASS=$((PASS + 1))
	echo "  ok   $*"
}
bad() {
	FAIL=$((FAIL + 1))
	echo "  FAIL $*"
}
check() {
	local desc=$1
	shift
	if "$@" >/tmp/check.out 2>&1; then ok "$desc"; else
		bad "$desc"
		sed 's/^/       | /' /tmp/check.out | head -n 20
	fi
}
# installer <name> [options...]: curl <server>/install.sh | bash -s -- options; output in
# /tmp/<name>.out, exit status in $RC.
installer() {
	local name=$1
	shift
	curl -fsSL "$SERVER/install.sh" | bash -s -- "$@" >"/tmp/$name.out" 2>&1
	RC=$?
	sed 's/^/       | /' "/tmp/$name.out"
}
out_has() { grep -qF -- "$2" "/tmp/$1.out"; }
out_lacks() { ! grep -qF -- "$2" "/tmp/$1.out"; }
rc_is() { [ "$RC" -eq "$1" ]; }
latest() { ln -sfn "../download/v$1" "$WWW/releases/latest/download"; }
publish_repo() { ln -sfn "$1" "$WWW/repo"; }
no_repo_files() { [ ! -e /etc/apt/sources.list.d/fugu.sources ] && [ ! -e /etc/apt/keyrings/fugu.asc ] && [ ! -e /etc/yum.repos.d/fugu.repo ]; }
repo_files() {
	if [ "$FAMILY" = deb ]; then
		[ -f /etc/apt/sources.list.d/fugu.sources ] && [ -f /etc/apt/keyrings/fugu.asc ]
	else
		[ -f /etc/yum.repos.d/fugu.repo ]
	fi
}
no_tmp_left() { ! ls -d /tmp/fugu-install.* >/dev/null 2>&1; }

if command -v dpkg >/dev/null 2>&1; then
	FAMILY=deb
	export DEBIAN_FRONTEND=noninteractive
	pkg_version() { [ "$(dpkg-query -W -f='${db:Status-Status}' fugu 2>/dev/null)" = installed ] && dpkg-query -W -f='${Version}' fugu; }
	pkg_remove() { apt-get remove -y -q fugu >/tmp/remove.out 2>&1; }
	native_upgrade() { apt-get update -q && apt-get upgrade -y -q; }
	upgrade_hint="apt-get install --only-upgrade fugu"
else
	FAMILY=rpm
	pkg_version() { rpm -q fugu >/dev/null 2>&1 && rpm -q --qf '%{VERSION}-%{RELEASE}' fugu; }
	pkg_remove() { dnf remove -y -q fugu >/tmp/remove.out 2>&1; }
	native_upgrade() { dnf upgrade -y --refresh; }
	upgrade_hint="dnf upgrade --refresh fugu"
fi
version_is() { [ "$(pkg_version)" = "$1" ]; }
not_installed() { ! pkg_version >/dev/null; }

# shellcheck disable=SC1091
. /etc/os-release
echo "image: $PRETTY_NAME ($FAMILY, $(uname -m)); versions $OLD -> $NEW"

if ! command -v curl >/dev/null 2>&1; then
	step "installing curl (what a user needs to fetch the script)"
	apt-get update -qq && apt-get install -y -qq curl ca-certificates >/dev/null
fi

# ---------------------------------------------------------------- release mode
step "release: --dry-run on a fresh system changes nothing"
installer dry1 --no-repo --dry-run
check "exit 0" rc_is 0
check "names the latest release package" out_has dry1 "version $OLD"
check "would download" out_has dry1 "[dry-run] would download"
check "fugu not installed" not_installed
check "no /etc/fugu" test ! -e /etc/fugu
check "no repository files" no_repo_files
check "temp folder removed" no_tmp_left

step "release: fresh install of the latest release ($OLD)"
installer fresh --no-repo
check "exit 0" rc_is 0
check "sha256 verified" out_has fresh "sha256 ok"
check "fugu $OLD installed" version_is "$OLD"
check "/usr/sbin/fugu runs" /usr/sbin/fugu version
check "fugu is on a normal user's PATH" env -i PATH=/usr/local/bin:/usr/bin:/bin fugu version
check "reports the install" out_has fresh "Fugu $OLD installed"
check "no repository files (--no-repo)" no_repo_files
check "temp folder removed" no_tmp_left

step "release: a package that does not match SHA256SUMS is rejected"
installer tampered --no-repo --version 9.9.9
check "exit non-zero" test "$RC" -ne 0
check "checksum mismatch reported" out_has tampered "checksum mismatch"
check "still $OLD" version_is "$OLD"
check "temp folder removed" no_tmp_left

step "release: --version of a release that does not exist"
installer missing --no-repo --version 7.7.7
check "exit non-zero" test "$RC" -ne 0
check "says so" out_has missing "does release v7.7.7 exist"
check "still $OLD" version_is "$OLD"

step "release: re-running after a new release ($NEW) upgrades, config survives"
sed -i 's/^{/{"installTestMarker": true,/' /etc/fugu/config.json
latest "$NEW_UP"
installer upgrade --no-repo
check "exit 0" rc_is 0
check "fugu $NEW installed" version_is "$NEW"
check "reports the upgrade" out_has upgrade "upgraded: $OLD -> $NEW"
check "config.json kept" grep -q installTestMarker /etc/fugu/config.json

step "release: re-running when up to date does nothing"
installer again --no-repo
check "exit 0" rc_is 0
check "says up to date" out_has again "already installed and up to date"
check "still $NEW" version_is "$NEW"

step "release: the default (no --repo, no FUGU_REPO_URL) uses the release without probing a repository"
saved_repo_url=$FUGU_REPO_URL
unset FUGU_REPO_URL
installer default
export FUGU_REPO_URL=$saved_repo_url
check "exit 0" rc_is 0
check "uses the release" out_has default "Installing from the GitHub release"
check "no repository warning" out_lacks default "not reachable"
check "does not try the repository" out_lacks default "package repository"
check "says up to date" out_has default "already installed and up to date"
check "no repository files" no_repo_files

step "release: --dry-run --version $OLD_UP on an installed system changes nothing"
installer dry2 --no-repo --dry-run --version "$OLD_UP"
check "exit 0" rc_is 0
check "would install the requested version" out_has dry2 "version $OLD"
check "still $NEW" version_is "$NEW"

step "fugu version --check (fake GitHub API answering v9.9.9)"
FUGU_UPDATE_CHECK_URL=$SERVER/api/latest.json /usr/sbin/fugu version --check >/tmp/check-version.out 2>&1
RC=$?
sed 's/^/       | /' /tmp/check-version.out
check "exit 0" rc_is 0
check "update available" out_has check-version "9.9.9"
check "prints the $FAMILY update command" out_has check-version "$upgrade_hint"
FUGU_UPDATE_CHECK_URL=$SERVER/api/missing.json /usr/sbin/fugu version --check >/tmp/check-version2.out 2>&1
RC=$?
check "unreachable endpoint: exit non-zero" test "$RC" -ne 0
check "unreachable endpoint: explains" out_has check-version2 "Could not check for updates"

step "fugu update"
FUGU_UPDATE_CHECK_URL=$SERVER/api/latest.json /usr/sbin/fugu update --check >/tmp/update-check.out 2>&1
RC=$?
sed 's/^/       | /' /tmp/update-check.out
check "--check: exit 0" rc_is 0
check "--check: update available" out_has update-check "9.9.9"
FUGU_INSTALL_SCRIPT_URL=$SERVER/install.sh /usr/sbin/fugu update --dry-run --yes >/tmp/update-dry.out 2>&1
RC=$?
sed 's/^/       | /' /tmp/update-dry.out
check "--dry-run: exit 0" rc_is 0
check "runs the install script" out_has update-dry "Fugu installer"
check "--dry-run changes nothing" version_is "$NEW"
FUGU_INSTALL_SCRIPT_URL=$SERVER/missing.sh /usr/sbin/fugu update --yes >/tmp/update-404.out 2>&1
RC=$?
check "missing install script: exit non-zero" test "$RC" -ne 0
check "missing install script: explains" out_has update-404 "could not download the install script"
if command -v runuser >/dev/null 2>&1; then
	runuser -u nobody -- /usr/sbin/fugu update >/tmp/update-user.out 2>&1
	RC=$?
	check "without root: exit non-zero" test "$RC" -ne 0
	check "without root: asks for sudo" out_has update-user "needs root, run it with sudo: sudo fugu update"
fi

step "--migrate without PufferPanel"
installer migrate1 --no-repo --migrate
check "exit 0" rc_is 0
check "nothing to migrate" out_has migrate1 "no PufferPanel installation found"

step "--migrate --dry-run with a PufferPanel install present"
mkdir -p /etc/pufferpanel && echo '{}' >/etc/pufferpanel/config.json
installer migrate2 --no-repo --migrate --dry-run --yes
check "exit 0" rc_is 0
check "would run the migration script" out_has migrate2 "would run: /usr/share/fugu/migrate-from-pufferpanel.sh --yes"
installer migrate2b --no-repo --migrate --backup --dry-run --yes
check "--backup is passed on" out_has migrate2b "would run: /usr/share/fugu/migrate-from-pufferpanel.sh --yes --backup"
installer migrate3 --no-repo
check "without --migrate: points to the migration" out_has migrate3 "migrate it with: sudo /usr/share/fugu/migrate-from-pufferpanel.sh"
check "no longer promises a full backup" out_lacks migrate3 "after a full backup"
state=/etc/fugu/migrated-from-pufferpanel.json
printf '{\n  "status": "complete"\n}\n' >"$state"
installer migrate4 --no-repo
check "after a finished migration: not offered again" out_lacks migrate4 "An existing PufferPanel installation was found"
printf '{\n  "status": "rolled-back"\n}\n' >"$state"
installer migrate5 --no-repo
check "after fugu rollback: not offered again" out_lacks migrate5 "An existing PufferPanel installation was found"
printf '{\n  "status": "rolled-back",\n  "switchFailed": true\n}\n' >"$state"
installer migrate6 --no-repo
check "after a failed attempt: offered again" out_has migrate6 "migrate it with: sudo /usr/share/fugu/migrate-from-pufferpanel.sh"
rm -f "$state"
rm -rf /etc/pufferpanel

step "removing fugu for the repository tests"
check "removed" pkg_remove

# ---------------------------------------------------------------- repo mode
latest "$NEW_UP"
publish_repo repo-old

step "repo: --dry-run changes nothing"
installer rdry --dry-run
check "exit 0" rc_is 0
check "uses the repository" out_has rdry "Installing from the Fugu package repository"
check "would write the repository config" out_has rdry "[dry-run] would write"
check "no repository files" no_repo_files
check "fugu not installed" not_installed

step "repo: fresh install from the repository (repo has $OLD)"
installer rfresh --yes
check "exit 0" rc_is 0
check "uses the repository" out_has rfresh "Installing from the Fugu package repository"
check "repository configured" repo_files
check "fugu $OLD installed" version_is "$OLD"

step "repo: $NEW is published, the normal package manager upgrade picks it up"
publish_repo repo-new
native_upgrade >/tmp/native.out 2>&1
RC=$?
tail -n 15 /tmp/native.out | sed 's/^/       | /'
check "upgrade exit 0" rc_is 0
check "fugu $NEW installed" version_is "$NEW"

step "repo: re-running the installer keeps the repository and the version"
installer ragain --yes
check "exit 0" rc_is 0
check "uses the repository" out_has ragain "Installing from the Fugu package repository"
check "still $NEW" version_is "$NEW"
check "reports unchanged" out_has ragain "is installed (unchanged)"

step "repo: unreachable repository falls back to the GitHub release"
FUGU_REPO_URL=$SERVER/no-such-repo installer rfallback --yes
check "exit 0" rc_is 0
check "warns about the repository" out_has rfallback "is not reachable"
check "falls back to the release" out_has rfallback "Installing from the GitHub release"
check "still $NEW" version_is "$NEW"

echo
echo "$PRETTY_NAME: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
