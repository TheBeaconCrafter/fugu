#!/bin/sh
# fugu package pre-install script, used as deb preinst and rpm %pre (packaging/nfpm.yaml).
#
#   deb: install [<old-version>] | upgrade <old-version> | abort-upgrade <new-version>
#   rpm: 1 (install) | 2 or more (upgrade/reinstall)
#
# Creates the fugu user and group. On upgrade it stops a running service (remembering to
# start it again in postinstall) and backs up config, database and keys with the binary
# that is still installed.
set -e

action=install
case "${1:-}" in
"" | install) action=install ;;
upgrade) action=upgrade ;;
abort-upgrade) exit 0 ;;
[0-9]*) [ "$1" -ge 2 ] && action=upgrade ;;
esac

restart_marker=/run/fugu-restart-after-upgrade
[ -d /run ] || restart_marker=/var/lib/fugu/.restart-after-upgrade

systemd_running() {
	[ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1
}

# --- user and group (Debian and RHEL families both ship shadow's useradd) -------------
if ! getent group fugu >/dev/null 2>&1; then
	groupadd --system fugu
fi
if ! getent passwd fugu >/dev/null 2>&1; then
	shell=/bin/false
	for s in /usr/sbin/nologin /sbin/nologin; do
		if [ -x "$s" ]; then
			shell=$s
			break
		fi
	done
	# no --create-home: the data root must not receive /etc/skel files
	useradd --system --home-dir /var/lib/fugu --no-create-home --gid fugu \
		--shell "$shell" --comment "Fugu game server panel" fugu
fi

[ "$action" = upgrade ] || exit 0

# --- upgrade: stop the service, take a backup with the old binary ---------------------
rm -f "$restart_marker"
if systemd_running && systemctl is-active --quiet fugu; then
	touch "$restart_marker"
	systemctl stop fugu || true
fi

[ -f /etc/fugu/config.json ] || exit 0
[ -x /usr/sbin/fugu ] || exit 0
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
elif [ -f /var/lib/fugu/database.db ] && [ ! -L /var/lib/fugu/database.db ]; then
	# copy as the fugu user (never follow a planted link as root); a failed copy only warns,
	# like the backup above, so it cannot abort the upgrade
	rm -f /var/lib/fugu/database-RESTORE.db
	if command -v runuser >/dev/null 2>&1; then
		runuser -u fugu -- cp -f /var/lib/fugu/database.db /var/lib/fugu/database-RESTORE.db ||
			echo "warning: could not copy the database to database-RESTORE.db, continuing" >&2
	elif command -v setpriv >/dev/null 2>&1; then
		setpriv --reuid=fugu --regid=fugu --init-groups -- cp -f /var/lib/fugu/database.db /var/lib/fugu/database-RESTORE.db ||
			echo "warning: could not copy the database to database-RESTORE.db, continuing" >&2
	else
		cp -P --remove-destination /var/lib/fugu/database.db /var/lib/fugu/database-RESTORE.db ||
			echo "warning: could not copy the database to database-RESTORE.db, continuing" >&2
	fi
fi
exit 0
