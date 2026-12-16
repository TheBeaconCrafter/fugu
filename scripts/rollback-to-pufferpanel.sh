#!/usr/bin/env bash
# Switches a machine migrated with migrate-from-pufferpanel.sh back to PufferPanel.
# Run it as "fugu rollback" (the binary embeds this script) or directly.
#
#   preflight checks -> stop fugu and check that it shut down cleanly
#   -> (with --backup: verified backup of Fugu) -> disable fugu
#   -> enable + start pufferpanel -> health check -> mark the migration rolled back
#
# If PufferPanel does not come up, or the script is interrupted, Fugu is started again
# in the state it was in. Nothing is deleted: Fugu's files stay in /etc/fugu and
# /var/lib/fugu, which is why no backup is taken by default. Changes made in Fugu are NOT
# carried back to PufferPanel. Running "fugu migrate" again copies the current
# PufferPanel data and moves the Fugu data aside (<path>.replaced-<timestamp>).
#
# Environment overrides (mainly for testing): FUGU_BIN, SYSTEMCTL, FUGU_SYSTEMD_CHECK_DIR.

set -u -o pipefail
# errors are handled explicitly (a failure after Fugu was stopped must start it again,
# which set -e would skip); files this script or fugu creates are never world-readable
umask 027

FUGU_BIN=${FUGU_BIN:-/usr/sbin/fugu}
SYSTEMCTL=${SYSTEMCTL:-systemctl}
SYSTEMD_CHECK_DIR=${FUGU_SYSTEMD_CHECK_DIR:-/run/systemd/system}

PP_CONFIG=/etc/pufferpanel/config.json
TO_CONFIG=/etc/fugu/config.json
PP_SERVICE=pufferpanel
FUGU_SERVICE=fugu
BACKUP_DIR=/var/backups/fugu
HEALTH_URL=
# 1 while HEALTH_URL is our own default: then /daemon also counts as healthy (a node with
# panel.enable false has no /api/config)
HEALTH_DAEMON_FALLBACK=0
HEALTHY_URL=
HEALTH_TIMEOUT=90
DRY_RUN=0
ASSUME_YES=0
BACKUP=0
FORCE=0

FUGU_WAS_ACTIVE=0
FUGU_WAS_ENABLED=0
PP_WAS_ENABLED=0
REVERT_ARMED=0
BACKUP_FILE=

usage() {
	cat <<EOF
Usage: fugu rollback [options]

Stops Fugu and starts the original PufferPanel installation again.

Options:
  --dry-run                 run all checks and show what would happen, change nothing
  -y, --yes                 do not ask for confirmation
  --backup                  write a verified backup of Fugu to --backup-dir first
                            (Fugu's files stay on disk anyway; the backup includes all
                            server files, so it can be large)
  --no-backup               no backup (the default)
  --backup-dir PATH         where the --backup archive goes (default $BACKUP_DIR)
  --force                   switch even if Fugu did not shut down cleanly
  --service NAME            PufferPanel systemd service (default $PP_SERVICE)
  --pufferpanel-config PATH PufferPanel config (default $PP_CONFIG)
  --fugu-config PATH        Fugu config (default $TO_CONFIG)
  --fugu-bin PATH           fugu binary (default $FUGU_BIN)
  --health-url URL          URL that must answer afterwards
                            (default http://127.0.0.1:<port>/api/config)
  --health-timeout SECONDS  default $HEALTH_TIMEOUT
  -h, --help                show this help
EOF
}

log() { printf '==> %s\n' "$*"; }
warn() { printf 'WARNING: %s\n' "$*" >&2; }
die() {
	printf 'ERROR: %s\n' "$*" >&2
	exit 1
}
need_arg() {
	[ $# -ge 2 ] && [ -n "$2" ] || die "option $1 needs a value"
}

while [ $# -gt 0 ]; do
	case "$1" in
	--dry-run) DRY_RUN=1 ;;
	-y | --yes) ASSUME_YES=1 ;;
	--backup) BACKUP=1 ;;
	--no-backup) BACKUP=0 ;;
	--force) FORCE=1 ;;
	--backup-dir) need_arg "$@"; BACKUP_DIR=$2; shift ;;
	--service) need_arg "$@"; PP_SERVICE=${2%.service}; shift ;;
	--pufferpanel-config) need_arg "$@"; PP_CONFIG=$2; shift ;;
	--fugu-config) need_arg "$@"; TO_CONFIG=$2; shift ;;
	--fugu-bin) need_arg "$@"; FUGU_BIN=$2; shift ;;
	--health-url) need_arg "$@"; HEALTH_URL=$2; shift ;;
	--health-timeout) need_arg "$@"; HEALTH_TIMEOUT=$2; shift ;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		usage >&2
		die "unknown option: $1"
		;;
	esac
	shift
done

case "$PP_SERVICE" in
'' | -* | fugu | *[!a-zA-Z0-9_.@-]*) die "invalid PufferPanel service name" ;;
esac

case "$HEALTH_TIMEOUT" in
'' | *[!0-9]*) die "--health-timeout must be a number of seconds" ;;
esac

# fd 9 is the migration lock; services must not inherit it
sc() { "$SYSTEMCTL" "$@" 9>&-; }

web_host_of() {
	awk '
		/^  "web": *\{/ { inweb = 1; next }
		inweb && /^  \}/ { exit }
		inweb && /"host"/ { sub(/^[^:]*: *"/, ""); sub(/".*$/, ""); print; exit }
	' "$1" 2>/dev/null
}

health_url_for() {
	local hostport host port
	hostport=$(web_host_of "$1")
	[ -n "$hostport" ] || hostport=0.0.0.0:8080
	port=${hostport##*:}
	host=${hostport%:*}
	case "$port" in '' | *[!0-9]*) port=8080 ;; esac
	# the config belongs to the service user while this runs as root: only accept what a
	# host name or IP address can contain
	case "$host" in
	'' | 0.0.0.0 | '[::]' | '::') host=127.0.0.1 ;;
	*[!]A-Za-z0-9.:[-]*)
		warn "ignoring unexpected web.host in $1, checking 127.0.0.1 instead"
		host=127.0.0.1
		;;
	esac
	printf 'http://%s:%s/api/config\n' "$host" "$port"
}

http_ok() {
	local url=$1
	if command -v curl >/dev/null 2>&1; then
		# -q: ignore ~/.curlrc; never send the local health check through a proxy
		curl -q -fsS -o /dev/null --max-time 5 --noproxy '127.0.0.1,localhost,::1' "$url" 2>/dev/null
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O /dev/null -T 5 "$url" 2>/dev/null
	else
		# no HTTP client: settle for a TCP connect. host and port are passed as arguments,
		# never pasted into the command string
		local rest=${url#*://} host port
		rest=${rest%%/*}
		host=${rest%:*}
		port=${rest##*:}
		host=${host#[}
		host=${host%]}
		timeout 5 bash -c 'exec 3<>"/dev/tcp/$1/$2"' _ "$host" "$port" 2>/dev/null
	fi
}

# health_ok <url>: the panel answers on /api/config; a daemon-only node (panel.enable false)
# only on /daemon, which is tried as well unless --health-url was given
health_ok() {
	HEALTHY_URL=$1
	http_ok "$1" && return 0
	[ "$HEALTH_DAEMON_FALLBACK" = 1 ] && [ "${1%/api/config}" != "$1" ] || return 1
	HEALTHY_URL=${1%/api/config}/daemon
	http_ok "$HEALTHY_URL"
}

health_fallback_note() {
	[ "$HEALTH_DAEMON_FALLBACK" = 1 ] && printf ' (or /daemon on a node without the panel)'
	return 0
}

wait_healthy() {
	local service=$1 url=$2 deadline
	deadline=$(($(date +%s) + HEALTH_TIMEOUT))
	while [ "$(date +%s)" -le "$deadline" ]; do
		if sc is-active --quiet "$service" && health_ok "$url"; then
			return 0
		fi
		sleep 2
	done
	return 1
}

# revert: put Fugu back the way it was before this script ran
revert() {
	[ "$REVERT_ARMED" -eq 1 ] || return 0
	REVERT_ARMED=0
	warn "switching back to Fugu"
	sc stop "$PP_SERVICE" >/dev/null 2>&1 || true
	sc reset-failed "$PP_SERVICE" >/dev/null 2>&1 || true
	if [ "$PP_WAS_ENABLED" -eq 0 ]; then
		sc disable "$PP_SERVICE" >/dev/null 2>&1 || true
	fi
	if [ "$FUGU_WAS_ENABLED" -eq 1 ]; then
		sc enable "$FUGU_SERVICE" >/dev/null 2>&1 || warn "could not re-enable $FUGU_SERVICE"
	fi
	if [ "$FUGU_WAS_ACTIVE" -eq 1 ]; then
		if sc start "$FUGU_SERVICE"; then
			log "$FUGU_SERVICE is running again, nothing was changed"
		else
			warn "could not start $FUGU_SERVICE, check: journalctl -u $FUGU_SERVICE"
		fi
	fi
}

fail() {
	printf 'ERROR: %s\n' "$*" >&2
	revert
	exit 1
}

trap 'fail "interrupted"' INT TERM HUP

# ---------------------------------------------------------------- preflight
log "preflight checks"
[ "$(id -u)" -eq 0 ] || die "must be run as root"
if [ "$DRY_RUN" -eq 0 ]; then
	# same lock as the migration: never switch in both directions at once
	exec 9>/run/fugu-migrate.lock || die "cannot open migration lock"
	flock -n 9 || die "a migration or rollback is already running"
fi
command -v "$SYSTEMCTL" >/dev/null 2>&1 || die "systemctl not found, this needs systemd"
[ -d "$SYSTEMD_CHECK_DIR" ] || die "systemd is not running ($SYSTEMD_CHECK_DIR missing)"
[ -f "$PP_CONFIG" ] || die "PufferPanel config $PP_CONFIG not found, nothing to roll back to"
sc cat "$PP_SERVICE.service" >/dev/null 2>&1 || die "$PP_SERVICE.service is not installed, nothing to roll back to (reinstall the pufferpanel package, its data is untouched)"
if [ "$BACKUP" -eq 1 ]; then
	[ -x "$FUGU_BIN" ] || die "fugu binary not found at $FUGU_BIN (needed for --backup)"
	[ -f "$TO_CONFIG" ] || die "Fugu config $TO_CONFIG not found (needed for --backup)"
fi
[ -n "$HEALTH_URL" ] || { HEALTH_URL=$(health_url_for "$PP_CONFIG"); HEALTH_DAEMON_FALLBACK=1; }

sc is-active --quiet "$FUGU_SERVICE" && FUGU_WAS_ACTIVE=1
sc is-enabled --quiet "$FUGU_SERVICE" && FUGU_WAS_ENABLED=1
sc is-enabled --quiet "$PP_SERVICE" && PP_WAS_ENABLED=1

if [ "$FUGU_WAS_ACTIVE" -eq 0 ] && sc is-active --quiet "$PP_SERVICE"; then
	log "$PP_SERVICE is already running and $FUGU_SERVICE is stopped, nothing to do"
	exit 0
fi

backup_target="$BACKUP_DIR/fugu-before-rollback-$(date -u +%Y%m%dT%H%M%SZ).tar.gz"

if [ "$DRY_RUN" -eq 1 ]; then
	log "dry run, these steps would follow:"
	[ "$FUGU_WAS_ACTIVE" -eq 1 ] && echo "  systemctl stop $FUGU_SERVICE (must shut down cleanly)"
	if [ "$BACKUP" -eq 1 ]; then
		echo "  $FUGU_BIN backup create --config $TO_CONFIG --output $backup_target"
	else
		echo "  no backup (Fugu's files stay in $(dirname -- "$TO_CONFIG") and its data root; --backup for one)"
	fi
	echo "  systemctl disable $FUGU_SERVICE"
	echo "  systemctl enable $PP_SERVICE && systemctl start $PP_SERVICE"
	echo "  health check: $HEALTH_URL (up to ${HEALTH_TIMEOUT}s), Fugu is started again on failure"
	echo "  $FUGU_BIN migrate --to-config $TO_CONFIG --mark-rolled-back"
	exit 0
fi

if [ "$ASSUME_YES" -eq 0 ]; then
	echo
	echo "This stops $FUGU_SERVICE and starts $PP_SERVICE again."
	echo "Changes made in Fugu are not carried over to PufferPanel; Fugu's files stay on disk."
	if [ "$BACKUP" -eq 1 ]; then
		echo "Fugu is backed up to $BACKUP_DIR first (--backup)."
	fi
	if [ -r /dev/tty ]; then
		printf 'Proceed? [y/N] '
		read -r answer </dev/tty || answer=
	else
		answer=
	fi
	case "$answer" in
	y | Y | yes | YES) ;;
	*) die "aborted (use --yes to run non-interactively)" ;;
	esac
fi

# ---------------------------------------------------------------- stop fugu
REVERT_ARMED=1
if [ "$FUGU_WAS_ACTIVE" -eq 1 ]; then
	log "stopping $FUGU_SERVICE"
	sc stop "$FUGU_SERVICE" || fail "could not stop $FUGU_SERVICE"
	if ! { [ "$(sc show "$FUGU_SERVICE" -p ActiveState --value)" = inactive ] &&
		[ "$(sc show "$FUGU_SERVICE" -p Result --value)" = success ]; }; then
		if [ "$FORCE" -eq 1 ]; then
			warn "$FUGU_SERVICE did not shut down cleanly, continuing because of --force"
		else
			fail "$FUGU_SERVICE did not shut down cleanly (use --force to switch anyway)"
		fi
	fi
fi
# clear a "failed" state (e.g. fugu crashed), it would keep the system "degraded"
sc reset-failed "$FUGU_SERVICE" >/dev/null 2>&1 || true

if [ "$BACKUP" -eq 1 ]; then
	log "backing up Fugu to $backup_target"
	mkdir -p -- "$BACKUP_DIR" || fail "could not create $BACKUP_DIR"
	# the panel's server backups folder can be huge and is not touched by the switch
	"$FUGU_BIN" --config "$TO_CONFIG" backup create --output "$backup_target" \
		--include-backups=false --source-version "$("$FUGU_BIN" version 2>/dev/null | head -n 1)" 9>&- ||
		fail "backup of Fugu failed (free some space in $BACKUP_DIR, or switch without --backup)"
	"$FUGU_BIN" backup verify "$backup_target" 9>&- >/dev/null || fail "backup verification failed"
	BACKUP_FILE=$backup_target
fi

# ---------------------------------------------------------------- switch over
log "disabling $FUGU_SERVICE"
sc disable "$FUGU_SERVICE" || fail "could not disable $FUGU_SERVICE"
log "enabling and starting $PP_SERVICE"
sc enable "$PP_SERVICE" || fail "could not enable $PP_SERVICE"
sc start "$PP_SERVICE" || fail "could not start $PP_SERVICE, check: journalctl -u $PP_SERVICE"

log "waiting for $HEALTH_URL$(health_fallback_note)"
if ! wait_healthy "$PP_SERVICE" "$HEALTH_URL"; then
	if command -v journalctl >/dev/null 2>&1; then
		journalctl -u "$PP_SERVICE" -n 30 --no-pager 2>/dev/null || true
	fi
	fail "$PP_SERVICE did not become healthy within ${HEALTH_TIMEOUT}s"
fi
REVERT_ARMED=0
trap - INT TERM HUP

if [ -x "$FUGU_BIN" ]; then
	"$FUGU_BIN" migrate --to-config "$TO_CONFIG" --mark-rolled-back 9>&- || warn "could not mark the migration as rolled back"
fi

echo
log "rollback complete: PufferPanel is running and answering on ${HEALTHY_URL:-$HEALTH_URL}"
if [ -n "$BACKUP_FILE" ]; then
	echo "    Fugu backup: $BACKUP_FILE"
fi
echo "    Fugu's files were kept in $(dirname -- "$TO_CONFIG")"
echo "    to switch to Fugu again: fugu migrate (copies PufferPanel's current data)"
