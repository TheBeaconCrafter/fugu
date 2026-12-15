#!/bin/sh
# Debian/RPM post-upgrade script of the fugu package.

systemctl daemon-reload

if [ ! -f /var/lib/fugu/database.db ]; then
  touch /var/lib/fugu/database.db
fi

wasRunning=1
systemctl is-active --quiet fugu && wasRunning=0

systemctl stop fugu

if command -v apparmor_parser >/dev/null 2>&1 && [ -f /etc/apparmor.d/fugu ]; then
  apparmor_parser -r /etc/apparmor.d/fugu
fi

mkdir -p /var/backups/fugu
chmod 0700 /var/backups/fugu
chmod o-rx /etc/fugu /var/lib/fugu

chown -R fugu:fugu /etc/fugu /var/log/fugu /var/lib/fugu /var/www/fugu
exitCode=$?
[ $exitCode -eq 0 ] || [ $exitCode -eq 9 ] || exit $exitCode

runuser -u fugu -- /usr/sbin/fugu --config=/etc/fugu/config.json db upgrade
exitCode=$?
[ $exitCode -eq 0 ] || [ $exitCode -eq 9 ] || exit $exitCode

if [ $wasRunning -eq 0 ]; then
  systemctl restart fugu
fi
