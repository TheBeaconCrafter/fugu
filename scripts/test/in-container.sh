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
wait_until_http() {
	for _ in $(seq 1 60); do
		http_ok "$1" && return 0
		sleep 0.5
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
check "package database upgrade prints no SQL" not_contains /tmp/postinstall.out "PRAGMA_index_list"
check "package database upgrade prints a summary" contains /tmp/postinstall.out "Database upgrade complete"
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
check "dry run shows the data size" contains /tmp/dry.out "data to copy:"
check "dry run shows the free and needed space" grep -qE "space needed: .* on /var/lib/fugu .* free" /tmp/dry.out
check "dry run shows the time estimate" contains /tmp/dry.out "estimated time:"
check "dry run states the estimate's assumption" contains /tmp/dry.out "an estimate, assuming"
check "dry run shows the downtime" contains /tmp/dry.out "Downtime: PufferPanel and all its game servers are offline while the data is copied"
check "dry run takes no backup by default" contains /tmp/dry.out "backup:         none"
check "dry run does not verify a backup" not_contains /tmp/dry.out "backup verify"
check "dry run says the fresh defaults are replaced without a backup" contains /tmp/dry.out "would be replaced (no backup needed)"
fugu migrate --dry-run --backup >/tmp/dry-backup.out
check "dry run --backup counts the backup" contains /tmp/dry-backup.out "copy + backup"
check "dry run --backup verifies the backup" contains /tmp/dry-backup.out "backup verify"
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
check "estimate shown before the copy" contains /tmp/happy.out "estimated time:"
check "downtime shown before the copy" contains /tmp/happy.out "Downtime: PufferPanel and all its game servers are offline while the data is copied"
check "copied directly" contains /tmp/happy.out "copying the data directly"
check "fresh defaults replaced" contains /tmp/happy.out "target only holds the defaults of a fresh Fugu package install"
check "fresh defaults not backed up" not_contains /tmp/happy.out "safety backup"
check "no backup written" test -z "$(ls /var/backups/fugu/*.tar.gz 2>/dev/null)"
check "nothing moved aside" test -z "$(ls -d /var/lib/fugu.replaced-* /etc/fugu/config.json.replaced-* 2>/dev/null)"
check "no backup reported" contains /tmp/happy.out "no backup was taken"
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
pp_digest >/tmp/pp-after
check "PufferPanel files untouched" cmp -s /tmp/pp-before /tmp/pp-after

step "re-running after success is a no-op"
"$MIGRATE" --yes | tee /tmp/again.out
check "reports nothing to do" contains /tmp/again.out "nothing to do"
check "fugu still running" active fugu

step "rollback script"
"$ROLLBACK" --dry-run >/tmp/rb-dry.out
check "rollback dry run changes nothing" active fugu
check "rollback dry run takes no backup by default" not_contains /tmp/rb-dry.out "backup create"
"$ROLLBACK" --dry-run --backup >/tmp/rb-dry2.out
check "rollback dry run --backup lists the backup" contains /tmp/rb-dry2.out "backup create"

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

step "fugu rollback (no backup by default)"
fugu rollback --yes | tee /tmp/rollback.out
check "no Fugu backup by default" test -z "$(ls /var/backups/fugu/fugu-before-rollback-*.tar.gz 2>/dev/null)"
check "no backup reported" not_contains /tmp/rollback.out "Fugu backup:"
check "Fugu's files kept" contains /var/lib/fugu/servers/abc12345/server.properties "hello from pufferpanel"
check "pufferpanel running again" active pufferpanel
check "pufferpanel enabled again" enabled pufferpanel
check "fugu stopped" inactive fugu
check "migration marked rolled back" state_is rolled-back
check "pufferpanel answers" wait_http

step "migrating again with --backup moves the old Fugu data aside"
echo 'fugu=only' >/var/lib/fugu/servers/abc12345/fugu-only.txt
"$MIGRATE" --yes --backup | tee /tmp/again-backup.out
backup=$(sed -n 's/^    pre-migration backup: //p' /tmp/again-backup.out)
check "backup file reported and present" test -f "$backup"
check "backup verifies" fugu backup verify "$backup"
check "the old Fugu data was not archived" test -z "$(ls /var/backups/fugu/fugu-safety-*.tar.gz 2>/dev/null)"
moved=$(find /var/lib -maxdepth 1 -name "fugu.replaced-*" | head -n 1)
check "old Fugu data moved aside" contains "$moved/servers/abc12345/fugu-only.txt" "fugu=only"
check "old Fugu config moved aside" test -n "$(ls /etc/fugu/config.json.replaced-* 2>/dev/null)"
check "where it went is reported" contains /tmp/again-backup.out "moved aside"
check "how to delete it is reported" contains /tmp/again-backup.out "rm -rf -- "
check "the final summary repeats it" contains /tmp/again-backup.out "the replaced Fugu data was moved aside, delete it"
check "new copy does not hold the old data" test ! -e /var/lib/fugu/servers/abc12345/fugu-only.txt
check "fugu running" active fugu
check "fugu answers" wait_http
check "admin can log in to fugu" can_login

step "fugu rollback --backup"
fugu rollback --yes --backup | tee /tmp/rollback.out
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
check "the Fugu data of the user's rollback was moved aside" contains /tmp/fail.out "moved /var/lib/fugu aside"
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
replaced_before=$(find /var/lib -maxdepth 1 -name 'fugu.replaced-*' | wc -l)
"$MIGRATE" --yes --keep-pufferpanel-running | tee /tmp/keep.out
replaced_after=$(find /var/lib -maxdepth 1 -name 'fugu.replaced-*' | wc -l)
check "data changed after the rollback was copied again" contains /var/lib/fugu/servers/abc12345/added-later.txt "after rollback"
check "fugu running" active fugu
check "pufferpanel stopped at switch-over" inactive pufferpanel
check "pufferpanel disabled" disabled pufferpanel
check "fugu answers" wait_http
check "the unused copy of the failed attempt was not archived" test -z "$(ls /var/backups/fugu/fugu-safety-*.tar.gz 2>/dev/null)"
check "the unused copy of the failed attempt was replaced, not kept" test "$replaced_after" -eq "$replaced_before"
check "replacing the unused copy reported" contains /tmp/keep.out "never put into service"
check "short downtime announced" contains /tmp/keep.out "Downtime: PufferPanel stays up during the copy"

step "package pre-upgrade backup"
# the package preinst on upgrade (stops fugu, backs up with the installed binary)
sh "$SRC/packaging/scripts/preinstall.sh" upgrade 0.0.0
check "pre-upgrade backup written" test -n "$(ls /var/backups/fugu/pre-upgrade-*.tar.gz 2>/dev/null)"
for f in /var/backups/fugu/pre-upgrade-*.tar.gz; do
	check "pre-upgrade backup $f verifies" fugu backup verify "$f"
done

step "daemon-only PufferPanel with a relative database, over a fresh Fugu package"
# like a node whose config has no panel section: "file:pufferpanel.db" next to the config
# (never created, the panel is off) and no /api/config, only /daemon
systemctl stop fugu || true
systemctl disable fugu || true
systemctl stop pufferpanel || true
rm -rf /var/lib/fugu /var/lib/fugu.replaced-* /etc/fugu
mkdir -p /etc/fugu
cp "$SRC/systemd/fugu/config.fugu.json" /etc/fugu/config.json
sh "$SRC/packaging/scripts/postinstall.sh" configure >/dev/null
check "fresh package database exists" test -f /var/lib/fugu/database.db
cat >/etc/pufferpanel/config.json <<'JSON'
{
  "logs": "/var/log/pufferpanel",
  "panel": {
    "enable": false,
    "database": {
      "dialect": "sqlite3",
      "url": "file:pufferpanel.db"
    }
  },
  "daemon": {
    "data": {
      "root": "/var/lib/pufferpanel"
    }
  },
  "web": {
    "host": "0.0.0.0:8080"
  }
}
JSON
chown pufferpanel:pufferpanel /etc/pufferpanel/config.json
systemctl enable pufferpanel
systemctl start pufferpanel
DAEMON_URL=http://127.0.0.1:8080/daemon
check "pufferpanel daemon answers on /daemon" wait_until_http "$DAEMON_URL"
if command -v curl >/dev/null 2>&1 && http_ok "$URL"; then bad "daemon-only node answers on /api/config"; fi
fugu migrate --yes | tee /tmp/daemon-only.out
check "package database counted as a fresh default" contains /tmp/daemon-only.out "target only holds the defaults of a fresh Fugu package install"
check "health check also accepts /daemon" contains /tmp/daemon-only.out "or /daemon on a node without the panel"
check "migration completed" contains /tmp/daemon-only.out "migration complete"
check "the answering /daemon URL is reported" contains /tmp/daemon-only.out "answering on $DAEMON_URL"
check "fugu running" active fugu
check "pufferpanel stopped" inactive pufferpanel
check "fugu daemon answers" wait_until_http "$DAEMON_URL"
check "server data copied" contains /var/lib/fugu/servers/abc12345/server.properties "hello from pufferpanel"
fugu rollback --yes | tee /tmp/daemon-only-rb.out
check "rollback completed on a daemon-only node" contains /tmp/daemon-only-rb.out "rollback complete: PufferPanel is running and answering on $DAEMON_URL"
check "pufferpanel running again" active pufferpanel
check "fugu stopped" inactive fugu

systemctl stop fugu || true
systemctl stop pufferpanel || true
printf '\nall %d checks passed\n' "$PASS"
