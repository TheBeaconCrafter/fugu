#!/bin/sh
# Debian/RPM post-install script of the fugu package. Does not start the service.
set -e

systemctl daemon-reload || true

mkdir -p /etc/fugu /var/log/fugu /var/lib/fugu/binaries /var/www/fugu /var/backups/fugu
chown -R fugu:fugu /etc/fugu /var/log/fugu /var/lib/fugu /var/www/fugu
chmod 0700 /var/backups/fugu

if [ ! -f /var/lib/fugu/database.db ]; then
  touch /var/lib/fugu/database.db
  chown fugu:fugu /var/lib/fugu/database.db
fi

exitCode=0
runuser -u fugu -- /usr/sbin/fugu --config=/etc/fugu/config.json db upgrade || exitCode=$?
[ $exitCode -eq 0 ] || [ $exitCode -eq 9 ] || exit $exitCode

if command -v apparmor_parser >/dev/null 2>&1 && [ -f /etc/apparmor.d/fugu ]; then
  apparmor_parser -r /etc/apparmor.d/fugu || true
fi

chmod o-rx /etc/fugu /var/lib/fugu

if [ -f /etc/pufferpanel/config.json ] && [ ! -f /etc/fugu/migrated-from-pufferpanel.json ]; then
  echo "An existing PufferPanel installation was found in /etc/pufferpanel."
  echo "Migrate it to Fugu (PufferPanel itself is left untouched) with:"
  echo "  /usr/share/fugu/migrate-from-pufferpanel.sh"
fi
