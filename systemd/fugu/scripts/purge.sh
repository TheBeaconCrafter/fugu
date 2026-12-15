#!/bin/sh
# Debian purge script of the fugu package. Backups in /var/backups/fugu are kept on
# purpose; delete them by hand if they are no longer needed.

rm -rf /etc/fugu /var/log/fugu /var/lib/fugu /var/www/fugu

userdel fugu
exitCode=$?
[ $exitCode -eq 0 ] || [ $exitCode -eq 6 ] || exit $exitCode

if getent group fugu >/dev/null 2>&1; then
  groupdel fugu || true
fi
