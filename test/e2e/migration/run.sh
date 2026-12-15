#!/usr/bin/env bash
# End-to-end test of the Debian/Ubuntu migration path, PufferPanel -> Fugu -> PufferPanel.
#
#   test/e2e/migration/run.sh                 # debian:bookworm and ubuntu:24.04
#   E2E_DISTROS=debian:bookworm test/e2e/migration/run.sh
#   make test-migration
#
# 1. builds the real upstream PufferPanel binary from UPSTREAM_REF (default 296930ac, the
#    last upstream commit this fork is based on; `git archive`, no extra worktree) and Fugu
#    from the working tree, both in golang:1.27-bookworm (cgo sqlite, glibc of bookworm)
# 2. packages upstream as .deb like upstream's build.yml did (build-deb.sh reproduces the
#    build-deb action) and Fugu with the real nfpm definition (packaging/nfpm.yaml)
# 3. per distribution: boots a container with real systemd as PID 1 and runs e2e.sh
#
# systemd runs without --privileged: it needs a writable cgroup2 tree, given with
# --cgroupns=host and a rw bind of /sys/fs/cgroup (systemd then manages only its own
# /docker/<id> subtree). Never combine that bind with --cgroupns=private: systemd would
# then treat the host's cgroup root as its own.
#
# Needs docker and client/frontend/dist (both binaries embed it; set E2E_DIST to use
# another folder). Variables: UPSTREAM_REF, E2E_DISTROS, E2E_DIST, E2E_KEEP=1 (keep the
# work folder and the containers for debugging), E2E_MEMORY (container limit, 1g).

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../../.." && pwd)
here=$repo/test/e2e/migration
UPSTREAM_REF=${UPSTREAM_REF:-296930ac}
E2E_DISTROS=${E2E_DISTROS:-debian:bookworm ubuntu:24.04}
E2E_DIST=${E2E_DIST:-$repo/client/frontend/dist}
E2E_MEMORY=${E2E_MEMORY:-1g}
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
NFPM_IMAGE=${NFPM_IMAGE:-goreleaser/nfpm:v2.49.2}
work=$(mktemp -d "${TMPDIR:-/tmp}/fugu-e2e.XXXXXX")
containers=()

cleanup() {
	local c
	if [ "${E2E_KEEP:-0}" = 1 ]; then
		echo "kept: $work ${containers[*]:-}"
		return
	fi
	for c in "${containers[@]:-}"; do
		[ -n "$c" ] || continue
		docker stop -t 20 "$c" >/dev/null 2>&1 || true
		docker rm -f "$c" >/dev/null 2>&1 || true
	done
	# files written as root by the build containers
	docker run --rm -v "$work":/w alpine:3.22 sh -c 'rm -rf /w/* /w/.[!.]*' >/dev/null 2>&1 || true
	rm -rf -- "$work"
}
trap cleanup EXIT

say() { printf '\n=== %s\n' "$*"; }

[ -f "$E2E_DIST/index.html" ] || {
	echo "$E2E_DIST/index.html missing: build the frontend first (make build-frontend) or set E2E_DIST" >&2
	exit 1
}
upstream_sha=$(git -C "$repo" rev-parse --verify "$UPSTREAM_REF^{commit}")
fugu_sha=$(git -C "$repo" rev-parse HEAD)
dirty=$(git -C "$repo" status --porcelain --untracked-files=no | head -c1)
case "$(docker info --format '{{.Architecture}}')" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) echo "unsupported docker architecture" >&2; exit 1 ;;
esac

say "sources: upstream PufferPanel ${upstream_sha:0:12}, Fugu ${fugu_sha:0:12}${dirty:+ (+ uncommitted changes)}, $arch"
mkdir -p "$work/upstream" "$work/bin" "$work/debs"
git -C "$repo" archive "$upstream_sha" | tar -x -C "$work/upstream"
mkdir -p "$work/upstream/client/frontend"
cp -R "$E2E_DIST" "$work/upstream/client/frontend/dist"
# the embed package file lives in public/ upstream and is copied into dist by vite
cp "$work/upstream/client/frontend/public/webfiles.go" "$work/upstream/client/frontend/dist/webfiles.go"

go_build() { # SRC OUT VERSION HASH
	docker run --rm -v "$1":/src:ro -v "$work/bin":/out \
		-v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build -w /src "$GO_IMAGE" \
		go build -buildvcs=false -o "/out/$2" \
		-ldflags "-X 'github.com/pufferpanel/pufferpanel/v3.Hash=$4' -X 'github.com/pufferpanel/pufferpanel/v3.Version=$3'" \
		github.com/pufferpanel/pufferpanel/v3/cmd
}
say "building upstream PufferPanel ($GO_IMAGE)"
go_build "$work/upstream" pufferpanel 3.0.0-e2e "$upstream_sha"
say "building Fugu ($GO_IMAGE)"
go_build "$repo" fugu 0.0.0-e2e "$fugu_sha"

say "packaging pufferpanel_3.0.0-e2e (upstream layout) and fugu 0.0.0-e2e (packaging/nfpm.yaml) .deb"
docker run --rm -v "$work":/w -v "$repo":/repo:ro -v "$here":/e2e:ro debian:bookworm bash -euc "
	cd /w/upstream
	D=/w/DEBBUILD
	mkdir -p \$D/usr/sbin \$D/var/www/pufferpanel \$D/var/log/pufferpanel \$D/etc/pufferpanel \
		\$D/lib/systemd/system \$D/etc/apparmor.d \$D/var/lib/pufferpanel/binaries
	cp config.linux.json \$D/etc/pufferpanel/config.json
	cp /w/bin/pufferpanel \$D/usr/sbin/pufferpanel
	cp systemd/servicefiles/pufferpanel.service \$D/lib/systemd/system/pufferpanel.service
	cp systemd/servicefiles/apparmor.conf \$D/etc/apparmor.d/pufferpanel
	bash /e2e/build-deb.sh \$D pufferpanel 3.0.0-e2e $arch /w/upstream/systemd/scripts /w/debs

	mkdir -p /w/fuguctx/out/build/linux_$arch
	cd /repo
	cp -R packaging systemd scripts LICENSE NOTICE /w/fuguctx/
	cp /w/bin/fugu /w/fuguctx/out/build/linux_$arch/fugu
"
# fugu: the real package definition CI uses (packaging/nfpm.yaml), fed the binary built above
docker run --rm -v "$work/fuguctx":/src -w /src -e VERSION=0.0.0-e2e -e ARCH="$arch" "$NFPM_IMAGE" \
	pkg -f packaging/nfpm.yaml -p deb -t out/ >/dev/null
cp "$work"/fuguctx/out/fugu_*.deb "$work/debs/"

failed=()
for distro in $E2E_DISTROS; do
	tag=$(printf '%s' "$distro" | tr -c 'a-zA-Z0-9.-' '-')
	image=fugu-e2e-systemd:$tag
	say "[$distro] image $image"
	docker build -q --build-arg "BASE=$distro" -t "$image" "$here" >/dev/null

	name=fugu-e2e-$tag-$$
	containers+=("$name")
	docker run -d --name "$name" --hostname "e2e-$tag" --memory "$E2E_MEMORY" \
		--cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock \
		-v "$work/debs":/debs:ro -v "$here":/e2e:ro "$image" >/dev/null
	booted=
	for _ in $(seq 1 60); do
		s=$(docker exec "$name" systemctl is-system-running 2>/dev/null || true)
		case "$s" in running | degraded) booted=$s; break ;; esac
		sleep 1
	done
	if [ -z "$booted" ]; then
		docker logs "$name" 2>&1 | tail -n 30
		echo "[$distro] systemd did not boot in the container" >&2
		failed+=("$distro")
		continue
	fi
	say "[$distro] systemd is $booted, running e2e.sh"
	if docker exec "$name" bash /e2e/e2e.sh; then
		say "[$distro] PASSED"
	else
		say "[$distro] FAILED"
		failed+=("$distro")
	fi
	if [ "${E2E_KEEP:-0}" != 1 ]; then
		docker stop -t 20 "$name" >/dev/null 2>&1 || true
		docker rm -f "$name" >/dev/null 2>&1 || true
	fi
done

if [ ${#failed[@]} -gt 0 ]; then
	say "migration e2e FAILED on: ${failed[*]}"
	exit 1
fi
say "migration e2e passed on: $E2E_DISTROS"
