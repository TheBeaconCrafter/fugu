#!/usr/bin/env bash
# Runs inside a disposable debian:bookworm container (see run-migration-test.sh).
# Expects the repository at /src (read-only) and a linux fugu binary at /work/fugu.
#
# Sets up a real PufferPanel install (the same binary under the pufferpanel name, the
# upstream package scripts and unit), a fake systemctl, installs the fugu package files and
# exercises migrate-from-pufferpanel.sh and rollback-to-pufferpanel.sh.

set -euo pipefail

SRC=${SRC:-/src}
BIN=${BIN:-/work/fugu}
STATE=/run/fake-systemd
MIGRATE=/usr/share/fugu/migrate-from-pufferpanel.sh
ROLLBACK=/usr/share/fugu/rollback-to-pufferpanel.sh
URL=http://127.0.0.1:8080/api/config
PASS=0

step() { printf '\n\033[1m### %s\033[0m\n' "$*"; }
ok() {
	PASS=$((PASS + 1))
	printf '  ok: %s\n' "$*"
}
bad() {
	printf '  FAIL: %s\n' "$*" >&2
	for f in "$STATE"/*.log; do
		[ -f "$f" ] || continue
		echo "--- $f (tail)" >&2
		tail -n 20 "$f" >&2
	done
	exit 1
}
check() {
	local desc=$1
	shift
	if "$@"; then ok "$desc"; else bad "$desc"; fi
}
active() { systemctl is-active --quiet "$1"; }
inactive() { ! systemctl is-active --quiet "$1"; }
enabled() { systemctl is-enabled --quiet "$1"; }
disabled() { ! systemctl is-enabled --quiet "$1"; }
contains() { grep -q -- "$2" "$1"; }
not_contains() { ! grep -q -- "$2" "$1"; }
state_is() { grep -q "\"status\": \"$1\"" /etc/fugu/migrated-from-pufferpanel.json; }
owned_by() { [ "$(stat -c %U "$2")" = "$1" ]; }

http_ok() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsS -o /dev/null --max-time 5 "$1"
	else
		local rest=${1#*://}
		rest=${rest%%/*}
		timeout 5 bash -c "exec 3<>/dev/tcp/${rest%:*}/${rest##*:}" 2>/dev/null
	fi
}
wait_http() {
	for _ in $(seq 1 60); do
		http_ok "$URL" && return 0
		sleep 1
	done
	return 1
}
can_login() {
	command -v curl >/dev/null 2>&1 || return 0
	curl -fsS -o /dev/null --max-time 10 -H 'Content-Type: application/json' \
		-d '{"email":"admin@example.com","password":"Sup3rSecret!"}' http://127.0.0.1:8080/auth/login
}
# digest of the PufferPanel files that must never change (database excluded: sqlite may
# checkpoint its WAL when PufferPanel itself runs)
pp_digest() {
	find /etc/pufferpanel /var/lib/pufferpanel/servers -type f -print0 | sort -z | xargs -0 sha256sum
}

step "environment"
if ! command -v curl >/dev/null 2>&1; then
	if apt-get update -qq >/dev/null 2>&1 && apt-get install -y -qq curl >/dev/null 2>&1; then
		echo "installed curl: HTTP health checks and API login are tested"
	else
		echo "curl unavailable (offline?): health checks fall back to TCP connects, login check skipped"
	fi
fi
install -m 0755 "$SRC/scripts/test/fake-systemctl" /usr/local/bin/systemctl
mkdir -p /run/systemd/system "$STATE" /lib/systemd/system

step "install PufferPanel (upstream package scripts, same binary)"
install -m 0755 "$BIN" /usr/sbin/pufferpanel
mkdir -p /etc/pufferpanel
cp "$SRC/config.linux.json" /etc/pufferpanel/config.json
cp "$SRC/systemd/servicefiles/pufferpanel.service" /lib/systemd/system/
sh "$SRC/systemd/scripts/preinstall.sh"
sh "$SRC/systemd/scripts/postinstall.sh"
runuser -u pufferpanel -- /usr/sbin/pufferpanel --config /etc/pufferpanel/config.json \
	user add --name adminuser --email admin@example.com --password 'Sup3rSecret!' --admin
mkdir -p /var/lib/pufferpanel/servers/abc12345/world
echo '{"type":"minecraft-java","display":"Test server"}' >/var/lib/pufferpanel/servers/abc12345.json
echo 'motd=hello from pufferpanel' >/var/lib/pufferpanel/servers/abc12345/server.properties
head -c 300000 /dev/urandom >/var/lib/pufferpanel/servers/abc12345/world/level.dat
ln -s server.properties /var/lib/pufferpanel/servers/abc12345/props-link
chown -R pufferpanel:pufferpanel /var/lib/pufferpanel
systemctl enable pufferpanel
systemctl start pufferpanel
check "pufferpanel answers on $URL" wait_http
check "admin can log in to pufferpanel" can_login
pp_digest >/tmp/pp-before

step "install the fugu package files"
install -m 0755 "$BIN" /usr/sbin/fugu
mkdir -p /etc/fugu /usr/share/fugu
cp "$SRC/systemd/fugu/config.fugu.json" /etc/fugu/config.json
cp "$SRC/systemd/servicefiles/fugu.service" /lib/systemd/system/
install -m 0755 "$SRC/scripts/migrate-from-pufferpanel.sh" "$SRC/scripts/rollback-to-pufferpanel.sh" /usr/share/fugu/
sh "$SRC/packaging/scripts/preinstall.sh" install
sh "$SRC/packaging/scripts/postinstall.sh" configure | tee /tmp/postinstall.out
check "postinstall points at the migration script" contains /tmp/postinstall.out migrate-from-pufferpanel.sh
check "fugu user exists" getent passwd fugu
check "fugu data root has no skeleton files" test ! -e /var/lib/fugu/.profile

step "preflight refuses bad input"
if "$MIGRATE" --dry-run --from-config /nonexistent.json >/tmp/out 2>&1; then bad "missing config accepted"; fi
check "missing PufferPanel config is reported" contains /tmp/out "no PufferPanel installation found"
if "$MIGRATE" --bogus >/tmp/out 2>&1; then bad "unknown option accepted"; fi
check "unknown option is reported" contains /tmp/out "unknown option"

step "dry run"
fugu migrate --dry-run | tee /tmp/dry.out
check "dry run lists the steps" contains /tmp/dry.out "dry run, these steps would follow"
check "dry run shows the config rewrite" contains /tmp/dry.out "/var/lib/fugu"
check "pufferpanel still running" active pufferpanel
check "fugu not running" inactive fugu
check "no migration state written" test ! -e /etc/fugu/migrated-from-pufferpanel.json
check "no backup written" test -z "$(ls -A /var/backups/fugu)"

step "an unclean shutdown must not start a copy"
touch "$STATE/unclean-pufferpanel"
if fugu migrate --yes >/tmp/unclean.out 2>&1; then bad "unclean stop accepted"; fi
rm -f "$STATE/unclean-pufferpanel"
check "reports unclean stop" contains /tmp/unclean.out "did not shut down cleanly"
check "source restarted after failed stop" active pufferpanel
check "unclean stop left no copy" test ! -e /etc/fugu/migrated-from-pufferpanel.json
if fugu migrate --yes --to-config /tmp/other.json >/tmp/custom.out 2>&1; then bad "custom target accepted"; fi
check "custom layout requires copy-only" contains /tmp/custom.out "require --copy-only"
check "source still running" active pufferpanel

step "happy path"
fugu migrate --yes | tee /tmp/happy.out
check "fugu running" active fugu
check "fugu enabled" enabled fugu
check "pufferpanel stopped" inactive pufferpanel
check "pufferpanel disabled" disabled pufferpanel
check "migration state complete" state_is complete
check "fugu answers" wait_http
check "admin can log in to fugu (database migrated)" can_login
check "config rewritten to /var/lib/fugu" contains /etc/fugu/config.json '/var/lib/fugu/database.db'
check "config no longer points at pufferpanel" not_contains /etc/fugu/config.json '/var/lib/pufferpanel'
check "server data copied" contains /var/lib/fugu/servers/abc12345/server.properties "hello from pufferpanel"
check "symlink copied" test "$(readlink /var/lib/fugu/servers/abc12345/props-link)" = server.properties
check "server data owned by fugu" owned_by fugu /var/lib/fugu/servers/abc12345/server.properties
check "database owned by fugu" owned_by fugu /var/lib/fugu/database.db
check "logs folder exists" test -d /var/log/fugu
backup=$(sed -n 's/^    pre-migration backup: //p' /tmp/happy.out)
check "backup file reported and present" test -f "$backup"
check "backup verifies" fugu backup verify "$backup"
pp_digest >/tmp/pp-after
check "PufferPanel files untouched" cmp -s /tmp/pp-before /tmp/pp-after

step "re-running after success is a no-op"
"$MIGRATE" --yes | tee /tmp/again.out
check "reports nothing to do" contains /tmp/again.out "nothing to do"
check "fugu still running" active fugu

step "rollback script"
"$ROLLBACK" --dry-run >/tmp/rb-dry.out
check "rollback dry run changes nothing" active fugu
check "rollback dry run lists the backup" contains /tmp/rb-dry.out "backup create"

step "fugu rollback refuses an unclean Fugu shutdown and keeps Fugu"
touch "$STATE/unclean-fugu"
if fugu rollback --yes --no-backup >/tmp/rb-unclean.out 2>&1; then
	cat /tmp/rb-unclean.out
	bad "rollback continued although fugu did not stop cleanly"
fi
rm -f "$STATE/unclean-fugu"
cat /tmp/rb-unclean.out
check "unclean shutdown reported" contains /tmp/rb-unclean.out "did not shut down cleanly"
check "fugu running again" active fugu
check "fugu still enabled" enabled fugu
check "pufferpanel still stopped" inactive pufferpanel
check "migration still complete" state_is complete

step "fugu rollback switches back to Fugu when PufferPanel cannot start"
touch "$STATE/fail-start-pufferpanel"
if fugu rollback --yes >/tmp/rb-fail.out 2>&1; then
	cat /tmp/rb-fail.out
	bad "rollback reported success although pufferpanel could not start"
fi
rm -f "$STATE/fail-start-pufferpanel"
cat /tmp/rb-fail.out
check "switch back announced" contains /tmp/rb-fail.out "switching back to Fugu"
check "fugu running again" active fugu
check "fugu still enabled" enabled fugu
check "pufferpanel stopped" inactive pufferpanel
check "pufferpanel left disabled" disabled pufferpanel
check "migration still complete" state_is complete
check "fugu answers" wait_http

step "fugu rollback"
fugu rollback --yes | tee /tmp/rollback.out
rbackup=$(sed -n 's/^    Fugu backup: //p' /tmp/rollback.out)
check "Fugu backed up before the switch" test -f "$rbackup"
check "Fugu backup verifies" fugu backup verify "$rbackup"
check "pufferpanel running again" active pufferpanel
check "pufferpanel enabled again" enabled pufferpanel
check "fugu stopped" inactive fugu
check "fugu disabled" disabled fugu
check "migration marked rolled back" state_is rolled-back
check "pufferpanel answers" wait_http
check "admin can log in to pufferpanel" can_login

step "failed switch-over rolls back automatically"
echo 'new=after rollback' >/var/lib/pufferpanel/servers/abc12345/added-later.txt
chown pufferpanel:pufferpanel /var/lib/pufferpanel/servers/abc12345/added-later.txt
pp_digest >/tmp/pp-before
touch "$STATE/fail-start-fugu"
: >"$STATE/calls.log"
if "$MIGRATE" --yes >/tmp/fail.out 2>&1; then
	cat /tmp/fail.out
	bad "migration reported success although fugu could not start"
fi
cat /tmp/fail.out
rm -f "$STATE/fail-start-fugu"
check "rollback announced" contains /tmp/fail.out "rolling back to PufferPanel"
check "pufferpanel running" active pufferpanel
check "pufferpanel enabled" enabled pufferpanel
check "fugu stopped" inactive fugu
check "fugu disabled" disabled fugu
check "migration marked rolled back" state_is rolled-back
check "failed state of fugu cleared" contains "$STATE/calls.log" "systemctl reset-failed fugu"
check "pufferpanel answers" wait_http
pp_digest >/tmp/pp-after
check "PufferPanel files untouched" cmp -s /tmp/pp-before /tmp/pp-after

step "failed health check rolls back automatically"
# point the health check at a port nothing listens on
if fugu migrate --yes --health-url http://127.0.0.1:1/ --health-timeout 4 >/tmp/hc.out 2>&1; then
	cat /tmp/hc.out
	bad "migration reported success although the health check failed"
fi
check "health failure reported" contains /tmp/hc.out "did not become healthy"
check "pufferpanel running" active pufferpanel
check "fugu stopped" inactive fugu

step "keep PufferPanel running during the copy"
"$MIGRATE" --yes --keep-pufferpanel-running | tee /tmp/keep.out
check "data changed after the rollback was copied again" contains /var/lib/fugu/servers/abc12345/added-later.txt "after rollback"
check "fugu running" active fugu
check "pufferpanel stopped at switch-over" inactive pufferpanel
check "pufferpanel disabled" disabled pufferpanel
check "fugu answers" wait_http
check "safety backup of the replaced fugu data exists" test -n "$(ls /var/backups/fugu/fugu-safety-*.tar.gz 2>/dev/null)"

step "package pre-upgrade backup"
# the package preinst on upgrade (stops fugu, backs up with the installed binary)
sh "$SRC/packaging/scripts/preinstall.sh" upgrade 0.0.0
check "pre-upgrade backup written" test -n "$(ls /var/backups/fugu/pre-upgrade-*.tar.gz 2>/dev/null)"
for f in /var/backups/fugu/pre-upgrade-*.tar.gz; do
	check "pre-upgrade backup $f verifies" fugu backup verify "$f"
done

systemctl stop fugu || true
systemctl stop pufferpanel || true
printf '\nall %d checks passed\n' "$PASS"
