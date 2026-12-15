#!/bin/sh
# fugu package pre-remove script, used as deb prerm and rpm %preun (packaging/nfpm.yaml).
#
#   deb: remove | upgrade <new-version> | deconfigure | failed-upgrade <old-version>
#   rpm: 0 (remove) | 1 or more (upgrade, the new version is already installed)
#
# Stops and disables the service when the package is removed. Upgrades are handled by
# the new version's preinstall/postinstall, so nothing happens here then.

case "${1:-}" in
remove | 0) ;;
*) exit 0 ;;
esac

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
	systemctl stop fugu || true
	systemctl disable --quiet fugu || true
fi
rm -f /run/fugu-restart-after-upgrade /var/lib/fugu/.restart-after-upgrade
exit 0
