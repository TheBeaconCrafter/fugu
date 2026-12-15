#!/usr/bin/env bash
# Switches a machine migrated with migrate-from-pufferpanel.sh back to PufferPanel:
# stops and disables fugu, re-enables and starts pufferpanel and checks that it answers.
#
# Nothing is deleted: Fugu's files stay in /etc/fugu and /var/lib/fugu. Changes made in
# Fugu after the migration are NOT carried back to PufferPanel (take a "fugu backup
# create" first if you need them). The migration is marked as rolled back, so running
# migrate-from-pufferpanel.sh again copies the current PufferPanel data.
#
# Environment overrides (mainly for testing): FUGU_BIN, SYSTEMCTL, FUGU_SYSTEMD_CHECK_DIR.

set -u -o pipefail
# errors are handled explicitly (no set -e: a failed step must still report what to do
# next); files this script or fugu creates are never world-readable
umask 027

FUGU_BIN=${FUGU_BIN:-/usr/sbin/fugu}
SYSTEMCTL=${SYSTEMCTL:-systemctl}
SYSTEMD_CHECK_DIR=${FUGU_SYSTEMD_CHECK_DIR:-/run/systemd/system}

PP_CONFIG=/etc/pufferpanel/config.json
TO_CONFIG=/etc/fugu/config.json
PP_SERVICE=pufferpanel
FUGU_SERVICE=fugu
HEALTH_URL=
HEALTH_TIMEOUT=90
DRY_RUN=0
ASSUME_YES=0

usage() {
	cat <<EOF
Usage: $0 [options]

Stops Fugu and starts the original PufferPanel installation again.

Options:
  --dry-run                 show what would be done
  -y, --yes                 do not ask for confirmation
  --pufferpanel-config PATH PufferPanel config (default $PP_CONFIG)
  --fugu-config PATH        Fugu config (default $TO_CONFIG)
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
	--pufferpanel-config) need_arg "$@"; PP_CONFIG=$2; shift ;;
	--fugu-config) need_arg "$@"; TO_CONFIG=$2; shift ;;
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

case "$HEALTH_TIMEOUT" in
'' | *[!0-9]*) die "--health-timeout must be a number of seconds" ;;
esac

sc() { "$SYSTEMCTL" "$@"; }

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

log "preflight checks"
[ "$(id -u)" -eq 0 ] || die "must be run as root"
command -v "$SYSTEMCTL" >/dev/null 2>&1 || die "systemctl not found, this script needs systemd"
[ -d "$SYSTEMD_CHECK_DIR" ] || die "systemd is not running ($SYSTEMD_CHECK_DIR missing)"
[ -f "$PP_CONFIG" ] || die "PufferPanel config $PP_CONFIG not found, nothing to roll back to"
sc cat "$PP_SERVICE.service" >/dev/null 2>&1 || die "$PP_SERVICE.service is not installed (was the pufferpanel package removed? reinstall it, its data is untouched)"
[ -n "$HEALTH_URL" ] || HEALTH_URL=$(health_url_for "$PP_CONFIG")

if [ "$DRY_RUN" -eq 1 ]; then
	log "dry run, these steps would follow:"
	echo "  systemctl stop $FUGU_SERVICE && systemctl disable $FUGU_SERVICE"
	echo "  systemctl enable $PP_SERVICE && systemctl start $PP_SERVICE"
	echo "  $FUGU_BIN migrate --to-config $TO_CONFIG --mark-rolled-back"
	echo "  health check: $HEALTH_URL (up to ${HEALTH_TIMEOUT}s)"
	exit 0
fi

if [ "$ASSUME_YES" -eq 0 ]; then
	echo "This stops $FUGU_SERVICE and starts $PP_SERVICE again. Changes made in Fugu since the"
	echo "migration are not carried over to PufferPanel; Fugu's files are kept."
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

log "stopping and disabling $FUGU_SERVICE"
sc stop "$FUGU_SERVICE" || warn "could not stop $FUGU_SERVICE"
sc disable "$FUGU_SERVICE" || warn "could not disable $FUGU_SERVICE"
# clear a "failed" state (e.g. fugu crashed), it would keep the system "degraded"
sc reset-failed "$FUGU_SERVICE" >/dev/null 2>&1 || true

if [ -x "$FUGU_BIN" ]; then
	"$FUGU_BIN" migrate --to-config "$TO_CONFIG" --mark-rolled-back || warn "could not mark the migration as rolled back"
fi

log "enabling and starting $PP_SERVICE"
sc enable "$PP_SERVICE" || die "could not enable $PP_SERVICE"
sc start "$PP_SERVICE" || die "could not start $PP_SERVICE, check: journalctl -u $PP_SERVICE"

log "waiting for $HEALTH_URL"
deadline=$(($(date +%s) + HEALTH_TIMEOUT))
while ! { sc is-active --quiet "$PP_SERVICE" && http_ok "$HEALTH_URL"; }; do
	if [ "$(date +%s)" -gt "$deadline" ]; then
		die "$PP_SERVICE did not become healthy within ${HEALTH_TIMEOUT}s, check: journalctl -u $PP_SERVICE"
	fi
	sleep 2
done

log "rollback complete: PufferPanel is running and answering on $HEALTH_URL"
echo "    Fugu's files were kept in $(dirname -- "$TO_CONFIG"); remove the fugu package when no longer needed."
