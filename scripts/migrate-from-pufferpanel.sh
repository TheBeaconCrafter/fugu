#!/usr/bin/env bash
# Migrates a Debian/Ubuntu PufferPanel installation to Fugu.
#
#   preflight checks (incl. size, free space and time estimate) -> stop pufferpanel
#   -> fugu migrate (copies the data directly; with --backup a verified full backup first)
#   -> disable pufferpanel -> enable + start fugu -> health check
#
# No backup is taken by default: PufferPanel's files are only read, so going back
# ("fugu rollback") never needs one, and the copy alone already needs as much space as
# the data. Existing Fugu data in the target (e.g. after a rollback) is moved aside to
# <path>.replaced-<timestamp>, never deleted.
#
# Any failure after PufferPanel was stopped rolls back automatically: fugu is stopped and
# disabled, pufferpanel is re-enabled and started again. The PufferPanel installation is
# never modified, so a rollback is always possible ("fugu rollback").
#
# Environment overrides (mainly for testing): FUGU_BIN, SYSTEMCTL, FUGU_SYSTEMD_CHECK_DIR.

set -u -o pipefail
# errors are handled explicitly (a failure after PufferPanel was stopped must roll back,
# which set -e would skip); files this script or fugu creates are never world-readable
umask 027

FUGU_BIN=${FUGU_BIN:-/usr/sbin/fugu}
SYSTEMCTL=${SYSTEMCTL:-systemctl}
SYSTEMD_CHECK_DIR=${FUGU_SYSTEMD_CHECK_DIR:-/run/systemd/system}

FROM_CONFIG=/etc/pufferpanel/config.json
PP_SERVICE=pufferpanel
COPY_ARGS=(--copy-only)
FUGU_SERVICE=fugu
TO_CONFIG=/etc/fugu/config.json
TO_ROOT=/var/lib/fugu
TO_LOGS=/var/log/fugu
TO_WEB=/var/www/fugu
BACKUP_DIR=/var/backups/fugu
HEALTH_URL=
# 1 while HEALTH_URL is our own default: then /daemon also counts as healthy (a node with
# panel.enable false has no /api/config)
HEALTH_DAEMON_FALLBACK=0
HEALTHY_URL=
HEALTH_TIMEOUT=90

DRY_RUN=0
ASSUME_YES=0
KEEP_RUNNING=0
FORCE=0
BACKUP=0

PP_WAS_ACTIVE=0
PP_WAS_ENABLED=0
FUGU_WAS_ENABLED=0
ROLLBACK_ARMED=0
OUT_FILE=

usage() {
	cat <<EOF
Usage: $0 [options]

Migrates the PufferPanel installation on this machine to Fugu.

Options:
  --dry-run                  run all checks and show what would happen, change nothing
  -y, --yes                  do not ask for confirmation
  --keep-pufferpanel-running keep PufferPanel running while the data is copied and only
                             stop it for the switch-over (shorter downtime; changes made
                             during the copy are not carried over)
  --force                    re-copy even if a migration was already completed
  --backup                   write a full, verified backup of PufferPanel to --backup-dir
                             before copying (needs as much free space again as the data)
  --service NAME             source systemd service (default pufferpanel)
  --from-base-dir PATH       base for relative paths in the source config
  --include-cache            copy the download cache
  --from-config PATH         PufferPanel config (default $FROM_CONFIG)
  --to-config PATH           Fugu config (default $TO_CONFIG)
  --to-root PATH             Fugu data root (default $TO_ROOT)
  --backup-dir PATH          where the --backup archive goes (default $BACKUP_DIR)
  --fugu-bin PATH            fugu binary (default $FUGU_BIN)
  --health-url URL           URL that must answer after the switch
                             (default http://127.0.0.1:<port>/api/config from the Fugu config)
  --health-timeout SECONDS   how long to wait for the health check (default $HEALTH_TIMEOUT)
  -h, --help                 show this help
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
	--keep-pufferpanel-running) KEEP_RUNNING=1 ;;
	--force) FORCE=1 ;;
	--backup) BACKUP=1 ;;
	--service) need_arg "$@"; PP_SERVICE=${2%.service}; shift ;;
	--from-base-dir) need_arg "$@"; COPY_ARGS+=(--from-base-dir "$2"); shift ;;
	--include-cache) COPY_ARGS+=(--include-cache) ;;
	--from-config) need_arg "$@"; FROM_CONFIG=$2; shift ;;
	--to-config) need_arg "$@"; TO_CONFIG=$2; shift ;;
	--to-root) need_arg "$@"; TO_ROOT=$2; shift ;;
	--backup-dir) need_arg "$@"; BACKUP_DIR=$2; shift ;;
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

sc() { "$SYSTEMCTL" "$@" 9>&-; }

unit_known() { sc cat "$1.service" >/dev/null 2>&1; }

# web_host_of CONFIG: "host:port" of the top-level web.host key, empty when not found.
# Matches the 2-space indented layout written by fugu and by viper.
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

mark_rolled_back() {
	# Fugu never served: the next run may replace this copy instead of moving it aside
	"$FUGU_BIN" migrate --to-config "$TO_CONFIG" --mark-rolled-back --switch-failed >/dev/null 2>&1 ||
		warn "could not mark the migration as rolled back"
}

rollback() {
	[ "$ROLLBACK_ARMED" -eq 1 ] || return 0
	ROLLBACK_ARMED=0
	warn "rolling back to PufferPanel"
	sc stop "$FUGU_SERVICE" >/dev/null 2>&1 || true
	# a failed start leaves the unit "failed", which keeps the whole system "degraded"
	sc reset-failed "$FUGU_SERVICE" >/dev/null 2>&1 || true
	if [ "$FUGU_WAS_ENABLED" -eq 0 ]; then
		sc disable "$FUGU_SERVICE" >/dev/null 2>&1 || true
	fi
	if [ "$PP_WAS_ENABLED" -eq 1 ]; then
		sc enable "$PP_SERVICE" >/dev/null 2>&1 || warn "could not re-enable $PP_SERVICE"
	fi
	if [ "$PP_WAS_ACTIVE" -eq 1 ]; then
		if sc start "$PP_SERVICE"; then
			log "$PP_SERVICE is running again"
		else
			warn "could not start $PP_SERVICE, check: journalctl -u $PP_SERVICE"
		fi
	fi
	mark_rolled_back
	warn "rollback finished; the Fugu copy was left in $TO_ROOT for inspection"
}

fail() {
	printf 'ERROR: %s\n' "$*" >&2
	rollback
	exit 1
}

cleanup() {
	if [ -n "$OUT_FILE" ]; then
		rm -f -- "$OUT_FILE"
	fi
}

trap 'fail "interrupted"' INT TERM HUP
trap cleanup EXIT

# ---------------------------------------------------------------- preflight
log "preflight checks"
# Protect the whole stop/copy/start sequence, including rollback. The Go
# archive lock alone ends before the service switch.
[ "$(id -u)" -eq 0 ] || die "must be run as root"
if [ "$DRY_RUN" -eq 0 ]; then
	exec 9>/run/fugu-migrate.lock || die "cannot open migration lock"
	flock -n 9 || die "another migration is running or flock is unavailable"
fi
command -v "$SYSTEMCTL" >/dev/null 2>&1 || die "systemctl not found, this script needs systemd"
[ -d "$SYSTEMD_CHECK_DIR" ] || die "systemd is not running ($SYSTEMD_CHECK_DIR missing)"
[ -x "$FUGU_BIN" ] || die "fugu binary not found at $FUGU_BIN (install the fugu package first)"
[ -f "$FROM_CONFIG" ] || die "no PufferPanel installation found: $FROM_CONFIG does not exist"
unit_known "$FUGU_SERVICE" || die "$FUGU_SERVICE.service is not installed (install the fugu package first)"
if unit_known "$PP_SERVICE"; then
	sc is-active --quiet "$PP_SERVICE" && PP_WAS_ACTIVE=1
	sc is-enabled --quiet "$PP_SERVICE" && PP_WAS_ENABLED=1
else
	die "$PP_SERVICE.service not found; use fugu migrate --copy-only for offline data"
fi
sc is-enabled --quiet "$FUGU_SERVICE" && FUGU_WAS_ENABLED=1

migrate_args=("${COPY_ARGS[@]}" --from-config "$FROM_CONFIG" --to-config "$TO_CONFIG" --to-root "$TO_ROOT"
	--to-logs "$TO_LOGS" --to-web "$TO_WEB" --backup-dir "$BACKUP_DIR" --service "$PP_SERVICE")
[ "$FORCE" -eq 1 ] && migrate_args+=(--force)
[ "$BACKUP" -eq 1 ] && migrate_args+=(--backup)

# the dry run of fugu migrate validates the config and the target, and tells us the data root
plan=$("$FUGU_BIN" migrate "${migrate_args[@]}" --dry-run 2>&1) || {
	printf '%s\n' "$plan" >&2
	die "fugu migrate --dry-run failed"
}
src_root=$(printf '%s\n' "$plan" | awk -F': *' '/^  data root:/ { print $2; exit }')
[ -n "$src_root" ] || src_root=/var/lib/pufferpanel

already_done=0
case "$plan" in *'already complete'*) already_done=1 ;; esac

if sc is-active --quiet "$FUGU_SERVICE"; then
	if [ "$already_done" -eq 1 ] && [ "$FORCE" -eq 0 ]; then
		log "already migrated and $FUGU_SERVICE is running, nothing to do"
		exit 0
	fi
	die "$FUGU_SERVICE.service is already running; stop it first (systemctl stop $FUGU_SERVICE)"
fi

# size, free space and time estimate, as measured by fugu migrate --dry-run
estimate=$(printf '%s\n' "$plan" | awk '/^Disk space and time:/ { on = 1 } on && /^$/ { exit } on { print }')
est_time=$(printf '%s\n' "$plan" | sed -n 's/^  estimated time: //p' | head -n 1)
size=$(printf '%s\n' "$plan" | sed -n 's/^  data to copy: *//p' | head -n 1)
log "PufferPanel data: $src_root (${size:-nothing to copy}), service active=$PP_WAS_ACTIVE enabled=$PP_WAS_ENABLED"

# downtime_text: how long PufferPanel and its game servers are offline
downtime_text() {
	local text startup
	startup="while Fugu starts (usually under a minute; if Fugu does not answer within ${HEALTH_TIMEOUT}s, PufferPanel is started again). Game servers set to start automatically come back up with Fugu."
	if [ "$PP_WAS_ACTIVE" -eq 0 ]; then
		text="Downtime: none, PufferPanel is not running."
	elif [ "$KEEP_RUNNING" -eq 1 ]; then
		text="Downtime: PufferPanel stays up during the copy (changes made meanwhile are not carried over); it and its game servers are offline only for the switch-over and $startup"
	else
		text="Downtime: PufferPanel and all its game servers are offline while the data is copied (${est_time:-a short time}) and $startup"
	fi
	printf '%s\n' "$text" | fold -s -w 88 | sed 's/ *$//'
}

show_estimate() {
	[ -n "$estimate" ] || return 0
	echo
	printf '%s\n' "$estimate"
	echo
	downtime_text
	if [ "$BACKUP" -eq 1 ]; then
		echo "A full backup of PufferPanel is written to $BACKUP_DIR first (--backup)."
	else
		echo "No backup is taken (PufferPanel's files are only read; add --backup for one)."
	fi
}

check_space() {
	case "$estimate" in
	*'NOT ENOUGH DISK SPACE'*)
		die "not enough free disk space for the migration (see above); nothing was changed"
		;;
	esac
}

if [ "$DRY_RUN" -eq 1 ]; then
	[ -n "$HEALTH_URL" ] || { HEALTH_URL=$(health_url_for "$FROM_CONFIG"); HEALTH_DAEMON_FALLBACK=1; }
	printf '%s\n' "$plan"
	if [ -n "$estimate" ]; then
		echo
		downtime_text
	fi
	check_space
	echo
	log "dry run, these steps would follow:"
	if [ "$PP_WAS_ACTIVE" -eq 1 ] && [ "$KEEP_RUNNING" -eq 0 ]; then
		echo "  systemctl stop $PP_SERVICE"
	fi
	echo "  $FUGU_BIN migrate ${migrate_args[*]}"
	[ "$BACKUP" -eq 1 ] && echo "  $FUGU_BIN backup verify <backup>"
	if [ "$PP_WAS_ACTIVE" -eq 1 ] && [ "$KEEP_RUNNING" -eq 1 ]; then
		echo "  systemctl stop $PP_SERVICE"
	fi
	[ "$PP_WAS_ENABLED" -eq 1 ] && echo "  systemctl disable $PP_SERVICE"
	echo "  systemctl enable $FUGU_SERVICE && systemctl start $FUGU_SERVICE"
	echo "  health check: $HEALTH_URL (up to ${HEALTH_TIMEOUT}s), automatic rollback on failure"
	exit 0
fi

show_estimate
check_space

if [ "$ASSUME_YES" -eq 0 ]; then
	echo
	echo "This will stop $PP_SERVICE, copy its data to Fugu and start $FUGU_SERVICE."
	echo "PufferPanel's own files are not modified."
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

stop_source() {
	sc stop "$PP_SERVICE" || fail "could not stop $PP_SERVICE"
	[ "$(sc show "$PP_SERVICE" -p ActiveState --value)" = inactive ] &&
		[ "$(sc show "$PP_SERVICE" -p Result --value)" = success ] ||
		fail "$PP_SERVICE did not shut down cleanly"
}

# ---------------------------------------------------------------- migrate
if [ "$PP_WAS_ACTIVE" -eq 1 ] && [ "$KEEP_RUNNING" -eq 0 ]; then
	log "stopping $PP_SERVICE"
	ROLLBACK_ARMED=1
	stop_source
fi

if [ "$BACKUP" -eq 1 ]; then
	log "running fugu migrate (a full backup is written to $BACKUP_DIR first)"
else
	log "running fugu migrate (copying the data directly, no backup)"
fi
OUT_FILE=$(mktemp "${TMPDIR:-/tmp}/fugu-migrate.XXXXXXXXXX") || fail "could not create a temporary file"
"$FUGU_BIN" migrate "${migrate_args[@]}" 2>&1 | tee "$OUT_FILE"
status=${PIPESTATUS[0]}
backup_file=$(sed -n 's/^Full backup of the PufferPanel installation: //p' "$OUT_FILE" | tail -n 1)
moved_aside=$(sed -n 's/^  rm -rf -- //p' "$OUT_FILE" | tail -n 1)
rm -f -- "$OUT_FILE"
OUT_FILE=
[ "$status" -eq 0 ] || fail "fugu migrate failed"

if [ "$BACKUP" -eq 1 ]; then
	if [ -n "$backup_file" ] && [ -f "$backup_file" ]; then
		log "verifying backup $backup_file"
		"$FUGU_BIN" backup verify "$backup_file" || fail "backup verification failed"
	else
		fail "could not find the pre-migration backup in the migrate output"
	fi
fi

# ---------------------------------------------------------------- switch over
[ -n "$HEALTH_URL" ] || { HEALTH_URL=$(health_url_for "$TO_CONFIG"); HEALTH_DAEMON_FALLBACK=1; }
ROLLBACK_ARMED=1
if [ "$PP_WAS_ACTIVE" -eq 1 ] && [ "$KEEP_RUNNING" -eq 1 ]; then
	log "stopping $PP_SERVICE"
	stop_source
fi
if [ "$PP_WAS_ENABLED" -eq 1 ]; then
	log "disabling $PP_SERVICE"
	sc disable "$PP_SERVICE" || fail "could not disable $PP_SERVICE"
fi
log "enabling and starting $FUGU_SERVICE"
sc enable "$FUGU_SERVICE" || fail "could not enable $FUGU_SERVICE"
sc start "$FUGU_SERVICE" || fail "could not start $FUGU_SERVICE, check: journalctl -u $FUGU_SERVICE"

log "waiting for $HEALTH_URL$(health_fallback_note)"
if ! wait_healthy "$FUGU_SERVICE" "$HEALTH_URL"; then
	if command -v journalctl >/dev/null 2>&1; then
		journalctl -u "$FUGU_SERVICE" -n 30 --no-pager 2>/dev/null || true
	fi
	fail "$FUGU_SERVICE did not become healthy within ${HEALTH_TIMEOUT}s"
fi
ROLLBACK_ARMED=0
trap - INT TERM HUP

echo
log "migration complete: Fugu is running and answering on ${HEALTHY_URL:-$HEALTH_URL}"
if [ -n "$backup_file" ]; then
	echo "    pre-migration backup: $backup_file"
else
	echo "    no backup was taken (not needed to go back: PufferPanel's files were only read)"
fi
if [ -n "$moved_aside" ]; then
	echo "    the replaced Fugu data was moved aside, delete it when you no longer need it:"
	echo "      rm -rf -- $moved_aside"
fi
echo "    PufferPanel is stopped and disabled but untouched in $(dirname -- "$FROM_CONFIG") and $src_root"
echo "    to go back to PufferPanel: fugu rollback"
