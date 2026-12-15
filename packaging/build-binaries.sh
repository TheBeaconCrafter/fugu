#!/bin/sh
# Builds the fugu binaries the packages are made from. Runs inside a Debian based golang
# image (golang:<ver>-bookworm): building against bookworm's glibc keeps the binary
# runnable on Debian 12, Ubuntu 22.04+, RHEL/Rocky 9 and current Fedora. CGO is required
# (mattn/go-sqlite3), so the non-native architecture is cross compiled with Debian's gcc
# cross toolchains.
#
#   VERSION  package/binary version (required)
#   HASH     git commit embedded in the binary (default: unknown)
#   ARCHES   space separated GOARCH list (default: "amd64 arm64")
#   OUT      output folder, binaries land in $OUT/linux_<arch>/fugu (default: out/build)
#
# web/loader.go embeds client/frontend/dist, which has to be built beforehand.
set -eu

: "${VERSION:?VERSION is required}"
HASH=${HASH:-unknown}
ARCHES=${ARCHES:-amd64 arm64}
OUT=${OUT:-out/build}

[ -f client/frontend/dist/index.html ] || {
	echo "client/frontend/dist is missing, build the frontend first" >&2
	exit 1
}

native=$(go env GOARCH)
cross_pkgs=
for arch in $ARCHES; do
	[ "$arch" = "$native" ] && continue
	case "$arch" in
	amd64) cross_pkgs="$cross_pkgs gcc-x86-64-linux-gnu libc6-dev-amd64-cross" ;;
	arm64) cross_pkgs="$cross_pkgs gcc-aarch64-linux-gnu libc6-dev-arm64-cross" ;;
	*)
		echo "unsupported architecture: $arch" >&2
		exit 1
		;;
	esac
done
if [ -n "$cross_pkgs" ]; then
	echo "### installing cross compilers:$cross_pkgs"
	apt-get update -qq
	# shellcheck disable=SC2086
	DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends $cross_pkgs >/dev/null
fi

ldflags="-s -w -X 'github.com/pufferpanel/pufferpanel/v3.Hash=$HASH' -X 'github.com/pufferpanel/pufferpanel/v3.Version=$VERSION'"

for arch in $ARCHES; do
	cc=gcc
	if [ "$arch" != "$native" ]; then
		case "$arch" in
		amd64) cc=x86_64-linux-gnu-gcc ;;
		arm64) cc=aarch64-linux-gnu-gcc ;;
		esac
	fi
	echo "### building fugu $VERSION for linux/$arch (CC=$cc)"
	mkdir -p "$OUT/linux_$arch"
	CGO_ENABLED=1 GOOS=linux GOARCH=$arch CC=$cc \
		go build -buildvcs=false -trimpath -ldflags "$ldflags" -o "$OUT/linux_$arch/fugu" ./cmd
done
