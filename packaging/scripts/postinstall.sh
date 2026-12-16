#!/bin/sh
# fugu package post-install script, used as deb postinst and rpm %post (packaging/nfpm.yaml).
#
#   deb: configure [<old-version>] | abort-upgrade | abort-remove | abort-deconfigure
#   rpm: 1 (install) | 2 or more (upgrade/reinstall)
#
# Fixes up folders and ownership and migrates the database. A fresh install does not
# enable or start the service; an upgrade starts it again only if preinstall stopped it.
set -e

action=install
case "${1:-}" in
"") action=install ;;
configure) [ -n "${2:-}" ] && action=upgrade ;;
abort-upgrade | abort-remove | abort-deconfigure) action=abort ;;
[0-9]*) [ "$1" -ge 2 ] && action=upgrade ;;
esac

restart_marker=/run/fugu-restart-after-upgrade
[ -d /run ] || restart_marker=/var/lib/fugu/.restart-after-upgrade

systemd_running() {
	[ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1
}

restart_if_marked() {
	if [ -e "$restart_marker" ]; then
		rm -f "$restart_marker"
		if systemd_running; then
			systemctl start fugu || echo "warning: could not start fugu again, see: journalctl -u fugu" >&2
		fi
	fi
}

if [ "$action" = abort ]; then
	# deb: the upgrade failed and the old version is being configured again
	restart_if_marked
	exit 0
fi

# Runs a command as the fugu user. Minimal container images may lack util-linux; then the
# command runs as root and the chown below fixes the ownership of what it created.
as_fugu() {
	if command -v runuser >/dev/null 2>&1; then
		runuser -u fugu -- "$@"
	elif command -v setpriv >/dev/null 2>&1; then
		setpriv --reuid=fugu --regid=fugu --init-groups -- "$@"
	else
		"$@"
	fi
}

if systemd_running; then
	systemctl daemon-reload || true
fi

mkdir -p /etc/fugu /var/log/fugu /var/lib/fugu/binaries /var/www/fugu /var/backups/fugu

# The binary is in /usr/sbin (like upstream), which is not on a normal user's PATH on
# Debian: link it into /usr/bin so "fugu" is found without sudo. Skipped where /usr/sbin and
# /usr/bin are the same folder (Fedora 42+, Arch) or something else already uses the name.
if [ ! -e /usr/bin/fugu ] && [ ! -L /usr/bin/fugu ] &&
	[ "$(readlink -f /usr/sbin)" != "$(readlink -f /usr/bin)" ]; then
	ln -s ../sbin/fugu /usr/bin/fugu || echo "warning: could not link /usr/bin/fugu" >&2
fi
chmod 0700 /var/backups/fugu
chown -Rh fugu:fugu /etc/fugu /var/log/fugu /var/lib/fugu /var/www/fugu
if [ ! -e /var/lib/fugu/database.db ] && [ ! -L /var/lib/fugu/database.db ]; then
	as_fugu touch /var/lib/fugu/database.db
fi

rc=0
as_fugu /usr/sbin/fugu --config=/etc/fugu/config.json db upgrade || rc=$?
# 9: nothing to do (same as the upstream packages)
[ $rc -eq 0 ] || [ $rc -eq 9 ] || exit $rc
chown -Rh fugu:fugu /var/lib/fugu

chmod o-rx /etc/fugu /var/lib/fugu

# AppArmor (Debian family): the profile is unconfined, loading it keeps aa-status honest.
if command -v apparmor_parser >/dev/null 2>&1 && [ -f /etc/apparmor.d/fugu ] &&
	[ -d /sys/kernel/security/apparmor ]; then
	apparmor_parser -r /etc/apparmor.d/fugu || true
fi

# SELinux (RHEL family): the service runs unconfined; give the folders their default
# labels in case they existed before the package was installed.
if command -v restorecon >/dev/null 2>&1 && command -v selinuxenabled >/dev/null 2>&1 &&
	selinuxenabled; then
	restorecon -R /usr/sbin/fugu /etc/fugu /var/lib/fugu /var/log/fugu /var/www/fugu /var/backups/fugu || true
fi

if [ "$action" = upgrade ]; then
	restart_if_marked
	exit 0
fi

echo "Fugu is installed. Start it with:"
echo "  systemctl enable --now fugu"
echo "and create the first admin user with:"
echo "  runuser -u fugu -- fugu --config /etc/fugu/config.json user add"
if [ -f /etc/pufferpanel/config.json ] && [ ! -f /etc/fugu/migrated-from-pufferpanel.json ]; then
	echo
	echo "An existing PufferPanel installation was found in /etc/pufferpanel."
	echo "Migrate it to Fugu (PufferPanel itself is left untouched) with:"
	echo "  /usr/share/fugu/migrate-from-pufferpanel.sh"
fi
exit 0
