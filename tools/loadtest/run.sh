#!/bin/sh
# Load test one or more panel builds, one after the other, on a fresh seeded sqlite database each.
#
# Usage (inside a Linux container, see README.md): run.sh <bin dir> <version>...
# For every version, <bin dir> must hold fugu-<version> (the panel) and seed-<version> (tools/loadtest/seed built
# from the same checkout), plus a loadgen binary (tools/loadtest/loadgen).
# DUR (default 10s) is the measuring time per endpoint, CONC (default 16) the number of concurrent clients.
set -u
BIN=$1
shift
DUR=${DUR:-10s}
CONC=${CONC:-16}
for v in "$@"; do
  D=/tmp/fugu-loadtest-$v
  rm -rf "$D"
  mkdir -p "$D/logs"
  cat > "$D/config.json" <<CFG
{"logs":"$D/logs","web":{"host":"127.0.0.1:8080"},
 "panel":{"database":{"dialect":"sqlite3","url":"file:$D/database.db"},"web":{"files":""},"registrationEnabled":false},
 "daemon":{"data":{"root":"$D"}},
 "security":{"disableUnshare":true}}
CFG
  if ! (cd "$D" && PUFFER_CONFIG="$D/config.json" "$BIN/seed-$v" -throwaway > "$D/logs/seed.log" 2>&1); then
    echo "seeding $v failed"
    tail -20 "$D/logs/seed.log"
    exit 1
  fi
  (cd "$D" && exec "$BIN/fugu-$v" --config "$D/config.json" run > "$D/logs/run.log" 2>&1) &
  PID=$!
  for _ in $(seq 1 100); do
    wget -q -O /dev/null http://127.0.0.1:8080/api/config 2>/dev/null && break
    sleep 0.2
  done
  "$BIN/loadgen" -pid "$PID" -label "$v" -c "$CONC" -d "$DUR"
  kill "$PID"
  wait "$PID" 2>/dev/null
done
