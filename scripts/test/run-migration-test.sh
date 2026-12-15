#!/usr/bin/env bash
# Builds fugu for Debian bookworm and runs the migration script tests in a disposable
# debian:bookworm container. Also runs shellcheck on all scripts. Needs docker.
#
#   scripts/test/run-migration-test.sh            # shellcheck + container test
#   SKIP_SHELLCHECK=1 scripts/test/run-migration-test.sh
#
# web/loader.go embeds client/frontend/dist; build the frontend first (cd client && yarn
# build) or copy an existing dist folder there.

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

if [ ! -d "$repo/client/frontend/dist" ]; then
	echo "client/frontend/dist missing, build the frontend first" >&2
	exit 1
fi

if [ "${SKIP_SHELLCHECK:-0}" != 1 ]; then
	echo "### shellcheck"
	docker run --rm -v "$repo":/mnt:ro -w /mnt koalaman/shellcheck:stable -x \
		scripts/*.sh scripts/test/*.sh scripts/test/fake-systemctl packaging/*.sh packaging/scripts/*.sh
	echo "shellcheck clean"
fi

echo "### health check helper tests (debian:bookworm)"
docker run --rm -v "$repo":/src:ro debian:bookworm bash /src/scripts/test/health-check-test.sh

echo "### building fugu (golang:1.27-bookworm)"
docker run --rm -v "$repo":/src:ro -v "$work":/out \
	-v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
	-w /src golang:1.27-bookworm go build -buildvcs=false -o /out/fugu ./cmd

echo "### running migration tests (debian:bookworm)"
docker run --rm -v "$repo":/src:ro -v "$work":/work:ro debian:bookworm bash /src/scripts/test/in-container.sh
