#!/usr/bin/env bash
# Moves a server between two real fugu nodes and back (docs/features/server-move.md). Runs inside a
# golang:1.27 container (needs curl and python3), started by scripts/test/run-server-move-e2e.sh.
#
#   /work/fugu       fugu binary under test
#   /work/movecheck  tools/movecheck
#
# The panel (with its local node) listens on 8080, the second node on 8090. movecheck drives the API and stops at
# each STATE line so this script can look at both nodes' data folders.

set -u

FUGU=/work/fugu
MOVE=/work/movecheck
COMPAT=/work/compatcheck
EMAIL=admin@example.com
PASS='MoveTest123!'
UEMAIL=user@example.com
UPASS='MoveUser123!'
SID=move0001
FAILED=0
W=$(mktemp -d)
P=$W/panel
N=$W/node

check() {
	if [ "$1" -ne 0 ]; then
		echo "!!! FAILED: $2"
		FAILED=1
	else
		echo "--- passed: $2"
	fi
}

start() {
	(cd "$1" && exec "$FUGU" --config "$1/config.json" run >>"$1/logs/run.log" 2>&1) &
	PID=$!
	for _ in $(seq 1 60); do
		curl -s -o /dev/null "http://127.0.0.1:$2/" && return 0
		sleep 0.5
	done
	echo "fugu on $2 did not start"
	tail -30 "$1/logs/run.log"
	return 1
}

# json <file> <python expression on d>
json() {
	python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print($2)" "$1"
}

mkdir -p "$P/data" "$P/logs" "$N/data" "$N/logs"
cat >"$P/config.json" <<EOF
{"logs":"$P/logs","panel":{"database":{"dialect":"sqlite3","url":"file:$P/database.db?cache=shared"}},
 "daemon":{"data":{"root":"$P/data"},"sftp":{"host":"0.0.0.0:5657"}},
 "web":{"host":"0.0.0.0:8080"},"security":{"disableUnshare":true}}
EOF
(cd "$P" && "$FUGU" --config "$P/config.json" db upgrade >"$P/logs/upgrade.log" 2>&1)
(cd "$P" && "$FUGU" --config "$P/config.json" user add --name admin --email "$EMAIL" --password "$PASS" --admin >/dev/null 2>&1)
start "$P" 8080 || exit 1
PANEL=$PID

"$COMPAT" http://127.0.0.1:8080 "$EMAIL" "$PASS" node-create "$W/deployment.json" >"$W/node-create.log" || { cat "$W/node-create.log"; exit 1; }
NODEID=$(sed -n 's/^NODEID=//p' "$W/node-create.log")
CID=$(json "$W/deployment.json" "d['clientId']")
SECRET=$(json "$W/deployment.json" "d['clientSecret']")
cat >"$N/config.json" <<EOF
{"logs":"$N/logs","panel":{"enable":false},
 "daemon":{"data":{"root":"$N/data"},"sftp":{"host":"0.0.0.0:5658"},
   "auth":{"url":"http://127.0.0.1:8080/oauth2/token","clientId":"$CID","clientSecret":"$SECRET"}},
 "token":{"public":"http://127.0.0.1:8080/auth/publickey"},
 "web":{"host":"0.0.0.0:8090"},"security":{"disableUnshare":true}}
EOF
start "$N" 8090 || exit 1
NODE=$PID

# parked <data dir>: the copy there is stopped for good (no autostart, no autorestart) and has no tasks
parked() {
	python3 - "$1/servers/$SID.json" "$1/servers/$SID.cron" <<'PY'
import json, os, sys
d = json.load(open(sys.argv[1]))
run = d.get("run", {})
assert not run.get("autostart") and not run.get("autorestart") and not run.get("autorecover"), run
if os.path.exists(sys.argv[2]):
    assert not json.load(open(sys.argv[2])).get("tasks"), "the parked copy still has tasks"
PY
}

coproc MC { "$MOVE" http://127.0.0.1:8080 "$EMAIL" "$PASS" "$NODEID" "$UEMAIL" "$UPASS" 2>&1; }
MCPID=$MC_PID
while IFS= read -r line <&"${MC[0]}"; do
	echo "$line"
	case "$line" in
	"STATE moved")
		parked "$P/data"; check $? "moved: the old copy on the panel's node is parked"
		[ -f "$N/data/servers/$SID/hello.txt" ]; check $? "moved: the files are on the second node"
		ls "$N/data/backups/$SID"/* >/dev/null 2>&1 || ls "$N"/data/backups/* >/dev/null 2>&1; check $? "moved: the backup is on the second node"
		! ls "$N/data/backups/$SID"/fugu-move-* >/dev/null 2>&1; check $? "moved: the transport archive is gone from the second node"
		echo >&"${MC[1]}" ;;
	"STATE rolled-back")
		parked "$N/data"; check $? "rolled back: the copy on the second node is parked"
		echo >&"${MC[1]}" ;;
	"STATE cleaned-up")
		[ ! -e "$P/data/servers/$SID.json" ] && [ ! -d "$P/data/servers/$SID" ]; check $? "cleaned up: the old copy on the panel's node is gone"
		[ -d "$N/data/servers/$SID" ]; check $? "cleaned up: the live copy on the second node stays"
		echo >&"${MC[1]}" ;;
	PASS) MCPASS=1 ;;
	esac
done
wait "$MCPID"
rc=$?
check $rc "movecheck"
[ "${MCPASS:-0}" = 1 ]; check $? "movecheck reached the end"

[ ! -e "$N/data/servers/$SID.json" ]; check $? "deleting the server removed it from the second node"

if [ $FAILED -ne 0 ]; then
	echo "--- panel log"; tail -n 60 "$P/logs/run.log"
	echo "--- node log"; tail -n 60 "$N/logs/run.log"
fi
kill "$NODE" "$PANEL" 2>/dev/null
wait 2>/dev/null

echo
if [ $FAILED -eq 0 ]; then
	echo "ALL PASSED"
else
	echo "SOME CHECKS FAILED"
	exit 1
fi
