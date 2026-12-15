#!/usr/bin/env bash
# End-to-end test of scripts/install.sh against a local fake GitHub release server and a
# local signed apt/dnf repository, in debian, ubuntu, fedora and rocky containers.
#
#   1. builds fugu for the Docker host's architecture and packages it (nfpm, the same
#      steps as `make packages`) twice, as versions OLD_VERSION and NEW_VERSION
#   2. lays out a fake release server: releases/download/v<ver>/{packages,SHA256SUMS},
#      releases/latest/download (a symlink the tests move from OLD to NEW), a tampered
#      release v9.9.9 whose SHA256SUMS does not match its package, and a fake GitHub API
#      answer for `fugu version --check`
#   3. builds the package repository with packaging/repo/build-repo.sh (what CI runs) and
#      a throwaway GPG key: repo-old (OLD only) and repo-new (OLD + NEW)
#   4. serves all of it with python http.server on a private docker network and runs
#      scripts/tests/helpers/install-in-container.sh in each image
#
#   scripts/tests/install.sh                       # all images
#   IMAGES="debian:bookworm" scripts/tests/install.sh
#   SKIP_BUILD=1 scripts/tests/install.sh          # reuse out/build/linux_<arch>/fugu
#
# Needs docker. web/loader.go embeds client/frontend/dist; build the frontend first.
# Test containers run one after another to keep memory use low.

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo"
# create out/ as the calling user: a folder the root containers create first would be
# root-owned on Linux hosts, and the host side could not write its test folders into it
mkdir -p out

IMAGES=${IMAGES:-debian:bookworm ubuntu:24.04 fedora:latest rockylinux:9}
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
NFPM_IMAGE=${NFPM_IMAGE:-goreleaser/nfpm:v2.49.2}
REPO_TOOLS_IMAGE=${REPO_TOOLS_IMAGE:-debian:bookworm}
SERVER_IMAGE=${SERVER_IMAGE:-python:3-alpine}
OLD_VERSION=${OLD_VERSION:-1.0.0}
NEW_VERSION=${NEW_VERSION:-1.0.1}
ARCH=${ARCH:-$(docker version --format '{{.Server.Arch}}')}
work=out/test-install
net=fugu-install-test-$$
server=fugu-install-server-$$

case "$ARCH" in
amd64 | x86_64) ARCH=amd64 RPM_ARCH=x86_64 OTHER=arm64 OTHER_RPM=aarch64 ;;
arm64 | aarch64) ARCH=arm64 RPM_ARCH=aarch64 OTHER=amd64 OTHER_RPM=x86_64 ;;
*)
	echo "unsupported docker architecture: $ARCH" >&2
	exit 1
	;;
esac

cleanup() {
	docker rm -f "$server" >/dev/null 2>&1 || true
	docker network rm "$net" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# ---- 1. binary and packages --------------------------------------------------------

if [ "${SKIP_BUILD:-0}" != 1 ] || [ ! -x "out/build/linux_$ARCH/fugu" ]; then
	[ -f client/frontend/dist/index.html ] || {
		echo "client/frontend/dist missing, build the frontend first" >&2
		exit 1
	}
	echo "### building fugu $NEW_VERSION for linux/$ARCH ($GO_IMAGE)"
	docker run --rm -v "$repo":/src -v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
		-w /src -e VERSION="$NEW_VERSION" -e HASH=test -e ARCHES="$ARCH" \
		"$GO_IMAGE" sh packaging/build-binaries.sh
fi

rm -rf "$work"
mkdir -p "$work/pkgs" "$work/www/releases/download" "$work/www/releases/latest" "$work/www/api"

echo "### packaging fugu $OLD_VERSION and $NEW_VERSION ($NFPM_IMAGE)"
for v in "$OLD_VERSION" "$NEW_VERSION"; do
	for p in deb rpm; do
		docker run --rm -v "$repo":/src -w /src -e VERSION="$v" -e ARCH="$ARCH" "$NFPM_IMAGE" \
			pkg -f packaging/nfpm.yaml -p "$p" -t "$work/pkgs/" >/dev/null
	done
done
ls -l "$work/pkgs"

# ---- 2. fake release server --------------------------------------------------------

# release <version> <source version>: a release folder like the one CI publishes. The
# other architecture gets small placeholder files, so the script has to pick the right one.
release() {
	local v=$1 src=$2 dir="$work/www/releases/download/v$1"
	mkdir -p "$dir"
	cp "$work/pkgs/fugu_${src}-1_${ARCH}.deb" "$dir/fugu_${v}-1_${ARCH}.deb"
	cp "$work/pkgs/fugu-${src}-1.${RPM_ARCH}.rpm" "$dir/fugu-${v}-1.${RPM_ARCH}.rpm"
	echo "placeholder" >"$dir/fugu_${v}-1_${OTHER}.deb"
	echo "placeholder" >"$dir/fugu-${v}-1.${OTHER_RPM}.rpm"
	echo "placeholder" >"$dir/fugu_${v}_linux_${ARCH}"
	(cd "$dir" && sha256sum -- * >SHA256SUMS)
}
release "$OLD_VERSION" "$OLD_VERSION"
release "$NEW_VERSION" "$NEW_VERSION"
# v9.9.9: the package was swapped after SHA256SUMS was written
release 9.9.9 "$NEW_VERSION"
echo "tampered" >>"$work/www/releases/download/v9.9.9/fugu_9.9.9-1_${ARCH}.deb"
echo "tampered" >>"$work/www/releases/download/v9.9.9/fugu-9.9.9-1.${RPM_ARCH}.rpm"
ln -s "../download/v$OLD_VERSION" "$work/www/releases/latest/download"
cp scripts/install.sh "$work/www/install.sh"
cat >"$work/www/api/latest.json" <<'EOF'
{"tag_name": "v9.9.9", "html_url": "http://fugu-install-server/releases/v9.9.9", "name": "Fugu 9.9.9"}
EOF
echo "$OLD_VERSION-1" >"$work/www/VERSION_OLD"
echo "$NEW_VERSION-1" >"$work/www/VERSION_NEW"

# ---- 3. package repository ---------------------------------------------------------

echo "### building the package repository ($REPO_TOOLS_IMAGE, packaging/repo/build-repo.sh)"
docker run --rm -v "$repo":/src -w /src -e ARCH="$ARCH" -e RPM_ARCH="$RPM_ARCH" \
	-e OLD_VERSION="$OLD_VERSION" -e NEW_VERSION="$NEW_VERSION" \
	-e WORK="$work" -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
	"$REPO_TOOLS_IMAGE" bash -euo pipefail -c '
	export DEBIAN_FRONTEND=noninteractive
	apt-get update -qq
	apt-get install -y -qq --no-install-recommends apt-utils createrepo-c rpm gnupg >/dev/null
	export GNUPGHOME=$(mktemp -d)
	gpg --batch --quiet --passphrase "" --quick-generate-key "Fugu test repository <test@fugu.invalid>" rsa3072 sign never
	export GPG_KEY_ID=test@fugu.invalid REPO_URL=http://fugu-install-server:8000/repo
	pk=$WORK/pkgs
	packaging/repo/build-repo.sh "$WORK/www/repo-old" "$pk/fugu_${OLD_VERSION}-1_${ARCH}.deb" "$pk/fugu-${OLD_VERSION}-1.${RPM_ARCH}.rpm"
	# backdate the old site: both builds can finish within one second, and the test web
	# server only sends second-precision Last-Modified, so apt would answer "Hit" (not
	# modified) for the new index and never see the new version
	find "$WORK/www/repo-old" -exec touch -h -d "@$(($(date +%s) - 3600))" {} +
	# a second run on the same site adds the new version, like CI on the next tag
	cp -a "$WORK/www/repo-old" "$WORK/www/repo-new"
	packaging/repo/build-repo.sh "$WORK/www/repo-new" "$pk/fugu_${NEW_VERSION}-1_${ARCH}.deb" "$pk/fugu-${NEW_VERSION}-1.${RPM_ARCH}.rpm"

	echo "### repository checks"
	fail=0
	check() { if "$@"; then echo "  ok   $*"; else echo "  FAIL $*"; fail=1; fi; }
	check grep -q "Version: ${OLD_VERSION}-1" "$WORK/www/repo-new/apt/dists/stable/main/binary-${ARCH}/Packages"
	check grep -q "Version: ${NEW_VERSION}-1" "$WORK/www/repo-new/apt/dists/stable/main/binary-${ARCH}/Packages"
	check gpg --batch --quiet --verify "$WORK/www/repo-new/apt/dists/stable/InRelease"
	check gpg --batch --quiet --verify "$WORK/www/repo-new/rpm/repodata/repomd.xml.asc" "$WORK/www/repo-new/rpm/repodata/repomd.xml"
	rpm --import "$WORK/www/repo-new/fugu.asc"
	check rpm -K "$WORK/www/repo-new/rpm/packages/fugu-${NEW_VERSION}-1.${RPM_ARCH}.rpm"
	check grep -q "signed-by=/etc/apt/keyrings/fugu.asc" "$WORK/www/repo-new/fugu.list"
	# KEEP_VERSIONS prunes old versions
	cp -a "$WORK/www/repo-new" /tmp/prune
	KEEP_VERSIONS=1 packaging/repo/build-repo.sh /tmp/prune >/dev/null
	check test ! -e "/tmp/prune/apt/pool/main/f/fugu/fugu_${OLD_VERSION}-1_${ARCH}.deb"
	check test -e "/tmp/prune/apt/pool/main/f/fugu/fugu_${NEW_VERSION}-1_${ARCH}.deb"
	check test ! -e "/tmp/prune/rpm/packages/fugu-${OLD_VERSION}-1.${RPM_ARCH}.rpm"
	check test -e "/tmp/prune/rpm/packages/fugu-${NEW_VERSION}-1.${RPM_ARCH}.rpm"
	chown -R "$HOST_UID:$HOST_GID" "$WORK/www"
	exit $fail
'
ln -s repo-old "$work/www/repo"

# ---- 4. serve and test -------------------------------------------------------------

docker network create "$net" >/dev/null
docker run -d --rm --name "$server" --network "$net" --network-alias fugu-install-server \
	-v "$repo/$work/www":/www:ro "$SERVER_IMAGE" python -m http.server 8000 -d /www >/dev/null
for _ in $(seq 1 30); do
	docker run --rm --network "$net" "$SERVER_IMAGE" \
		python -c 'import urllib.request; urllib.request.urlopen("http://fugu-install-server:8000/install.sh")' \
		>/dev/null 2>&1 && break
	sleep 1
done

failed=()
for image in $IMAGES; do
	echo
	echo "################ $image ################"
	# reset the moving parts the previous image changed
	ln -sfn "../download/v$OLD_VERSION" "$work/www/releases/latest/download"
	ln -sfn repo-old "$work/www/repo"
	if ! docker run --rm --platform "linux/$ARCH" --network "$net" \
		-v "$repo":/src:ro -v "$repo/$work/www":/www \
		-e SERVER=http://fugu-install-server:8000 \
		"$image" bash /src/scripts/tests/helpers/install-in-container.sh; then
		failed+=("$image")
	fi
done

echo
if [ ${#failed[@]} -ne 0 ]; then
	echo "install script tests FAILED on: ${failed[*]}"
	exit 1
fi
echo "install script tests passed on: $IMAGES"
