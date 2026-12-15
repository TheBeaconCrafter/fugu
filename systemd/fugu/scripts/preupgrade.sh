#!/bin/sh
# Debian/RPM pre-upgrade script of the fugu package: backs up config, database and keys
# with the currently installed binary before it is replaced.
set -e

[ -f /etc/fugu/config.json ] || exit 0
mkdir -p /var/backups/fugu
chmod 0700 /var/backups/fugu
stamp=$(date -u +%Y%m%dT%H%M%SZ)

if /usr/sbin/fugu backup --help >/dev/null 2>&1; then
  /usr/sbin/fugu --config /etc/fugu/config.json backup create \
    --output "/var/backups/fugu/pre-upgrade-$stamp.tar.gz" \
    --include-servers=false --include-backups=false --include-binaries=false \
    || echo "warning: pre-upgrade backup failed, continuing" >&2
  # keep the five most recent pre-upgrade backups
  # shellcheck disable=SC2012
  ls -1t /var/backups/fugu/pre-upgrade-*.tar.gz 2>/dev/null | tail -n +6 | while IFS= read -r old; do
    rm -f -- "$old"
  done
elif [ -f /var/lib/fugu/database.db ]; then
  cp -f /var/lib/fugu/database.db /var/lib/fugu/database-RESTORE.db
fi
