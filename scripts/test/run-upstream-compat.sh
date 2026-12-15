#!/usr/bin/env bash
# Builds an upstream PufferPanel ref and the current tree, then checks in a disposable golang container that
# they can be mixed: databases upgrade and roll back both ways, a panel of one manages a node of the other
# (HTTP, file manager, SFTP, console/status/stats websocket), and PUFFER_*/FUGU_* variables work. Needs docker.
#
#   scripts/test/run-upstream-compat.sh                       # against the fork point
#   UPSTREAM_REF=v3.0.0 scripts/test/run-upstream-compat.sh   # any ref known to git
#   WITH_POSTGRES=1 scripts/test/run-upstream-compat.sh       # also run the database checks on postgres
#
# web/loader.go embeds client/frontend/dist; build the frontend first (cd client && yarn build) or copy an
# existing dist folder there. The same dist is used for the upstream build.

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
ref=${UPSTREAM_REF:-296930ac}
work=$(mktemp -d)
pg=""
cleanup() {
	if [ -n "$pg" ]; then docker stop "$pg" >/dev/null 2>&1 || true; fi
	rm -rf -- "$work"
}
trap cleanup EXIT

if [ ! -d "$repo/client/frontend/dist" ]; then
	echo "client/frontend/dist missing, build the frontend first" >&2
	exit 1
fi

echo "### exporting $ref"
mkdir -p "$work/upstream-src" "$work/bin"
git -C "$repo" archive "$ref" | tar -x -C "$work/upstream-src"
cp -R "$repo/client/frontend/dist" "$work/upstream-src/client/frontend/"

echo "### building upstream ($ref), fugu and compatcheck"
docker run --rm -v "$repo":/src:ro -v "$work":/work \
	-v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
	golang:1.27 sh -c '
		set -e
		cd /work/upstream-src && go build -buildvcs=false -ldflags "-X github.com/pufferpanel/pufferpanel/v3.Version=upstream" -o /work/bin/upstream ./cmd
		cd /src && go build -buildvcs=false -ldflags "-X github.com/pufferpanel/pufferpanel/v3.Version=fugu" -o /work/bin/fugu ./cmd
		go build -buildvcs=false -o /work/bin/compatcheck ./tools/compatcheck'

echo "### running compatibility checks (sqlite)"
docker run --rm -v "$repo":/src:ro -v "$work/bin":/work:ro golang:1.27 bash /src/scripts/test/upstream-compat.sh

if [ "${WITH_POSTGRES:-0}" = 1 ]; then
	echo "### running database checks (postgres)"
	pg=$(docker run -d --rm -e POSTGRES_USER=pp -e POSTGRES_PASSWORD=pp -e POSTGRES_DB=db1 postgres:16-alpine)
	until docker exec "$pg" pg_isready -U pp -d db1 -h 127.0.0.1 >/dev/null 2>&1; do sleep 1; done
	docker exec "$pg" psql -U pp -d db1 -c "create database db2" >/dev/null
	docker run --rm --network "container:$pg" -e DB_DIALECT=postgresql \
		-v "$repo":/src:ro -v "$work/bin":/work:ro golang:1.27 bash /src/scripts/test/upstream-compat.sh
fi
