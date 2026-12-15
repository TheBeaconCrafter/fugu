#!/usr/bin/env bash
# Mixes an upstream PufferPanel build and a Fugu build and checks they stay compatible. Runs inside a
# golang:1.27 container (needs curl and python3), started by scripts/test/run-upstream-compat.sh.
#
#   /work/upstream     upstream (or older fugu) binary
#   /work/fugu         fugu binary under test
#   /work/compatcheck  tools/compatcheck
#
# DB_DIALECT=postgresql (with a postgres reachable on 127.0.0.1:5432, user/password pp, databases db1/db2)
# runs the database scenarios against postgres instead of sqlite and skips the rest.

set -u

UPSTREAM=/work/upstream
FUGU=/work/fugu
CHECK=/work/compatcheck
DB_DIALECT=${DB_DIALECT:-sqlite3}
EMAIL=admin@example.com
PASS='CompatTest123!'
FAILED=0
W=$(mktemp -d)

step() { echo; echo "=== $*"; }
check() {
	if [ "$1" -ne 0 ]; then
		echo "!!! FAILED: $2"
		FAILED=1
	else
		echo "--- passed: $2"
	fi
}

# panelcfg <dir> <web port> <sftp port> <database name>
panelcfg() {
	mkdir -p "$1/data" "$1/logs"
	local db="\"dialect\":\"sqlite3\",\"url\":\"file:$1/database.db?cache=shared\""
	if [ "$DB_DIALECT" = postgresql ]; then
		db="\"dialect\":\"postgresql\",\"url\":\"host=127.0.0.1 user=pp password=pp dbname=$4 port=5432 sslmode=disable\""
	fi
	cat >"$1/config.json" <<EOF
{"logs":"$1/logs","panel":{"database":{$db}},
 "daemon":{"data":{"root":"$1/data"},"sftp":{"host":"0.0.0.0:$3"}},
 "web":{"host":"0.0.0.0:$2"},"security":{"disableUnshare":true}}
EOF
}

# nodecfg <dir> <web port> <sftp port> <client id> <client secret>
nodecfg() {
	mkdir -p "$1/data" "$1/logs"
	cat >"$1/config.json" <<EOF
{"logs":"$1/logs","panel":{"enable":false},
 "daemon":{"data":{"root":"$1/data"},"sftp":{"host":"0.0.0.0:$3"},
   "auth":{"url":"http://127.0.0.1:8080/oauth2/token","clientId":"$4","clientSecret":"$5"}},
 "token":{"public":"http://127.0.0.1:8080/auth/publickey"},
 "web":{"host":"0.0.0.0:$2"},"security":{"disableUnshare":true}}
EOF
}

# dbup <binary> <dir>: "db upgrade" exits 9 when there was nothing to do
dbup() {
	local log rc
	log="$2/logs/upgrade-$(basename "$1").log"
	(cd "$2" && "$1" --config "$2/config.json" db upgrade >"$log" 2>&1)
	rc=$?
	if [ $rc -ne 0 ] && [ $rc -ne 9 ]; then
		tail -20 "$log"
		return 1
	fi
}

adduser() {
	(cd "$2" && "$1" --config "$2/config.json" user add --name admin --email "$EMAIL" --password "$PASS" --admin >/dev/null 2>&1)
}

# start <binary> <dir> <port>: sets PID
start() {
	local log
	log="$2/logs/run-$(basename "$1").log"
	(cd "$2" && exec "$1" --config "$2/config.json" run >>"$log" 2>&1) &
	PID=$!
	for _ in $(seq 1 60); do
		curl -s -o /dev/null "http://127.0.0.1:$3/" && return 0
		sleep 0.5
	done
	echo "$1 did not start"
	tail -30 "$log"
	return 1
}

stop() {
	kill "$1" 2>/dev/null
	wait "$1" 2>/dev/null
	sleep 1
}

login() {
	start "$1" "$2" 8080 && "$CHECK" http://127.0.0.1:8080 "$EMAIL" "$PASS" login
	local rc=$?
	stop "$PID"
	return $rc
}

schema() {
	[ "$DB_DIALECT" = sqlite3 ] || return 0
	python3 - "$1" <<'EOF'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
for t, n, s in c.execute("select type, name, sql from sqlite_master where name not like 'sqlite_%' order by type, name"):
    print(t, n, s)
EOF
}

step "database created by upstream, upgraded by fugu, rolled back to upstream"
D=$W/upgrade
panelcfg "$D" 8080 5657 db1
dbup $UPSTREAM "$D"; check $? "upstream: db upgrade of a new database"
adduser $UPSTREAM "$D"; check $? "upstream: user add"
login $UPSTREAM "$D"; check $? "upstream: login"
schema "$D/database.db" >"$W/schema-upstream.txt"
dbup $FUGU "$D"; check $? "fugu: db upgrade of the upstream database"
login $FUGU "$D"; check $? "fugu: login on the upgraded database"
schema "$D/database.db" >"$W/schema-upgraded.txt"
dbup $UPSTREAM "$D"; check $? "rollback: upstream db upgrade of the fugu database"
login $UPSTREAM "$D"; check $? "rollback: upstream login on the fugu database"
schema "$D/database.db" >"$W/schema-rolledback.txt"
dbup $FUGU "$D"; check $? "fugu: db upgrade after the rollback"
login $FUGU "$D"; check $? "fugu: login after the rollback"

step "database created by fugu, used by upstream"
D=$W/fresh
panelcfg "$D" 8080 5657 db2
dbup $FUGU "$D"; check $? "fugu: db upgrade of a new database"
adduser $FUGU "$D"; check $? "fugu: user add"
login $FUGU "$D"; check $? "fugu: login"
dbup $UPSTREAM "$D"; check $? "upstream: db upgrade of the fugu database"
login $UPSTREAM "$D"; check $? "upstream: login on the fugu database"

if [ "$DB_DIALECT" = sqlite3 ]; then
	step "sqlite schema differences (only additions are expected)"
	echo "--- upstream vs upgraded by fugu"
	# ALTER TABLE ADD COLUMN makes sqlite insert the column into the stored CREATE TABLE text
	# (after the last column, before table constraints). A table counts as unchanged when
	# its upgraded text is the upstream text plus one inserted run of column definitions,
	# each nullable or with a default. Anything else is a break.
	if ! python3 - "$W/schema-upstream.txt" "$W/schema-upgraded.txt" <<'PY'
import re, sys
old = [l.rstrip("\n") for l in open(sys.argv[1])]
new = [l.rstrip("\n") for l in open(sys.argv[2])]
# before table constraints: " `c` def," each; at the end of the list: ", `c` def" each
col = re.compile(r" `[a-z0-9_]+` [^,`]*,")
tail = re.compile(r", `[a-z0-9_]+` [^,`]*")

def added_columns(before, after):
    p = 0
    while p < min(len(before), len(after)) and before[p] == after[p]:
        p += 1
    s = 0
    while s < min(len(before), len(after)) - p and before[-1 - s] == after[-1 - s]:
        s += 1
    if p + s != len(before):
        return None
    middle = after[p:len(after) - s]
    defs = col.findall(middle)
    if not defs or "".join(defs) != middle:
        defs = tail.findall(middle)
        if not defs or "".join(defs) != middle:
            return None
    if any("NOT NULL" in d and "DEFAULT" not in d for d in defs):
        return None
    return middle

bad = 0
for line in old:
    if line in new:
        continue
    head = line.partition(" CREATE ")[0]
    match = None
    if head.startswith("table "):
        for n in new:
            if n.startswith(head + " CREATE "):
                match = added_columns(line, n)
                break
    if match:
        print("  " + head + ": columns added:" + match.rstrip(","))
    else:
        print("< " + line)
        bad = 1
sys.exit(bad)
PY
	then
		check 1 "upgrade removed or changed schema objects"
	fi
	echo "--- upgraded by fugu vs rolled back to upstream"
	diff "$W/schema-upgraded.txt" "$W/schema-rolledback.txt" && echo "(identical)"

	for combo in "upstream upstream" "upstream fugu" "fugu upstream" "fugu fugu"; do
		read -r p n <<<"$combo"
		P=$([ "$p" = upstream ] && echo $UPSTREAM || echo $FUGU)
		N=$([ "$n" = upstream ] && echo $UPSTREAM || echo $FUGU)
		step "panel=$p node=$n"
		D=$W/node-$p-$n
		panelcfg "$D/panel" 8080 5657 ""
		dbup "$P" "$D/panel" && adduser "$P" "$D/panel"
		start "$P" "$D/panel" 8080
		PANEL=$PID
		"$CHECK" http://127.0.0.1:8080 "$EMAIL" "$PASS" node-create "$D/deployment.json" >"$D/node-create.log"
		check $? "panel=$p: create node"
		NODEID=$(sed -n 's/^NODEID=//p' "$D/node-create.log")
		CID=$(python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['clientId'])" "$D/deployment.json")
		SECRET=$(python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['clientSecret'])" "$D/deployment.json")
		nodecfg "$D/node" 8090 5658 "$CID" "$SECRET"
		start "$N" "$D/node" 8090
		NODE=$PID
		"$CHECK" http://127.0.0.1:8080 "$EMAIL" "$PASS" remote "$NODEID"
		rc=$?
		check $rc "panel=$p node=$n: server on remote node, files, websocket"
		if [ $rc -ne 0 ]; then
			echo "--- panel logs"; tail -n 20 "$D"/panel/logs/*
			echo "--- node logs"; tail -n 20 "$D"/node/logs/*
		fi
		stop "$NODE"
		stop "$PANEL"
	done

	step "environment variables"
	D=$W/env
	panelcfg "$D" 8080 5657 ""
	dbup $FUGU "$D"
	listens() {
		for _ in $(seq 1 40); do
			curl -s -o /dev/null "http://127.0.0.1:$1/" && return 0
			sleep 0.5
		done
		return 1
	}
	(cd "$D" && PUFFER_WEB_HOST=0.0.0.0:8181 exec $FUGU --config "$D/config.json" run >"$D/logs/env.log" 2>&1) &
	PID=$!
	listens 8181; check $? "PUFFER_WEB_HOST is honoured"
	stop $PID
	(cd "$D" && PUFFER_WEB_HOST=0.0.0.0:8181 FUGU_WEB_HOST=0.0.0.0:8282 exec $FUGU --config "$D/config.json" run >"$D/logs/env.log" 2>&1) &
	PID=$!
	listens 8282; check $? "FUGU_WEB_HOST wins over PUFFER_WEB_HOST"
	! curl -s -o /dev/null http://127.0.0.1:8181/; check $? "PUFFER_WEB_HOST is ignored when FUGU_WEB_HOST is set"
	stop $PID
	mkdir -p "$D/other" && cp "$D/config.json" "$D/other/config.json"
	(cd / && PUFFER_CONFIG=$D/other/config.json PUFFER_WEB_HOST=0.0.0.0:8383 exec $FUGU run >"$D/logs/env.log" 2>&1) &
	PID=$!
	listens 8383; check $? "PUFFER_CONFIG is honoured"
	stop $PID
fi

echo
if [ $FAILED -eq 0 ]; then
	echo "ALL PASSED"
else
	echo "SOME CHECKS FAILED"
	exit 1
fi
