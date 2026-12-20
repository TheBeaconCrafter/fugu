#!/usr/bin/env bash
# Builds fugu, tools/movecheck and tools/compatcheck, then moves a server between two real fugu processes in a
# disposable golang container (scripts/test/server-move-e2e.sh). Needs docker.
#
# web/loader.go embeds client/frontend/dist; build the frontend first (cd client && yarn build).

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

if [ ! -d "$repo/client/frontend/dist" ]; then
	echo "client/frontend/dist missing, build the frontend first" >&2
	exit 1
fi

echo "### building fugu, movecheck and compatcheck"
docker run --rm -v "$repo":/src:ro -v "$work":/work \
	-v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
	golang:1.27 sh -c '
		set -e
		cd /src
		go build -buildvcs=false -ldflags "-X github.com/pufferpanel/pufferpanel/v3.Version=fugu" -o /work/fugu ./cmd
		go build -buildvcs=false -o /work/movecheck ./tools/movecheck
		go build -buildvcs=false -o /work/compatcheck ./tools/compatcheck'

echo "### moving a server between two nodes"
docker run --rm -v "$repo":/src:ro -v "$work":/work:ro golang:1.27 bash /src/scripts/test/server-move-e2e.sh
