#!/usr/bin/env bash
# End-to-end test of the PufferPanel -> Fugu migration. Runs as root inside a container
# that boots real systemd as PID 1 (see run.sh), with:
#   /debs/pufferpanel_*.deb  upstream PufferPanel, built from the upstream commit and
#                            packaged like upstream's .deb (same scripts, unit, layout)
#   /debs/fugu_*.deb         Fugu built from the working tree, packaged like CI does
#
# Flow: install PufferPanel the way its docs say (dpkg -i, `pufferpanel user add`,
# systemctl enable --now), seed it through its own API (users, OAuth2 client, a server
# with files), install Fugu, then:
#   1. kill `fugu migrate` mid-copy        -> automatic rollback, PufferPanel serves again
#   2. SIGHUP (SSH drop) mid-copy           -> automatic rollback, PufferPanel serves again
#   3. fugu.service fails to start          -> automatic rollback, PufferPanel serves again
#   then migrate for real                   -> Fugu serves the same users, passwords,
#                                              OAuth2 client, servers and files (checksums)
#   then fugu rollback                      -> PufferPanel serves its original data again
#                                              (no backup by default; --backup tested on
#                                              a rollback that has to switch back)
#   then migrate again with --backup         -> old Fugu data moved aside, not archived
#   then upgrade the fugu package in place, purge the pufferpanel package
#                                            -> Fugu keeps serving everything on its own
# No migration takes a backup unless --backup is passed.
# PufferPanel's own files are checksummed throughout and must never change.

set -euo pipefail

MIGRATE=/usr/share/fugu/migrate-from-pufferpanel.sh
ROLLBACK=/usr/share/fugu/rollback-to-pufferpanel.sh
BASE=http://127.0.0.1:8187
ADMIN_USER='admin'
ADMIN_EMAIL=admin@example.com
ADMIN_PASS='Upstream-Admin-Pass-1!'
PLAYER_USER=player
PLAYER_EMAIL=player@example.com
PLAYER_PASS='Upstream-Player-Pass-2!'
SID=e2e0a1b2
PP_ROOT=/var/lib/pufferpanel
FUGU_ROOT=/var/lib/fugu
T=/root/e2e
PASS=0
mkdir -p "$T"

step() { printf '\n### %s\n' "$*"; }
ok() {
	PASS=$((PASS + 1))
	printf '  ok %d: %s\n' "$PASS" "$*"
}
diagnose() {
	echo "--- systemctl status" >&2
	systemctl --no-pager status pufferpanel fugu 2>&1 | tail -n 30 >&2 || true
	echo "--- journal (pufferpanel, fugu)" >&2
	journalctl --no-pager -n 40 -u pufferpanel -u fugu >&2 || true
}
bad() {
	printf '  FAIL: %s\n' "$*" >&2
	diagnose
	exit 1
}
check() {
	local desc=$1
	shift
	if "$@"; then ok "$desc"; else bad "$desc"; fi
}
show() {
	sed 's/^/    | /' "$1"
}

active() { systemctl is-active --quiet "$1"; }
inactive() { ! systemctl is-active --quiet "$1"; }
enabled() { systemctl is-enabled --quiet "$1"; }
disabled() { ! systemctl is-enabled --quiet "$1"; }
contains() { grep -q -- "$2" "$1"; }
jqt() { jq -e "$@" >/dev/null; }
same_file() { cmp -s "$1" "$2" || { diff "$1" "$2" | head -n 20 >&2; return 1; }; }
state_is() { [ "$(jq -r .status /etc/fugu/migrated-from-pufferpanel.json)" = "$1" ]; }
main_exe_is() {
	local pid
	pid=$(systemctl show -p MainPID --value "$1")
	# /proc/PID/exe needs CAP_SYS_PTRACE for another user's process, cmdline does not
	[ "$pid" -gt 0 ] && [ "$(tr '\0' '\n' <"/proc/$pid/cmdline" | head -n 1)" = "$2" ]
}

wait_http() {
	for _ in $(seq 1 90); do
		curl -fsS -o /dev/null --max-time 3 "$BASE/api/config" 2>/dev/null && return 0
		sleep 1
	done
	return 1
}

# login EMAIL PASSWORD JAR: password login through the browser login API, keeps the
# session cookie in JAR
login() {
	rm -f "$3"
	curl -fsS -o "$T/login.json" -c "$3" -H 'Content-Type: application/json' \
		-d "$(jq -cn --arg e "$1" --arg p "$2" '{email: $e, password: $p}')" "$BASE/auth/login" &&
		jq -e '.scopes | length > 0' "$T/login.json" >/dev/null &&
		grep -q puffer_auth "$3"
}
login_rejected() {
	local code
	code=$(curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
		-d "$(jq -cn --arg e "$1" --arg p "$2" '{email: $e, password: $p}')" "$BASE/auth/login")
	[ "$code" -ge 400 ] && [ "$code" -lt 500 ]
}
# api JAR METHOD PATH [curl args...]
api() {
	local jar=$1 method=$2 path=$3
	shift 3
	curl -fsS -b "$jar" -X "$method" "$@" "$BASE$path"
}
# oauth_token CLIENT_ID SECRET: client_credentials grant, prints the access token
oauth_token() {
	curl -fsS --data-urlencode grant_type=client_credentials --data-urlencode "client_id=$1" \
		--data-urlencode "client_secret=$2" "$BASE/oauth2/token" | jq -er .access_token
}
bearer() {
	local token=$1 path=$2
	curl -fsS -H "Authorization: Bearer $token" "$BASE$path"
}

# snapshot_api OUT: everything a user sees through the API that must survive the migration
snapshot_api() {
	local out=$1 jar=$T/snap.jar
	login "$ADMIN_EMAIL" "$ADMIN_PASS" "$jar"
	{
		printf '{"self":'
		api "$jar" GET /api/self
		printf ',"users":'
		api "$jar" GET '/api/users?limit=100'
		printf ',"servers":'
		api "$jar" GET '/api/servers?limit=100'
		printf ',"server":'
		api "$jar" GET "/api/servers/$SID?perms"
		printf ',"definition":'
		api "$jar" GET "/api/servers/$SID/definition"
		printf ',"data":'
		api "$jar" GET "/api/servers/$SID/data"
		printf ',"serverUsers":'
		api "$jar" GET "/api/servers/$SID/user"
		printf ',"clients":'
		api "$jar" GET /api/self/oauth2
		printf ',"nodes":'
		api "$jar" GET /api/nodes
		printf ',"files":'
		api "$jar" GET "/api/servers/$SID/file/"
		printf ',"properties":'
		api "$jar" GET "/api/servers/$SID/file/config/server.properties" | jq -Rs .
		printf '}'
	} | jq -S 'del(.files[]?.modifyTime)' >"$out"
}
# api_subset BEFORE AFTER: every value of BEFORE is present unchanged in AFTER (Fugu may
# only add fields; arrays must match element by element)
api_subset() {
	local res
	res=$(jq -n --slurpfile a "$1" --slurpfile b "$2" '
		def sub(a; b):
			if (a | type) == "object" then
				(b | type) == "object" and all(a | keys[]; . as $k | (b | has($k)) and sub(a[$k]; b[$k]))
			elif (a | type) == "array" then
				(b | type) == "array" and (a | length) == (b | length) and
				all(range(0; a | length); . as $i | sub(a[$i]; b[$i]))
			else a == b end;
		sub($a[0]; $b[0])')
	[ "$res" = true ] || {
		diff <(jq -S . "$1") <(jq -S . "$2") | head -n 40 >&2
		return 1
	}
}

# tree_digest DIR: path, type, mode, size (or link target) of everything below DIR, then
# the sha256 of every file
tree_digest() {
	(
		cd "$1"
		find . -mindepth 1 -printf '%P\t%y\t%m\t%s\t%l\n' | LC_ALL=C sort
		find . -type f -print0 | LC_ALL=C sort -z | xargs -0 -r sha256sum
	)
}
# pp_digest: PufferPanel's files that no migration or rollback may change (the database is
# compared through the API instead: sqlite rewrites pages whenever PufferPanel runs)
pp_digest() {
	{
		sha256sum /etc/pufferpanel/config.json /usr/sbin/pufferpanel /lib/systemd/system/pufferpanel.service
		tree_digest "$PP_ROOT/servers"
	}
}
# db_rows DB: the rows that matter, as JSON, for comparing the sqlite files directly
db_rows() {
	sqlite3 -readonly -json "$1" "
		SELECT 'user' AS t, id, username, email, password AS secret, otp_active AS extra FROM users
		UNION ALL SELECT 'client', id, client_id, user_id, client_secret, server_id FROM clients
		UNION ALL SELECT 'server', 0, identifier, name, node_id, ip || ':' || port FROM servers
		UNION ALL SELECT 'perm', id, user_id, server_identifier, scopes, client_id FROM permissions
		ORDER BY 1, 2, 3" | jq -S .
}

dump_unit() {
	systemctl cat "$1" | sed 's/^/    | /'
}

# ------------------------------------------------------------------------------------
step "environment"
# shellcheck source=/dev/null
. /etc/os-release
echo "  $PRETTY_NAME, systemd $(systemctl --version | awk 'NR==1 { print $2 }'), $(uname -m)"
check "systemd is PID 1" test "$(cat /proc/1/comm)" = systemd
check "systemd runtime dir exists" test -d /run/systemd/system
ls -l /debs

# ------------------------------------------------------------------------------------
step "install upstream PufferPanel (dpkg -i, as from the upstream package repository)"
dpkg -i /debs/pufferpanel_*.deb 2>&1 | tee "$T/pp-install.out"
check "pufferpanel package installed" dpkg -s pufferpanel
pufferpanel version | tee "$T/pp-version.out"
check "the binary is upstream PufferPanel" contains "$T/pp-version.out" '^PufferPanel '
check "upstream config in /etc/pufferpanel" test -f /etc/pufferpanel/config.json
check "pufferpanel user created by the upstream preinst" getent passwd pufferpanel
check "data root owned by pufferpanel" test "$(stat -c %U "$PP_ROOT")" = pufferpanel
dump_unit pufferpanel.service

# exactly as the upstream install docs: sudo pufferpanel user add, systemctl enable --now
# this container has no user namespaces for the server sandbox (unshare), so turn it off
# the way an admin would, in the config; the migration has to carry the setting over
# (PufferPanel rewrites the file on start, with lower-case keys)
jq '.security.disableUnshare = true | .web.host = "127.0.0.1:8187"' /etc/pufferpanel/config.json >"$T/config.json"
cat "$T/config.json" >/etc/pufferpanel/config.json

pufferpanel user add --name "$ADMIN_USER" --email "$ADMIN_EMAIL" --password "$ADMIN_PASS" --admin
systemctl enable --now pufferpanel
check "pufferpanel.service is active" active pufferpanel
check "pufferpanel answers on $BASE" wait_http
check "pufferpanel runs the upstream binary" main_exe_is pufferpanel /usr/sbin/pufferpanel

# ------------------------------------------------------------------------------------
step "seed PufferPanel through its API"
JAR=$T/pp.jar
check "admin logs in with the password" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$JAR"
# a second user, created the way the panel's user admin page does it
api "$JAR" POST /api/users -H 'Content-Type: application/json' \
	-d "$(jq -cn --arg u "$PLAYER_USER" --arg e "$PLAYER_EMAIL" --arg p "$PLAYER_PASS" '{username: $u, email: $e, password: $p}')" >"$T/player.json"
PLAYER_ID=$(jq -er .id "$T/player.json")
api "$JAR" PUT "/api/users/$PLAYER_ID/perms" -H 'Content-Type: application/json' -d '{"scopes":["login","self.edit"]}' >/dev/null
check "player logs in with the password" login "$PLAYER_EMAIL" "$PLAYER_PASS" "$T/player.jar"
check "a wrong password is rejected" login_rejected "$ADMIN_EMAIL" 'not-the-password'

api "$JAR" POST /api/self/oauth2 -H 'Content-Type: application/json' \
	-d '{"name":"e2e-client","description":"created on PufferPanel"}' >"$T/client.json"
CLIENT_ID=$(jq -er .client_id "$T/client.json")
CLIENT_SECRET=$(jq -er .client_secret "$T/client.json")
TOKEN=$(oauth_token "$CLIENT_ID" "$CLIENT_SECRET")
check "OAuth2 client_credentials token works on PufferPanel" sh -c "curl -fsS -o /dev/null -H 'Authorization: Bearer $TOKEN' $BASE/api/self"

NODE_ID=$(api "$JAR" GET /api/nodes | jq -er '.[0].id')
jq -n --argjson node "$NODE_ID" --arg player "$PLAYER_USER" '{
	name: "E2E Survival", node: $node, users: [$player],
	type: "e2e-game", display: "E2E Game Server",
	data: {
		motd: {type: "string", value: "migrated with care", display: "MOTD", required: true, userEdit: true},
		maxplayers: {type: "integer", value: 12, display: "Max players", required: true},
		ip: {type: "string", value: "0.0.0.0", display: "IP"},
		port: {type: "integer", value: 25599, display: "Port"}
	},
	install: [{type: "writefile", target: "installed.txt", text: "installed by PufferPanel\n"}],
	uninstall: [],
	run: {
		command: "sh run.sh",
		pre: [{type: "writefile", target: "run.sh", text: "echo ${motd} > last-run.txt\nexec sleep 3600\n"}],
		stop: "stop", autostart: false, autorecover: false, autorestart: false
	},
	environment: {type: "standard"},
	supportedEnvironments: [{type: "standard"}],
	requirements: {os: "linux"}
}' >"$T/server-create.json"
api "$JAR" PUT "/api/servers/$SID" -H 'Content-Type: application/json' -d @"$T/server-create.json" >"$T/server-created.json"
check "server created through the API" test -f "$PP_ROOT/servers/$SID.json"
api "$JAR" POST "/api/servers/$SID/install" >/dev/null
for _ in $(seq 1 30); do [ -f "$PP_ROOT/servers/$SID/installed.txt" ] && break; sleep 1; done
check "install ran (writefile)" test -f "$PP_ROOT/servers/$SID/installed.txt"

# files written on disk like a game server writes them: a large world file (gives the
# mid-copy kill something to interrupt, together with 3000 small chunk files), odd names, an executable, a symlink, an empty dir
# (folders are made here too: upstream's panel proxy turns "?folder" into part of the path
# for the local node)
runuser -u pufferpanel -- sh -c "
	set -e
	cd '$PP_ROOT/servers/$SID'
	mkdir -p config world/chunks logs/empty
	head -c 96000000 /dev/urandom > world/level.dat
	head -c 12288000 /dev/urandom | split -b 4096 -a 4 - world/chunks/c.
	printf 'unicode and spaces\\n' > 'world/Spawn Chunk (ä).txt'
	printf '#!/bin/sh\\necho start\\n' > start.sh && chmod 0750 start.sh
	ln -s config/server.properties server.properties
"
# ... and files uploaded through the file API, as a user does in the panel
printf 'motd=hello from pufferpanel\nmax-players=12\n' >"$T/server.properties"
api "$JAR" PUT "/api/servers/$SID/file/config/server.properties" --data-binary @"$T/server.properties" >/dev/null
head -c 2000000 /dev/urandom >"$T/upload.bin"
api "$JAR" PUT "/api/servers/$SID/file/world/region.bin" --data-binary @"$T/upload.bin" >/dev/null
check "uploaded file landed on disk" cmp -s "$T/upload.bin" "$PP_ROOT/servers/$SID/world/region.bin"

pp_digest >"$T/pp-baseline.digest"
tree_digest "$PP_ROOT/servers" >"$T/pp-servers.digest"
snapshot_api "$T/api-pp.json"
db_rows "$PP_ROOT/database.db" >"$T/db-pp.json"
echo "  seeded: $(jq '.users.users | length' "$T/api-pp.json") users, $(jq '.servers.servers | length' "$T/api-pp.json") server(s), $(find "$PP_ROOT/servers" | wc -l) paths under servers/, $(du -sh "$PP_ROOT" | cut -f1) data"
# shellcheck disable=SC2016 # $s is a jq variable
check "API snapshot has the seeded server" jqt --arg s "$SID" '.server.server.id == $s' "$T/api-pp.json"
check "API snapshot has both users" jqt '.users.users | length == 2' "$T/api-pp.json"

# ------------------------------------------------------------------------------------
step "install the fugu package (dpkg -i)"
dpkg -i /debs/fugu_*.deb 2>&1 | tee "$T/fugu-install.out"
check "fugu package installed" dpkg -s fugu
check "postinst points at the migration script" contains "$T/fugu-install.out" migrate-from-pufferpanel.sh
check "the package's database upgrade prints no SQL" sh -c "! grep -q PRAGMA_index_list '$T/fugu-install.out'"
check "fugu.service is not started by the package" inactive fugu
check "pufferpanel keeps running" active pufferpanel
check "migration scripts installed" test -x "$MIGRATE" -a -x "$ROLLBACK"
dump_unit fugu.service

step "dry run changes nothing"
fugu migrate --dry-run >"$T/dry.out" 2>&1 || {
	show "$T/dry.out"
	bad "dry run failed"
}
show "$T/dry.out"
check "pufferpanel still running" active pufferpanel
check "no migration state written" test ! -e /etc/fugu/migrated-from-pufferpanel.json
check "dry run shows the data size" contains "$T/dry.out" "data to copy:"
check "dry run shows needed and free space" grep -qE "space needed: .* on /var/lib/fugu .* free" "$T/dry.out"
check "dry run shows the estimated time and its assumption" sh -c "grep -q 'estimated time:' '$T/dry.out' && grep -q 'an estimate, assuming' '$T/dry.out'"
check "dry run shows the downtime" contains "$T/dry.out" "Downtime: PufferPanel and all its game servers are offline"
check "dry run plans no backup" contains "$T/dry.out" "backup:         none"
check "no backup written by the dry run" test -z "$(ls /var/backups/fugu/*.tar.gz 2>/dev/null)"

# after every rollback: PufferPanel serves the original data, its files are untouched
assert_pufferpanel_back() {
	check "pufferpanel.service active" active pufferpanel
	check "pufferpanel.service enabled" enabled pufferpanel
	check "fugu.service inactive" inactive fugu
	check "fugu.service disabled" disabled fugu
	check "fugu.service not left in the failed state (system not degraded by it)" sh -c '! systemctl is-failed --quiet fugu'
	check "pufferpanel answers" wait_http
	check "the answering process is upstream PufferPanel" main_exe_is pufferpanel /usr/sbin/pufferpanel
	check "admin logs in to PufferPanel with the original password" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$T/back.jar"
	check "player logs in to PufferPanel with the original password" login "$PLAYER_EMAIL" "$PLAYER_PASS" "$T/back-player.jar"
	snapshot_api "$T/api-back.json"
	check "PufferPanel API shows the original users, server, definition and files" same_file "$T/api-pp.json" "$T/api-back.json"
	pp_digest >"$T/pp-now.digest"
	check "PufferPanel files unchanged (sha256 of config, binary, unit, every server file)" same_file "$T/pp-baseline.digest" "$T/pp-now.digest"
}

# ------------------------------------------------------------------------------------
# mid_copy_pid SCRIPT_PID: waits until `fugu migrate` is writing the server files into the
# target (the state file turns "in-progress" after the backup, then the server folder
# appears) and prints its pid; fails when the script ends first
mid_copy_pid() {
	local fpid
	for _ in $(seq 1 1200); do
		if [ -d "$FUGU_ROOT/servers/$SID" ] && [ -f /etc/fugu/migrated-from-pufferpanel.json ] &&
			state_is in-progress 2>/dev/null; then
			fpid=$(pgrep -f '^/usr/sbin/fugu migrate .*--service pufferpanel$' | head -n 1 || true)
			if [ -n "$fpid" ]; then
				echo "$fpid"
				return 0
			fi
		fi
		kill -0 "$1" 2>/dev/null || return 1
		sleep 0.05
	done
	return 1
}
check_partial_copy() {
	local copied total
	copied=$(find "$FUGU_ROOT/servers" -type f 2>/dev/null | wc -l)
	total=$(find "$PP_ROOT/servers" -type f | wc -l)
	check "it stopped in the middle of the copy ($copied of $total files written)" test "$copied" -gt 0 -a "$copied" -lt "$total"
}

step "forced failure 1: fugu migrate is killed (SIGKILL) in the middle of copying the data"
"$MIGRATE" --yes >"$T/kill.out" 2>&1 &
mpid=$!
killed=$(mid_copy_pid "$mpid") && kill -KILL "$killed" || killed=
rc=0
wait "$mpid" || rc=$?
show "$T/kill.out"
check "fugu migrate was killed mid-copy (pid ${killed:-none})" test -n "$killed"
check_partial_copy
check "migration script exited non-zero ($rc)" test "$rc" -ne 0
check "failure reported" contains "$T/kill.out" "fugu migrate failed"
check "automatic rollback announced" contains "$T/kill.out" "rolling back to PufferPanel"
check "copy left resumable (state in-progress)" state_is in-progress
assert_pufferpanel_back

# ------------------------------------------------------------------------------------
step "forced failure 2: the SSH session drops (SIGHUP to the whole process group) mid-copy"
# drop the partial copy of failure 1 (the resumed run clears it anyway) so mid_copy_pid
# only fires once this run writes server files again
rm -rf "$FUGU_ROOT/servers"
setsid "$MIGRATE" --yes >"$T/hup.out" 2>&1 &
mpid=$!
hupped=$(mid_copy_pid "$mpid") && kill -HUP -- "-$mpid" || hupped=
rc=0
wait "$mpid" || rc=$?
show "$T/hup.out"
check "hangup sent while fugu migrate was copying (pid ${hupped:-none})" test -n "$hupped"
check_partial_copy
check "migration script exited non-zero ($rc)" test "$rc" -ne 0
check "interruption reported" contains "$T/hup.out" "interrupted"
check "automatic rollback announced" contains "$T/hup.out" "rolling back to PufferPanel"
check "fugu migrate is gone" sh -c "! pgrep -f '^/usr/sbin/fugu migrate' >/dev/null"
assert_pufferpanel_back

# ------------------------------------------------------------------------------------
step "forced failure 3: fugu.service cannot start (systemd drop-in ExecStartPre=/bin/false)"
mkdir -p /etc/systemd/system/fugu.service.d
printf '[Service]\nExecStartPre=/bin/false\n' >/etc/systemd/system/fugu.service.d/e2e-fail.conf
systemctl daemon-reload
rc=0
fugu migrate --yes >"$T/startfail.out" 2>&1 || rc=$?
show "$T/startfail.out"
rm -rf /etc/systemd/system/fugu.service.d
systemctl daemon-reload
check "migration script exited non-zero ($rc)" test "$rc" -ne 0
check "resumed the interrupted copy" contains "$T/startfail.out" "resum"
check "start failure reported" contains "$T/startfail.out" "could not start fugu"
check "automatic rollback announced" contains "$T/startfail.out" "rolling back to PufferPanel"
check "migration marked rolled back" state_is rolled-back
assert_pufferpanel_back

# ------------------------------------------------------------------------------------
step "migration"
rc=0
fugu migrate --yes >"$T/migrate.out" 2>&1 || rc=$?
show "$T/migrate.out"
check "migration script succeeded" test "$rc" -eq 0
check "fugu.service active" active fugu
check "fugu.service enabled" enabled fugu
check "pufferpanel.service inactive" inactive pufferpanel
check "pufferpanel.service disabled" disabled pufferpanel
check "migration state complete" state_is complete
check "fugu answers on $BASE" wait_http
check "the answering process is fugu" main_exe_is fugu /usr/sbin/fugu
fugu version | tee "$T/fugu-version.out"
check "fugu binary reports Fugu" contains "$T/fugu-version.out" '^Fugu '

check "space and time estimate shown before the copy" sh -c "grep -q 'estimated time:' '$T/migrate.out' && grep -q 'free space:     enough' '$T/migrate.out'"
check "copied directly, no backup" contains "$T/migrate.out" "copying the data directly, no backup"
check "no backup archive written" test -z "$(ls /var/backups/fugu/*.tar.gz 2>/dev/null)"
check "the unused copy of the failed attempt was replaced, not backed up or kept" sh -c "grep -q 'never put into service' '$T/migrate.out' && ! grep -q 'safety backup' '$T/migrate.out' && ! ls -d $FUGU_ROOT.replaced-* /etc/fugu/config.json.replaced-* 2>/dev/null"
check "config rewritten to the Fugu layout" contains /etc/fugu/config.json '/var/lib/fugu/database.db'
check "config no longer mentions /var/lib/pufferpanel" sh -c '! grep -q /var/lib/pufferpanel /etc/fugu/config.json'
check "custom listening address and port preserved" jqt '.web.host == "127.0.0.1:8187"' /etc/fugu/config.json
check "other settings carried over (security.disableUnshare)" jqt '.security | (.disableUnshare // .disableunshare) == true' /etc/fugu/config.json

check "admin logs in to Fugu with the PufferPanel password" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$T/fugu.jar"
check "player logs in to Fugu with the PufferPanel password" login "$PLAYER_EMAIL" "$PLAYER_PASS" "$T/fugu-player.jar"
check "a wrong password is still rejected" login_rejected "$ADMIN_EMAIL" 'not-the-password'
TOKEN=$(oauth_token "$CLIENT_ID" "$CLIENT_SECRET") || bad "OAuth2 client created on PufferPanel gets no token from Fugu"
check "OAuth2 client created on PufferPanel gets a token from Fugu" test -n "$TOKEN"
check "the token works on the Fugu API" sh -c "curl -fsS -H 'Authorization: Bearer $TOKEN' $BASE/api/servers | jq -e '.servers[0].id == \"$SID\"' >/dev/null"
check "player still sees the server" sh -c "curl -fsS -b '$T/fugu-player.jar' $BASE/api/servers | jq -e '.servers | map(.id) == [\"$SID\"]' >/dev/null"

snapshot_api "$T/api-fugu.json"
check "Fugu API returns everything PufferPanel returned (users, server, definition, variables, permissions, client, files)" api_subset "$T/api-pp.json" "$T/api-fugu.json"
db_rows "$FUGU_ROOT/database.db" >"$T/db-fugu.json"
check "database rows identical (users, password hashes, OAuth2 clients, servers, permissions)" same_file "$T/db-pp.json" "$T/db-fugu.json"
tree_digest "$FUGU_ROOT/servers" >"$T/fugu-servers.digest"
check "server definitions and files identical (path, mode, size, sha256, symlinks)" same_file "$T/pp-servers.digest" "$T/fugu-servers.digest"
check "server files owned by fugu" test "$(find "$FUGU_ROOT/servers" ! -user fugu | wc -l)" -eq 0
api "$T/fugu.jar" GET "/api/servers/$SID/file/world/region.bin" -o "$T/download.bin"
check "file downloaded from Fugu equals the one uploaded to PufferPanel" cmp -s "$T/upload.bin" "$T/download.bin"
pp_digest >"$T/pp-now.digest"
check "PufferPanel files untouched by the migration" same_file "$T/pp-baseline.digest" "$T/pp-now.digest"

api "$T/fugu.jar" POST "/api/servers/$SID/start" >/dev/null
for _ in $(seq 1 30); do [ -f "$FUGU_ROOT/servers/$SID/last-run.txt" ] && break; sleep 1; done
check "the migrated server starts under Fugu with its variables" contains "$FUGU_ROOT/servers/$SID/last-run.txt" "migrated with care"
check "the server process runs as the fugu user" sh -c "ps -o user= -C sleep | grep -qx fugu"

fugu migrate --yes >"$T/again.out" 2>&1
check "running the migration again is a no-op" contains "$T/again.out" "nothing to do"

# a change made in Fugu after the switch, must not show up in PufferPanel after rollback
api "$T/fugu.jar" PUT "/api/servers/$SID/file/made-in-fugu.txt" --data-binary 'fugu only' >/dev/null
check "change made in Fugu" test -f "$FUGU_ROOT/servers/$SID/made-in-fugu.txt"

# ------------------------------------------------------------------------------------
step "fugu rollback switches back to Fugu when PufferPanel cannot start"
mkdir -p /etc/systemd/system/pufferpanel.service.d
printf '[Service]\nExecStartPre=/bin/false\n' >/etc/systemd/system/pufferpanel.service.d/fail.conf
systemctl daemon-reload
rc=0
fugu rollback --yes --backup --health-timeout 10 >"$T/rollback-fail.out" 2>&1 || rc=$?
show "$T/rollback-fail.out"
rm -rf /etc/systemd/system/pufferpanel.service.d
systemctl daemon-reload
systemctl reset-failed pufferpanel 2>/dev/null || true
check "failed rollback reported as failure" test "$rc" -ne 0
check "switch back to Fugu announced" contains "$T/rollback-fail.out" "switching back to Fugu"
check "fugu.service active again" active fugu
check "fugu.service still enabled" enabled fugu
check "pufferpanel.service inactive" inactive pufferpanel
check "fugu answers again" wait_http
check "migration still marked complete" state_is complete
rbackup=$(sed -n 's/^==> backing up Fugu to //p' "$T/rollback-fail.out")
check "--backup: Fugu was backed up before the switch" test -f "$rbackup"
check "--backup: the Fugu backup verifies" fugu backup verify "$rbackup"
check "--backup: the Fugu backup holds the change made in Fugu" sh -c "tar -tzf '$rbackup' | grep -q made-in-fugu.txt"

# ------------------------------------------------------------------------------------
step "rollback to PufferPanel (fugu rollback)"
rc=0
fugu rollback --yes >"$T/rollback.out" 2>&1 || rc=$?
show "$T/rollback.out"
check "fugu rollback succeeded" test "$rc" -eq 0
check "no backup of Fugu by default" sh -c "! grep -q 'backing up Fugu' '$T/rollback.out'"
check "only the --backup archive exists" test "$(find /var/backups/fugu -name 'fugu-before-rollback-*.tar.gz' | wc -l)" -eq 1
check "migration marked rolled back" state_is rolled-back
check "the Fugu server process was stopped with fugu" sh -c '! pgrep -u fugu >/dev/null'
assert_pufferpanel_back
check "Fugu's data is kept" test -f "$FUGU_ROOT/servers/$SID/made-in-fugu.txt"
check "the Fugu-only change is not in PufferPanel" test ! -e "$PP_ROOT/servers/$SID/made-in-fugu.txt"

# ------------------------------------------------------------------------------------
step "migrate again after the rollback, with --backup"
rc=0
"$MIGRATE" --yes --backup >"$T/migrate2.out" 2>&1 || rc=$?
show "$T/migrate2.out"
check "migration script succeeded" test "$rc" -eq 0
check "fugu.service active" active fugu
check "pufferpanel.service inactive" inactive pufferpanel
check "admin logs in to Fugu" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$T/fugu2.jar"
tree_digest "$FUGU_ROOT/servers" >"$T/fugu-servers.digest"
check "Fugu holds the current PufferPanel data again" same_file "$T/pp-servers.digest" "$T/fugu-servers.digest"
backup=$(sed -n 's/^    pre-migration backup: //p' "$T/migrate2.out")
check "--backup: pre-migration backup reported and present" test -f "$backup"
check "--backup: pre-migration backup verifies" fugu backup verify "$backup"
check "the replaced Fugu data was not archived" test -z "$(ls /var/backups/fugu/fugu-safety-*.tar.gz 2>/dev/null)"
moved=$(sed -n "s|^  $FUGU_ROOT -> ||p" "$T/migrate2.out")
check "the replaced Fugu data was moved aside ($moved)" test -d "$moved"
check "the moved-aside data holds the change made in Fugu" test -f "$moved/servers/$SID/made-in-fugu.txt"
check "how to delete it is shown" contains "$T/migrate2.out" "rm -rf -- .*$moved"
check "the new copy does not hold the Fugu-only change" test ! -e "$FUGU_ROOT/servers/$SID/made-in-fugu.txt"

# ------------------------------------------------------------------------------------
step "upgrade the fugu package in place while it runs (dpkg -i again)"
dpkg -i /debs/fugu_*.deb >"$T/fugu-upgrade.out" 2>&1 || {
	show "$T/fugu-upgrade.out"
	bad "fugu package upgrade failed"
}
check "pre-upgrade backup written" sh -c 'ls /var/backups/fugu/pre-upgrade-*.tar.gz >/dev/null 2>&1'
# shellcheck disable=SC2012 # fixed file names, newest first
check "pre-upgrade backup verifies" fugu backup verify "$(ls -t /var/backups/fugu/pre-upgrade-*.tar.gz | head -n 1)"
check "fugu.service running again after the upgrade" active fugu
check "fugu answers after the upgrade" wait_http
check "admin logs in after the upgrade" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$T/fugu3.jar"
check "config survived the upgrade (conffile kept)" contains /etc/fugu/config.json '/var/lib/fugu/database.db'

# ------------------------------------------------------------------------------------
step "remove PufferPanel for good (dpkg --purge pufferpanel)"
dpkg --purge pufferpanel >"$T/purge.out" 2>&1 || {
	show "$T/purge.out"
	bad "purging pufferpanel failed"
}
check "PufferPanel's data is gone" test ! -e "$PP_ROOT"
check "pufferpanel user is gone" sh -c '! getent passwd pufferpanel >/dev/null'
check "fugu.service still active" active fugu
check "fugu still answers" wait_http
check "admin still logs in to Fugu" login "$ADMIN_EMAIL" "$ADMIN_PASS" "$T/fugu4.jar"
check "player still logs in to Fugu" login "$PLAYER_EMAIL" "$PLAYER_PASS" "$T/fugu4-player.jar"
TOKEN=$(oauth_token "$CLIENT_ID" "$CLIENT_SECRET") || bad "OAuth2 client stopped working"
check "OAuth2 client still works" test -n "$TOKEN"
tree_digest "$FUGU_ROOT/servers" >"$T/fugu-servers.digest"
check "server files intact without PufferPanel (sha256)" same_file "$T/pp-servers.digest" "$T/fugu-servers.digest"
systemctl restart fugu
check "fugu restarts without PufferPanel installed" wait_http
snapshot_api "$T/api-final.json"
check "Fugu API still returns everything PufferPanel returned" api_subset "$T/api-pp.json" "$T/api-final.json"
fugu rollback --yes --no-backup >"$T/rollback2.out" 2>&1 && bad "rollback claimed success without PufferPanel installed"
check "rollback refuses cleanly once PufferPanel is removed" contains "$T/rollback2.out" "nothing to roll back to"
check "fugu untouched by the refused rollback" active fugu

systemctl stop fugu
printf '\nall %d checks passed (%s)\n' "$PASS" "$PRETTY_NAME"
