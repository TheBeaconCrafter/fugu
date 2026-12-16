#!/usr/bin/env bash
# Installs or upgrades Fugu on Debian, Ubuntu, Fedora, RHEL, Rocky and Alma (amd64, arm64).
#
#   curl -fsSL https://raw.githubusercontent.com/TheBeaconCrafter/fugu/v3/scripts/install.sh | sudo bash
#   curl -fsSL .../install.sh | sudo bash -s -- --dry-run
#
# By default it downloads the package from the GitHub release, checks it against the
# release's SHA256SUMS and installs that. Running the script again (or `sudo fugu update`)
# upgrades to the latest release. With --repo, FUGU_REPO_URL, or a Fugu apt/dnf repository
# already configured on the system, it uses the signed package repository instead (and falls
# back to the release if that cannot be reached). See docs/install.md.
#
# Everything is inside main(), which only runs once the whole file has been downloaded,
# so a cut-off download never runs half a script.
#
# Environment (mirrors and tests):
#   FUGU_REPO_URL      package repository; setting it turns repository mode on
#                      (default https://thebeaconcrafter.github.io/fugu with --repo)
#   FUGU_RELEASES_URL  GitHub releases page (default https://github.com/TheBeaconCrafter/fugu/releases)

set -euo pipefail

DEFAULT_REPO_URL=https://thebeaconcrafter.github.io/fugu
DEFAULT_RELEASES_URL=https://github.com/TheBeaconCrafter/fugu/releases
MIGRATE_SCRIPT=/usr/share/fugu/migrate-from-pufferpanel.sh
APT_KEYRING=/etc/apt/keyrings/fugu.asc
APT_SOURCES=/etc/apt/sources.list.d/fugu.sources
DNF_REPO=/etc/yum.repos.d/fugu.repo

usage() {
	cat <<EOF
Install or upgrade Fugu.

Usage: install.sh [options]
  (piped: curl -fsSL <url>/install.sh | sudo bash -s -- [options])

Options:
  --version X   install release X (e.g. 3.1.0) instead of the latest one
  --repo        install from the signed Fugu apt/dnf repository (falls back to the
                GitHub release when it cannot be reached)
  --no-repo     never use a package repository, not even one already configured
                (the GitHub release is the default anyway)
  --dry-run     show what would be done, change nothing (does not need root)
  --migrate     after installing, migrate an existing PufferPanel installation with
                $MIGRATE_SCRIPT (it shows the data size, free space and an
                estimated duration first; PufferPanel's files are only read)
  --backup      with --migrate: write a full backup of PufferPanel first (needs as much
                free space again as its data; not needed to go back)
  -y, --yes     do not ask questions (also passed on to the migration)
  -h, --help    show this help

Environment: FUGU_REPO_URL, FUGU_RELEASES_URL (mirrors).
EOF
}

# ---- output ------------------------------------------------------------------------

setup_colors() {
	if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
		C_BOLD=$'\033[1m' C_RED=$'\033[31m' C_YELLOW=$'\033[33m' C_GREEN=$'\033[32m' C_RESET=$'\033[0m'
	else
		C_BOLD='' C_RED='' C_YELLOW='' C_GREEN='' C_RESET=''
	fi
}
step() { printf '%s==> %s%s\n' "$C_BOLD" "$*" "$C_RESET"; }
info() { printf '    %s\n' "$*"; }
ok() { printf '%s==> %s%s\n' "$C_GREEN" "$*" "$C_RESET"; }
warn() { printf '%swarning:%s %s\n' "$C_YELLOW" "$C_RESET" "$*" >&2; }
die() {
	printf '%serror:%s %s\n' "$C_RED" "$C_RESET" "$*" >&2
	exit 1
}

# run <command...>: runs a command that changes the system, or only prints it (--dry-run).
run() {
	if [ "$DRY_RUN" = 1 ]; then
		printf '    [dry-run] would run: %s\n' "$*"
		return 0
	fi
	printf '    $ %s\n' "$*"
	"$@"
}

# install_file <mode> <dest> <content>: writes a file (or only says so with --dry-run).
install_file() {
	local mode=$1 dest=$2 content=$3
	if [ "$DRY_RUN" = 1 ]; then
		printf '    [dry-run] would write %s\n' "$dest"
		return 0
	fi
	printf '    writing %s\n' "$dest"
	mkdir -p "$(dirname "$dest")"
	printf '%s\n' "$content" >"$dest.tmp.$$"
	chmod "$mode" "$dest.tmp.$$"
	mv -f "$dest.tmp.$$" "$dest"
}

# ---- downloads ---------------------------------------------------------------------

# fetch <url> <file>
fetch() {
	if command -v curl >/dev/null 2>&1; then
		local proto=()
		case "$1" in
		https://*) proto=(--proto '=https' --proto-redir '=https') ;;
		esac
		curl -fsSL ${proto[@]+"${proto[@]}"} --retry 2 --connect-timeout 15 -o "$2" "$1"
	else
		wget -q -T 30 -t 2 -O "$2" "$1"
	fi
}

# ---- platform ----------------------------------------------------------------------

detect_platform() {
	case "$(uname -m)" in
	x86_64 | amd64) DEB_ARCH=amd64 RPM_ARCH=x86_64 ;;
	aarch64 | arm64) DEB_ARCH=arm64 RPM_ARCH=aarch64 ;;
	*) die "unsupported CPU architecture $(uname -m); Fugu packages exist for amd64 and arm64" ;;
	esac
	[ "$(uname -s)" = Linux ] || die "Fugu packages are for Linux only"

	local id='' like='' name=''
	if [ -r /etc/os-release ]; then
		# shellcheck disable=SC1091
		id=$(. /etc/os-release && echo "${ID:-}")
		# shellcheck disable=SC1091
		like=$(. /etc/os-release && echo "${ID_LIKE:-}")
		# shellcheck disable=SC1091
		name=$(. /etc/os-release && echo "${PRETTY_NAME:-${ID:-}}")
	fi
	OS_NAME=${name:-unknown Linux}

	FAMILY=
	case " $id $like " in
	*" debian "* | *" ubuntu "*) FAMILY=deb ;;
	*" fedora "* | *" rhel "* | *" centos "*) FAMILY=rpm ;;
	esac
	if [ -z "$FAMILY" ]; then
		if command -v apt-get >/dev/null 2>&1 && command -v dpkg >/dev/null 2>&1; then
			FAMILY=deb
		elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
			FAMILY=rpm
		else
			die "unsupported distribution ($OS_NAME): need apt (Debian/Ubuntu) or dnf (Fedora/RHEL)"
		fi
	fi

	if [ "$FAMILY" = deb ]; then
		command -v apt-get >/dev/null 2>&1 || die "apt-get not found on $OS_NAME"
		PKG_TOOL=apt-get
	elif command -v dnf >/dev/null 2>&1; then
		PKG_TOOL=dnf
	elif command -v yum >/dev/null 2>&1; then
		PKG_TOOL=yum
	else
		die "dnf/yum not found on $OS_NAME"
	fi

	command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 ||
		die "curl or wget is required (e.g. $PKG_TOOL install curl)"
	command -v sha256sum >/dev/null 2>&1 || die "sha256sum (coreutils) is required"
}

# Prints the installed fugu package version (version-release), empty if not installed.
installed_version() {
	if [ "$FAMILY" = deb ]; then
		if [ "$(dpkg-query -W -f='${db:Status-Status}' fugu 2>/dev/null || true)" = installed ]; then
			dpkg-query -W -f='${Version}' fugu
		fi
	else
		if rpm -q fugu >/dev/null 2>&1; then
			rpm -q --qf '%{VERSION}-%{RELEASE}' fugu
		fi
	fi
}

# version_cmp <a> <b>: prints lt, eq or gt (package versions, version-release).
version_cmp() {
	if [ "$1" = "$2" ]; then
		echo eq
	elif [ "$FAMILY" = deb ]; then
		if dpkg --compare-versions "$1" lt "$2"; then echo lt; else echo gt; fi
	elif [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n 1)" = "$1" ]; then
		echo lt
	else
		echo gt
	fi
}

# ---- package repository ------------------------------------------------------------

repo_configured() {
	if [ "$FAMILY" = deb ]; then
		[ -f "$APT_SOURCES" ] || grep -rqsF -- "$REPO_URL/apt" /etc/apt/sources.list.d/ /etc/apt/sources.list
	else
		[ -f "$DNF_REPO" ] || grep -rqsF -- "$REPO_URL/rpm" /etc/yum.repos.d/
	fi
}

# Checks the repository is reachable and has metadata for this system. Leaves the key in
# $TMP/fugu.asc.
repo_available() {
	local meta
	if [ "$FAMILY" = deb ]; then meta=apt/dists/stable/InRelease; else meta=rpm/repodata/repomd.xml; fi
	fetch "$REPO_URL/fugu.asc" "$TMP/fugu.asc" 2>/dev/null &&
		grep -q 'BEGIN PGP PUBLIC KEY BLOCK' "$TMP/fugu.asc" &&
		fetch "$REPO_URL/$meta" "$TMP/repo-meta" 2>/dev/null
}

add_repo() {
	ADDED_REPO_FILES=()
	if [ "$FAMILY" = deb ]; then
		[ -f "$APT_KEYRING" ] || ADDED_REPO_FILES+=("$APT_KEYRING")
		install_file 0644 "$APT_KEYRING" "$(cat "$TMP/fugu.asc")"
		if repo_configured; then
			info "the Fugu apt repository is already configured"
		else
			ADDED_REPO_FILES+=("$APT_SOURCES")
			install_file 0644 "$APT_SOURCES" "Types: deb
URIs: $REPO_URL/apt
Suites: stable
Components: main
Signed-By: $APT_KEYRING"
		fi
	else
		if repo_configured; then
			info "the Fugu dnf repository is already configured"
		else
			ADDED_REPO_FILES+=("$DNF_REPO")
			install_file 0644 "$DNF_REPO" "[fugu]
name=Fugu
baseurl=$REPO_URL/rpm
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$REPO_URL/fugu.asc"
		fi
	fi
}

remove_added_repo() {
	local f
	for f in ${ADDED_REPO_FILES[@]+"${ADDED_REPO_FILES[@]}"}; do
		[ "$DRY_RUN" = 1 ] || rm -f "$f"
	done
	ADDED_REPO_FILES=()
}

install_from_repo() {
	step "Installing from the Fugu package repository ($REPO_URL)"
	add_repo || return 1
	if [ "$FAMILY" = deb ]; then
		local target=fugu flags=()
		if [ -n "$VERSION" ]; then
			target="fugu=$VERSION-1"
			flags+=(--allow-downgrades)
		fi
		run apt-get update -q || return 1
		run apt-get install -y -q ${flags[@]+"${flags[@]}"} "$target" || return 1
	else
		local target=fugu how=install refresh=()
		[ "$PKG_TOOL" = dnf ] && refresh=(--refresh)
		[ -n "$VERSION" ] && target="fugu-$VERSION"
		if [ -n "$BEFORE" ] && [ -z "$VERSION" ]; then
			how=upgrade
		elif [ -n "$BEFORE" ] && [ "$(version_cmp "$BEFORE" "$VERSION-1")" = gt ]; then
			how=downgrade
		fi
		run "$PKG_TOOL" -y "$how" ${refresh[@]+"${refresh[@]}"} "$target" || return 1
	fi
}

# ---- GitHub release ----------------------------------------------------------------

install_from_release() {
	local base sums_url
	base=${RELEASES_URL%/}
	if [ -n "$VERSION" ]; then
		sums_url="$base/download/v$VERSION/SHA256SUMS"
	else
		sums_url="$base/latest/download/SHA256SUMS"
	fi
	step "Installing from the GitHub release"
	info "checksums: $sums_url"
	fetch "$sums_url" "$TMP/SHA256SUMS" ||
		die "could not download $sums_url${VERSION:+ (does release v$VERSION exist?)}"

	# SHA256SUMS lines: "<sha256>  <file>" (or " *<file>")
	local pattern file pkg_version
	if [ "$FAMILY" = deb ]; then
		pattern="^fugu_[0-9A-Za-z.+~-]+_${DEB_ARCH}\\.deb\$"
	else
		pattern="^fugu-[0-9A-Za-z.+~-]+\\.${RPM_ARCH}\\.rpm\$"
	fi
	file=$(awk '{ f = $2; sub(/^\*/, "", f); print f }' "$TMP/SHA256SUMS" | grep -E "$pattern" | head -n 1 || true)
	[ -n "$file" ] || die "the release has no $FAMILY package for $DEB_ARCH (see $sums_url)"
	case "$file" in
	*/* | *..*) die "invalid package filename in SHA256SUMS: $file" ;;
	esac
	case "$file" in
	*.deb) pkg_version=${file#fugu_} pkg_version=${pkg_version%_"$DEB_ARCH".deb} ;;
	*) pkg_version=${file#fugu-} pkg_version=${pkg_version%."$RPM_ARCH".rpm} ;;
	esac
	info "release package: $file (version $pkg_version)"

	if [ -n "$BEFORE" ] && [ "$(version_cmp "$BEFORE" "$pkg_version")" = eq ]; then
		ok "Fugu $BEFORE is already installed and up to date"
		return 0
	fi

	local url=${sums_url%/SHA256SUMS}/$file
	if [ "$DRY_RUN" = 1 ]; then
		info "[dry-run] would download $url and check its SHA256"
	else
		info "downloading $url"
		fetch "$url" "$TMP/$file" || die "could not download $url"
		local expected actual
		expected=$(awk -v f="$file" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print $1; exit } }' "$TMP/SHA256SUMS")
		actual=$(sha256sum "$TMP/$file" | awk '{ print $1 }')
		if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
			die "checksum mismatch for $file: expected ${expected:-<none>}, got $actual. Nothing was installed."
		fi
		info "sha256 ok: $actual"
	fi

	local how=install
	if [ -n "$BEFORE" ]; then
		case "$(version_cmp "$BEFORE" "$pkg_version")" in
		lt) how=upgrade ;;
		gt) how=downgrade ;;
		esac
	fi
	if [ "$FAMILY" = deb ]; then
		run apt-get update -q || warn "apt-get update failed, trying to install anyway"
		local flags=()
		[ "$how" = downgrade ] && flags+=(--allow-downgrades)
		run apt-get install -y -q ${flags[@]+"${flags[@]}"} "$TMP/$file"
	else
		run "$PKG_TOOL" -y "$how" "$TMP/$file"
	fi
}

# ---- PufferPanel migration ---------------------------------------------------------

pufferpanel_present() {
	[ -f /etc/pufferpanel/config.json ]
}

can_prompt() {
	[ "$ASSUME_YES" = 0 ] && [ -t 1 ] && { : </dev/tty; } 2>/dev/null
}

# migration_settled: a migration finished, or was rolled back on purpose with
# "fugu rollback". A failed attempt (rolled back automatically, "switchFailed") or a
# missing state file means the migration is offered again.
migration_settled() {
	local state=/etc/fugu/migrated-from-pufferpanel.json
	[ -f "$state" ] || return 1
	grep -q '"switchFailed": *true' "$state" && return 1
	grep -qE '"status": *"(complete|rolled-back)"' "$state"
}

maybe_migrate() {
	if ! pufferpanel_present; then
		[ "$MIGRATE" = 1 ] && info "no PufferPanel installation found (/etc/pufferpanel/config.json), nothing to migrate"
		return 0
	fi
	if [ "$MIGRATE" = 0 ] && migration_settled; then
		return 0
	fi

	local args=()
	[ "$ASSUME_YES" = 1 ] && args+=(--yes)
	[ "$MIGRATE_BACKUP" = 1 ] && args+=(--backup)
	if [ "$MIGRATE" = 0 ]; then
		echo
		step "An existing PufferPanel installation was found (/etc/pufferpanel)"
		info "Fugu can copy its data over; PufferPanel's files stay untouched, so you can go back"
		info "with 'fugu rollback'. The size, free disk space and an estimated duration are shown"
		info "before anything is stopped."
		if [ "$DRY_RUN" = 0 ] && can_prompt; then
			local answer=''
			printf '    Migrate it now? [y/N] '
			read -r answer </dev/tty || answer=''
			case "$answer" in
			y | Y | yes | YES) ;;
			*)
				info "skipped. Migrate later with: sudo $MIGRATE_SCRIPT"
				return 0
				;;
			esac
		else
			info "migrate it with: sudo $MIGRATE_SCRIPT   (or re-run this script with --migrate)"
			return 0
		fi
	fi

	step "Migrating PufferPanel to Fugu"
	if [ "$DRY_RUN" = 0 ] && [ ! -x "$MIGRATE_SCRIPT" ]; then
		die "$MIGRATE_SCRIPT not found; is the fugu package installed?"
	fi
	run "$MIGRATE_SCRIPT" ${args[@]+"${args[@]}"}
}

TMP=
cleanup() {
	if [ -n "${TMP:-}" ]; then
		rm -rf -- "$TMP"
	fi
}

# ---- main --------------------------------------------------------------------------

main() {
	setup_colors
	VERSION='' NO_REPO=0 USE_REPO=0 DRY_RUN=0 MIGRATE=0 ASSUME_YES=0 MIGRATE_BACKUP=0
	while [ $# -gt 0 ]; do
		case "$1" in
		--version)
			[ $# -ge 2 ] || die "--version needs a value, e.g. --version 3.1.0"
			VERSION=$2
			shift
			;;
		--version=*) VERSION=${1#*=} ;;
		--no-repo) NO_REPO=1 ;;
		--repo) USE_REPO=1 ;;
		--dry-run) DRY_RUN=1 ;;
		--migrate) MIGRATE=1 ;;
		--backup) MIGRATE_BACKUP=1 ;;
		-y | --yes) ASSUME_YES=1 ;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "unknown option: $1 (see --help)" ;;
		esac
		shift
	done
	VERSION=${VERSION#v}
	if [ -n "$VERSION" ] && ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$ ]]; then
		die "invalid version: $VERSION (expected something like 3.1.0)"
	fi

	[ -n "${FUGU_REPO_URL:-}" ] && USE_REPO=1
	REPO_URL=${FUGU_REPO_URL:-$DEFAULT_REPO_URL}
	REPO_URL=${REPO_URL%/}
	RELEASES_URL=${FUGU_RELEASES_URL:-$DEFAULT_RELEASES_URL}
	ADDED_REPO_FILES=()

	if [ "$DRY_RUN" = 0 ] && [ "$(id -u)" -ne 0 ]; then
		die "this script installs packages and must run as root (pipe it to 'sudo bash', or use --dry-run)"
	fi

	detect_platform
	TMP=$(mktemp -d "${TMPDIR:-/tmp}/fugu-install.XXXXXX")
	trap cleanup EXIT

	BEFORE=$(installed_version)
	step "Fugu installer${VERSION:+ (version $VERSION)}"
	[ "$DRY_RUN" = 1 ] && info "dry run: nothing will be changed"
	info "system:    $OS_NAME, $DEB_ARCH, $PKG_TOOL"
	info "installed: ${BEFORE:-no}"

	local via=release
	# the repository is only used when asked for (or already set up): it is not published
	# yet, and probing it on every install would only print a warning
	if [ "$NO_REPO" = 0 ] && [ "$USE_REPO" = 0 ] && repo_configured; then
		USE_REPO=1
	fi
	if [ "$NO_REPO" = 0 ] && [ "$USE_REPO" = 1 ]; then
		if repo_available; then
			via=repo
		else
			warn "the Fugu package repository ($REPO_URL) is not reachable, using the GitHub release instead"
		fi
	fi

	if [ "$via" = repo ]; then
		if ! install_from_repo; then
			[ "$DRY_RUN" = 1 ] && exit 1
			warn "installing from the package repository failed, trying the GitHub release"
			remove_added_repo
			install_from_release
		fi
	else
		install_from_release
	fi

	if [ "$DRY_RUN" = 1 ]; then
		maybe_migrate
		ok "Dry run finished, nothing was changed"
		return 0
	fi

	local after
	after=$(installed_version)
	[ -n "$after" ] || die "fugu is not installed after all, see the output above"
	echo
	if [ -z "$BEFORE" ]; then
		ok "Fugu $after installed"
	elif [ "$BEFORE" = "$after" ]; then
		ok "Fugu $after is installed (unchanged)"
	else
		ok "Fugu upgraded: $BEFORE -> $after"
	fi
	if [ "$via" = repo ]; then
		if [ "$FAMILY" = deb ]; then
			info "updates: sudo apt update && sudo apt upgrade   (or run this script again)"
		else
			info "updates: sudo $PKG_TOOL upgrade   (or run this script again)"
		fi
	else
		info "updates: sudo fugu update   (or run this script again; 'fugu update --check' only checks)"
	fi
	if [ -z "$BEFORE" ]; then
		info "start:   sudo systemctl enable --now fugu"
		info "admin:   sudo runuser -u fugu -- fugu --config /etc/fugu/config.json user add --admin"
	fi

	maybe_migrate
}

main "$@"
