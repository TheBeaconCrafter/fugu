#!/usr/bin/env bash
# End-to-end test of the network spin-up: a real Fugu panel+daemon, a real Velocity proxy and a real
# Paper server downloaded from fill.papermc.io, all in one container.
#
#   test/e2e/network/run.sh
#   BLV_JAR=/path/to/beaconlabsvelocity-1.9.0.jar test/e2e/network/run.sh
#   make test-network-e2e
#
# 1. builds fugu and the test driver (driver/main.go) from the working tree in golang:1.27-bookworm
# 2. starts `fugu run` (panel + daemon, sqlite, network enabled) in eclipse-temurin:25-jdk, with java21 and java25
#    on the PATH so the javadl operation finds it instead of downloading a JDK
# 3. runs the driver in the same container: it creates a Velocity proxy (modern forwarding), spins up a
#    Paper backend through POST /api/network/servers, checks the forwarding config, the velocity.toml
#    entry and a status ping of the backend and through the proxy, restarts the backend with a bulk power
#    job and tears it down again
#
# Without BLV_JAR the proxy is restarted to pick up the new server (restartProxies "restart") and the
# proxy's ping passthrough proves that it reaches the backend. With BLV_JAR the BeaconLabsVelocity jar is
# installed on the proxy and the server is registered at runtime (`labsvelocity servers register`).
#
# Needs docker, internet access (fill.papermc.io, Maven for Velocity's libraries) and client/frontend/dist
# (set E2E_DIST to use another folder). Variables: VELOCITY_VERSION (4.4.1), PAPER_VERSION (1.21.4),
# BLV_JAR, E2E_KEEP=1 (keep the container and the work folder), E2E_MEMORY (container limit, 3g).

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../../.." && pwd)
E2E_DIST=${E2E_DIST:-$repo/client/frontend/dist}
E2E_MEMORY=${E2E_MEMORY:-3g}
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
JAVA_IMAGE=${JAVA_IMAGE:-eclipse-temurin:25-jdk}
VELOCITY_VERSION=${VELOCITY_VERSION:-4.4.1}
PAPER_VERSION=${PAPER_VERSION:-1.21.4}
BLV_JAR=${BLV_JAR:-}
work=$(mktemp -d "${TMPDIR:-/tmp}/fugu-network-e2e.XXXXXX")
container=fugu-network-e2e-$$
started=$(date +%s)

cleanup() {
	local status=$?
	if [ "$status" != 0 ] && docker inspect "$container" >/dev/null 2>&1; then
		echo "--- last panel log lines"
		docker logs --tail 80 "$container" 2>&1 || true
	fi
	if [ "${E2E_KEEP:-0}" = 1 ]; then
		echo "kept: $work $container"
		return
	fi
	docker rm -f "$container" >/dev/null 2>&1 || true
	# files written as root by the containers
	docker run --rm -v "$work":/w alpine:3.22 sh -c 'rm -rf /w/* /w/.[!.]*' >/dev/null 2>&1 || true
	rm -rf -- "$work"
}
trap cleanup EXIT

say() { printf '\n=== %s\n' "$*"; }

[ -f "$E2E_DIST/index.html" ] || {
	echo "$E2E_DIST/index.html missing: build the frontend first (make build-frontend) or set E2E_DIST" >&2
	exit 1
}
if [ -n "$BLV_JAR" ]; then
	[ -f "$BLV_JAR" ] || { echo "BLV_JAR $BLV_JAR not found" >&2; exit 1; }
	BLV_JAR=$(cd -- "$(dirname -- "$BLV_JAR")" && pwd)/$(basename -- "$BLV_JAR")
fi

say "building fugu and the driver ($GO_IMAGE)"
mkdir -p "$work/bin" "$work/data"
# the binary embeds client/frontend/dist: build from the working tree, which has it
docker run --rm -v "$repo":/src:ro -v "$work/bin":/out \
	-v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build -w /src "$GO_IMAGE" \
	sh -c 'go build -buildvcs=false -o /out/fugu ./cmd && go build -buildvcs=false -o /out/driver ./test/e2e/network/driver'

cat >"$work/config.json" <<'JSON'
{
  "logs": "/e2e/data/logs",
  "web": { "host": "0.0.0.0:8080" },
  "panel": {
    "database": { "dialect": "sqlite3", "url": "file:/e2e/data/database.db" },
    "settings": { "masterUrl": "http://127.0.0.1:8080" },
    "registrationEnabled": false,
    "network": { "enable": true }
  },
  "daemon": {
    "data": { "root": "/e2e/data" },
    "auth": { "url": "http://127.0.0.1:8080" }
  },
  "security": { "disableUnshare": true }
}
JSON

say "starting fugu in $JAVA_IMAGE"
mounts=(-v "$work":/e2e)
if [ -n "$BLV_JAR" ]; then
	mounts+=(-v "$BLV_JAR":/e2e-blv.jar:ro)
fi
docker run -d --name "$container" --memory "$E2E_MEMORY" "${mounts[@]}" -e FUGU_CONFIG=/e2e/config.json \
	"$JAVA_IMAGE" sh -c '
		set -e
		ln -sf "$JAVA_HOME/bin/java" /usr/local/bin/java21; ln -sf "$JAVA_HOME/bin/java" /usr/local/bin/java25
		mkdir -p /e2e/data/logs
		/e2e/bin/fugu run &
		# user add does not migrate the database: wait until the panel has migrated it and listens
		until bash -c "exec 3<>/dev/tcp/127.0.0.1/8080" 2>/dev/null; do sleep 1; done
		/e2e/bin/fugu user add --name admin --email admin@e2e.local --password e2e-password-1 --admin 2>&1 |
			grep "User added"
		echo "admin user added"
		wait' >/dev/null

say "running the driver (Velocity $VELOCITY_VERSION, Paper $PAPER_VERSION${BLV_JAR:+, BeaconLabsVelocity runtime registration})"
driver_args=(-velocity "$VELOCITY_VERSION" -paper "$PAPER_VERSION")
if [ -n "$BLV_JAR" ]; then
	driver_args+=(-blv-jar /e2e-blv.jar)
fi
docker exec "$container" /e2e/bin/driver "${driver_args[@]}"

say "network e2e passed in $(($(date +%s) - started))s"
