#!/usr/bin/env bash
# Builds the fugu .deb and .rpm from packaging/nfpm.yaml for the Docker host's
# architecture (twice, as an old and a new version) plus a small stand-in pufferpanel
# package, then runs scripts/tests/helpers/packages-in-container.sh in each distribution image:
# install next to pufferpanel, upgrade while running (config must survive), reinstall
# while stopped, remove (data must survive) and, on Debian, purge.
#
#   scripts/tests/packages.sh                    # all images
#   IMAGES="debian:bookworm" scripts/tests/packages.sh
#   SKIP_BUILD=1 scripts/tests/packages.sh       # reuse out/build/linux_<arch>/fugu
#
# Needs docker. web/loader.go embeds client/frontend/dist; build the frontend first.
# Containers run one after another to keep memory use low.

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo"
# create out/ as the calling user: a folder the root containers create first would be
# root-owned on Linux hosts, and the host side could not write its test folders into it
mkdir -p out

IMAGES=${IMAGES:-debian:bookworm ubuntu:24.04 fedora:latest rockylinux:9}
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
NFPM_IMAGE=${NFPM_IMAGE:-goreleaser/nfpm:v2.49.2}
OLD_VERSION=${OLD_VERSION:-1.0.0}
NEW_VERSION=${NEW_VERSION:-1.0.1}
ARCH=${ARCH:-$(docker version --format '{{.Server.Arch}}')}
work=out/test-packages

case "$ARCH" in
amd64 | x86_64) ARCH=amd64 ;;
arm64 | aarch64) ARCH=arm64 ;;
*)
	echo "unsupported docker architecture: $ARCH" >&2
	exit 1
	;;
esac

if [ "${SKIP_BUILD:-0}" != 1 ] || [ ! -x "out/build/linux_$ARCH/fugu" ]; then
	[ -f client/frontend/dist/index.html ] || {
		echo "client/frontend/dist missing, build the frontend first" >&2
		exit 1
	}
	echo "### building fugu for linux/$ARCH ($GO_IMAGE)"
	docker run --rm -v "$repo":/src -v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
		-w /src -e VERSION="$NEW_VERSION" -e HASH=test -e ARCHES="$ARCH" \
		"$GO_IMAGE" sh packaging/build-binaries.sh
fi

rm -rf "$work"
mkdir -p "$work/pp"

nfpm() {
	docker run --rm -v "$repo":/src -w /src "$@"
}

echo "### packaging fugu $OLD_VERSION and $NEW_VERSION ($NFPM_IMAGE)"
for v in "$OLD_VERSION" "$NEW_VERSION"; do
	for p in deb rpm; do
		mkdir -p "$work/$v"
		nfpm -e VERSION="$v" -e ARCH="$ARCH" "$NFPM_IMAGE" \
			pkg -f packaging/nfpm.yaml -p "$p" -t "$work/$v/" >/dev/null
	done
done
cp "$work/$OLD_VERSION"/*.deb "$work/fugu-old.deb"
cp "$work/$OLD_VERSION"/*.rpm "$work/fugu-old.rpm"
cp "$work/$NEW_VERSION"/*.deb "$work/fugu-new.deb"
cp "$work/$NEW_VERSION"/*.rpm "$work/fugu-new.rpm"
echo "$OLD_VERSION-1" >"$work/VERSION_OLD"
echo "$NEW_VERSION-1" >"$work/VERSION_NEW"

echo "### packaging a pufferpanel stand-in"
cat >"$work/pp/pufferpanel" <<'EOF'
#!/bin/sh
echo "pufferpanel stand-in"
EOF
cat >"$work/pp/pufferpanel.service" <<'EOF'
[Unit]
Description=pufferpanel stand-in

[Service]
ExecStart=/usr/sbin/pufferpanel

[Install]
WantedBy=multi-user.target
EOF
cp config.linux.json "$work/pp/config.json"
cat >"$work/pp/nfpm.yaml" <<EOF
name: pufferpanel
arch: $ARCH
version: 3.0.0
maintainer: test <test@localhost>
description: stand-in for the pufferpanel package
license: Apache-2.0
contents:
  - src: $work/pp/pufferpanel
    dst: /usr/sbin/pufferpanel
    file_info:
      mode: 0755
  - src: $work/pp/pufferpanel.service
    dst: /usr/lib/systemd/system/pufferpanel.service
  - src: $work/pp/config.json
    dst: /etc/pufferpanel/config.json
    type: config|noreplace
  - dst: /var/lib/pufferpanel
    type: dir
EOF
for p in deb rpm; do
	nfpm "$NFPM_IMAGE" pkg -f "$work/pp/nfpm.yaml" -p "$p" -t "$work/pufferpanel.$p" >/dev/null
done
ls -l "$work"

failed=()
for image in $IMAGES; do
	echo
	echo "################ $image ################"
	if ! docker run --rm --platform "linux/$ARCH" \
		-v "$repo":/src:ro -v "$repo/$work":/pkgs:ro \
		"$image" bash /src/scripts/tests/helpers/packages-in-container.sh; then
		failed+=("$image")
	fi
done

echo
if [ ${#failed[@]} -ne 0 ]; then
	echo "package tests FAILED on: ${failed[*]}"
	exit 1
fi
echo "package tests passed on: $IMAGES"
