#!/usr/bin/env bash
# Regression tests for security fixes in packaging/scripts/{pre,post}install.sh and scripts/install.sh.
# Intended to run inside an ephemeral Linux container as root:
#   docker run --rm -v "$PWD":/src -w /src golang:1.27 bash scripts/test/packaging-security-test.sh
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "must run as root inside an ephemeral container" >&2; exit 1; }

echo "==> 1. postinstall.sh must not create root files via dangling database.db symlink"
# Stub fugu binary so db upgrade succeeds without a real config
install -d -m 0755 /usr/sbin
cat >/usr/sbin/fugu <<'EOF'
#!/bin/sh
exit 0
EOF
chmod 0755 /usr/sbin/fugu

sh packaging/scripts/preinstall.sh install
install -d -m 0750 -o fugu -g fugu /var/lib/fugu /etc/fugu /var/log/fugu /var/www/fugu
rm -f /root/pwned-db /var/lib/fugu/database.db
ln -s /root/pwned-db /var/lib/fugu/database.db

sh packaging/scripts/postinstall.sh configure 3.0.0
if [ -e /root/pwned-db ]; then
	echo "FAIL: postinstall.sh followed dangling database.db symlink and created /root/pwned-db" >&2
	exit 1
fi

echo "==> 2. preinstall.sh fallback copy must not overwrite root file via database-RESTORE.db symlink"
# Simulate old binary without `backup` subcommand so the fallback branch runs
cat >/usr/sbin/fugu <<'EOF'
#!/bin/sh
exit 1
EOF
chmod 0755 /usr/sbin/fugu
printf '{}' >/etc/fugu/config.json
chown fugu:fugu /etc/fugu/config.json

rm -f /var/lib/fugu/database.db /var/lib/fugu/database-RESTORE.db
printf 'ATTACKER_DATA' >/var/lib/fugu/database.db
chown fugu:fugu /var/lib/fugu/database.db
printf 'ORIGINAL_ROOT_SECRET' >/root/victim-file
chmod 0600 /root/victim-file
ln -s /root/victim-file /var/lib/fugu/database-RESTORE.db

sh packaging/scripts/preinstall.sh upgrade 3.0.0
if [ "$(cat /root/victim-file)" != "ORIGINAL_ROOT_SECRET" ]; then
	echo "FAIL: preinstall.sh overwrote /root/victim-file via symlink" >&2
	exit 1
fi

echo "==> 3. install.sh must not execute shell code via TMPDIR in EXIT trap"
rm -f /tmp/pwn-trap
evil_tmp="/tmp/dir';touch /tmp/pwn-trap;'"
mkdir -p "$evil_tmp"
TMPDIR="$evil_tmp" bash scripts/install.sh --help >/dev/null 2>&1 || true
TMPDIR="$evil_tmp" FUGU_REPO_URL=http://127.0.0.1:1 FUGU_RELEASES_URL=http://127.0.0.1:1 \
	bash scripts/install.sh --dry-run --no-repo >/dev/null 2>&1 || true
rm -rf "$evil_tmp"
if [ -e /tmp/pwn-trap ]; then
	echo "FAIL: install.sh executed command from TMPDIR in EXIT trap" >&2
	exit 1
fi

echo "==> 4. install.sh must reject SHA256SUMS filenames with path traversal"
# Start a tiny local HTTP server serving a malicious SHA256SUMS
srv_dir=$(mktemp -d)
trap 'rm -rf "$srv_dir"' EXIT
arch=$(dpkg --print-architecture)
printf '%s  fugu_../evil_%s.deb\n' "0000000000000000000000000000000000000000000000000000000000000000" "$arch" >"$srv_dir/SHA256SUMS"
mkdir -p "$srv_dir/latest/download"
cp "$srv_dir/SHA256SUMS" "$srv_dir/latest/download/SHA256SUMS"
python3 -m http.server 18999 --bind 127.0.0.1 --directory "$srv_dir" >/dev/null 2>&1 &
srv_pid=$!
trap 'kill "$srv_pid" 2>/dev/null || true; rm -rf "$srv_dir"' EXIT
sleep 1

out=$(FUGU_RELEASES_URL="http://127.0.0.1:18999" bash scripts/install.sh --dry-run --no-repo 2>&1 || true)
if ! grep -q "has no deb package" <<<"$out"; then
	echo "FAIL: install.sh did not reject traversal package filename in SHA256SUMS:" >&2
	printf '%s\n' "$out" >&2
	exit 1
fi

echo "PASS: all packaging and install script security checks passed"
