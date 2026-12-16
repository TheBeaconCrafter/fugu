#!/bin/sh
# fugu package post-remove script, used as deb postrm and rpm %postun (packaging/nfpm.yaml).
#
#   deb: remove | purge | upgrade <new-version> | failed-upgrade | abort-install |
#        abort-upgrade | disappear
#   rpm: 0 (remove) | 1 or more (upgrade)
#
# Removing the package never deletes data: config, database, servers and logs stay. Only
# `apt purge fugu` deletes /etc/fugu, /var/lib/fugu, /var/log/fugu, /var/www/fugu and the
# fugu user. Backups in /var/backups/fugu are kept even then; delete them by hand.
# RPM has no purge, so on the RHEL family the data and the user always stay.

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
	systemctl daemon-reload || true
fi

# the /usr/bin/fugu link from postinstall (only ours, never a file someone else put there)
case "${1:-}" in
remove | purge | 0)
	if [ -L /usr/bin/fugu ] && [ "$(readlink /usr/bin/fugu)" = ../sbin/fugu ]; then
		rm -f /usr/bin/fugu
	fi
	;;
esac

[ "${1:-}" = purge ] || exit 0

rm -rf /etc/fugu /var/log/fugu /var/lib/fugu /var/www/fugu

if getent passwd fugu >/dev/null 2>&1; then
	userdel fugu || echo "warning: could not remove the fugu user" >&2
fi
if getent group fugu >/dev/null 2>&1; then
	groupdel fugu || true
fi
exit 0
