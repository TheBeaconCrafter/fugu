#!/usr/bin/env bash
# Runs inside a disposable debian/ubuntu/fedora/rocky container (see packages.sh):
# installs, upgrades, reinstalls, removes (and on Debian purges) the fugu package next to
# a stand-in pufferpanel package, and checks what the maintainer scripts did.
#
# systemd is not PID 1 in the container. scripts/test/fake-systemctl stands in for
# systemctl (it really runs ExecStart, so "active" means fugu is running) and logs every
# call, which is how the start/stop/restart behaviour of the scripts is verified.
#
# Expects /src (repository, read only) and /pkgs with:
#   fugu-old.<deb|rpm>, fugu-new.<deb|rpm>, pufferpanel.<deb|rpm>
#   VERSION_OLD, VERSION_NEW (files holding the two package versions)

set -u -o pipefail

# This script replaces systemctl and installs packages: never run it on a real machine.
if [ ! -e /.dockerenv ] && [ "${FUGU_PACKAGE_TEST_CONTAINER:-}" != 1 ]; then
	echo "refusing to run outside a disposable container (see scripts/tests/packages.sh)" >&2
	exit 1
fi

SRC=${SRC:-/src}
PKGS=${PKGS:-/pkgs}
STATE=/run/fake-systemd
CALLS=$STATE/calls.log
OLD_VERSION=$(cat "$PKGS/VERSION_OLD")
NEW_VERSION=$(cat "$PKGS/VERSION_NEW")
PASS=0
FAIL=0

step() { printf '\n### %s\n' "$*"; }
ok() {
	PASS=$((PASS + 1))
	echo "  ok   $*"
}
bad() {
	FAIL=$((FAIL + 1))
	echo "  FAIL $*"
}
check() {
	local desc=$1
	shift
	if "$@" >/tmp/check.out 2>&1; then ok "$desc"; else
		bad "$desc"
		sed 's/^/       | /' /tmp/check.out | head -n 20
	fi
}
contains() { grep -q -- "$2" "$1"; }
owner_is() { [ "$(stat -c %U:%G "$2")" = "$1" ]; }
mode_is() { [ "$(stat -c %a "$2")" = "$1" ]; }
active() { systemctl is-active --quiet fugu; }
inactive() { ! systemctl is-active --quiet fugu; }
service_pid() { cat "$STATE/fugu.pid" 2>/dev/null; }
# calls made since the given line count of the log
calls_since() { tail -n +"$(($1 + 1))" "$CALLS"; }
call_count() { if [ -f "$CALLS" ]; then wc -l <"$CALLS"; else echo 0; fi; }
# "stop fugu" followed later by "start fugu" in the calls since line $1
stopped_then_started() { grep -q 'stop fugu.*start fugu' <<<"$(calls_since "$1" | grep -E 'systemctl (stop|start) fugu' | tr '\n' ' ')"; }
# runs a package manager command with its output in /tmp/<name>.out, shown on failure
pm() {
	local name=$1
	shift
	if ! "$@" >"/tmp/$name.out" 2>&1; then
		echo "  ($name failed, last lines of its output:)"
		tail -n 40 "/tmp/$name.out" | sed 's/^/       | /'
		return 1
	fi
}
no_start_since() { ! grep -qE 'systemctl (start|restart) fugu' <<<"$(calls_since "$1")"; }

if command -v dpkg >/dev/null 2>&1; then
	FAMILY=deb
	export DEBIAN_FRONTEND=noninteractive
	pkg_install() { apt-get install -y "$@"; }
	pkg_upgrade() { apt-get install -y "$@"; }
	pkg_reinstall() { apt-get install -y --reinstall "$@"; }
	pkg_remove() { apt-get remove -y "$@"; }
	pkg_installed() { [ "$(dpkg-query -W -f='${db:Status-Status}' "$1" 2>/dev/null)" = installed ]; }
	pkg_version() { dpkg-query -W -f='${Version}' "$1"; }
	no_conflicts() { [ -z "$(dpkg-query -W -f='${Conflicts}${Breaks}${Replaces}' fugu)" ]; }
	config_is_noreplace() { grep -qx /etc/fugu/config.json /var/lib/dpkg/info/fugu.conffiles; }
else
	FAMILY=rpm
	# resolve dependencies against what is installed only: no network needed
	DNF=(dnf -y --disablerepo='*')
	pkg_install() { "${DNF[@]}" install "$@"; }
	pkg_upgrade() { "${DNF[@]}" upgrade "$@"; }
	pkg_reinstall() { "${DNF[@]}" reinstall "$@"; }
	pkg_remove() { "${DNF[@]}" remove "$@"; }
	pkg_installed() { rpm -q "$1" >/dev/null 2>&1; }
	pkg_version() { rpm -q --qf '%{VERSION}-%{RELEASE}' "$1"; }
	no_conflicts() { [ -z "$(rpm -q --conflicts --obsoletes fugu)" ]; }
	# fflags: c = %config, n = noreplace
	config_is_noreplace() { grep -qx 'cn /etc/fugu/config.json' <<<"$(rpm -q --qf '[%{FILEFLAGS:fflags} %{FILENAMES}\n]' fugu)"; }
fi
OLD_PKG=$PKGS/fugu-old.$FAMILY
NEW_PKG=$PKGS/fugu-new.$FAMILY
PP_PKG=$PKGS/pufferpanel.$FAMILY

# shellcheck source=/dev/null
. /etc/os-release
echo "testing fugu $FAMILY packages on $PRETTY_NAME ($OLD_VERSION -> $NEW_VERSION)"

step "fake systemd"
if [ -e /usr/bin/systemctl ]; then mv /usr/bin/systemctl /usr/bin/systemctl.real; fi
install -m 0755 "$SRC/scripts/test/fake-systemctl" /usr/bin/systemctl
mkdir -p /run/systemd/system "$STATE"
: >"$CALLS"

step "a pufferpanel package is installed first"
check "install pufferpanel stand-in" pm pp-install pkg_install "$PP_PKG"

step "install fugu $OLD_VERSION"
before=$(call_count)
pm install pkg_install "$OLD_PKG"
check "install succeeds" pkg_installed fugu
check "installed version is $OLD_VERSION" test "$(pkg_version fugu)" = "$OLD_VERSION"
check "pufferpanel package still installed" pkg_installed pufferpanel
check "pufferpanel files untouched" test -x /usr/sbin/pufferpanel -a -f /etc/pufferpanel/config.json
check "no Conflicts/Breaks/Replaces/Obsoletes" no_conflicts
check "binary runs on this distribution" /usr/sbin/fugu version
check "fugu is on a normal user's PATH" env -i PATH=/usr/local/bin:/usr/bin:/bin fugu version
check "systemd unit installed" test -f /usr/lib/systemd/system/fugu.service
check "migration scripts installed" test -x /usr/share/fugu/migrate-from-pufferpanel.sh -a -x /usr/share/fugu/rollback-to-pufferpanel.sh
check "config is noreplace" config_is_noreplace
check "fugu group exists" getent group fugu
check "fugu user exists" getent passwd fugu
check "fugu user is a system user without login" sh -c 'getent passwd fugu | cut -d: -f7 | grep -Eq "nologin|false"'
check "fugu home is /var/lib/fugu" sh -c 'test "$(getent passwd fugu | cut -d: -f6)" = /var/lib/fugu'
check "no skeleton files in the data root" test ! -e /var/lib/fugu/.profile -a ! -e /var/lib/fugu/.bashrc
for d in /etc/fugu /var/lib/fugu /var/lib/fugu/binaries /var/log/fugu /var/www/fugu; do
	check "$d owned by fugu" owner_is fugu:fugu "$d"
done
check "/etc/fugu not world readable" mode_is 750 /etc/fugu
check "/var/lib/fugu not world readable" mode_is 750 /var/lib/fugu
check "config owned by fugu" owner_is fugu:fugu /etc/fugu/config.json
check "database created by db upgrade" test -s /var/lib/fugu/database.db
check "database owned by fugu" owner_is fugu:fugu /var/lib/fugu/database.db
check "backup folder is private" mode_is 700 /var/backups/fugu
check "daemon-reload was called" sh -c "tail -n +$((before + 1)) $CALLS | grep -q 'systemctl daemon-reload'"
check "service not started on install" inactive
check "service not enabled on install" sh -c '! systemctl is-enabled --quiet fugu'
check "postinstall explains how to start" contains /tmp/install.out "systemctl enable --now fugu"
check "postinstall points at the migration script" contains /tmp/install.out migrate-from-pufferpanel.sh
if [ "$FAMILY" = deb ]; then
	check "AppArmor profile installed" test -f /etc/apparmor.d/fugu
	check "AppArmor profile is a conffile" grep -qx /etc/apparmor.d/fugu /var/lib/dpkg/info/fugu.conffiles
else
	check "no AppArmor profile on rpm" test ! -e /etc/apparmor.d/fugu
fi

step "change the config, add data, start the service"
sed -i 's/0.0.0.0:8080/0.0.0.0:8099/' /etc/fugu/config.json
check "config modified" contains /etc/fugu/config.json 8099
echo "important" >/var/lib/fugu/keep-me.txt
chown fugu:fugu /var/lib/fugu/keep-me.txt
systemctl enable --now fugu
check "fugu running" active
pid_before=$(service_pid)

step "upgrade to $NEW_VERSION while running"
before=$(call_count)
pm upgrade pkg_upgrade "$NEW_PKG"
check "upgrade succeeds" pkg_installed fugu
check "installed version is $NEW_VERSION" test "$(pkg_version fugu)" = "$NEW_VERSION"
check "modified config kept (noreplace)" contains /etc/fugu/config.json 8099
check "data kept" contains /var/lib/fugu/keep-me.txt important
check "database kept" test -s /var/lib/fugu/database.db
check "service was stopped and started again" stopped_then_started "$before"
check "fugu running after upgrade" active
check "fugu was restarted (new pid)" test "$(service_pid)" != "$pid_before"
check "service still enabled" systemctl is-enabled --quiet fugu
check "restart marker cleaned up" test ! -e /run/fugu-restart-after-upgrade
check "pre-upgrade backup written" sh -c 'ls /var/backups/fugu/pre-upgrade-*.tar.gz'
for f in /var/backups/fugu/pre-upgrade-*.tar.gz; do
	[ -e "$f" ] && check "pre-upgrade backup verifies" /usr/sbin/fugu backup verify "$f"
done
check "upgrade prints no install hints" sh -c '! grep -q "Fugu is installed" /tmp/upgrade.out'
check "pufferpanel package still installed" pkg_installed pufferpanel

step "reinstall (an upgrade) while stopped"
systemctl stop fugu
before=$(call_count)
pm reinstall pkg_reinstall "$NEW_PKG"
check "reinstall succeeds" pkg_installed fugu
check "service not started when it was not running" no_start_since "$before"
check "fugu still stopped" inactive
check "modified config still kept" contains /etc/fugu/config.json 8099

step "remove while running"
systemctl start fugu
check "fugu running before remove" active
pm remove pkg_remove fugu
if pkg_installed fugu; then bad "package removed"; else ok "package removed"; fi
check "binary removed" test ! -e /usr/sbin/fugu
check "/usr/bin/fugu removed" test ! -e /usr/bin/fugu -a ! -L /usr/bin/fugu
check "unit removed" test ! -e /usr/lib/systemd/system/fugu.service
check "service stopped" inactive
check "service disabled" sh -c '! systemctl is-enabled --quiet fugu'
check "database kept" test -s /var/lib/fugu/database.db
check "data kept" contains /var/lib/fugu/keep-me.txt important
check "logs folder kept" test -d /var/log/fugu
check "backups kept" sh -c 'ls /var/backups/fugu/pre-upgrade-*.tar.gz'
check "fugu user kept" getent passwd fugu
if [ "$FAMILY" = deb ]; then
	check "modified config kept (conffile)" contains /etc/fugu/config.json 8099
else
	check "modified config saved as .rpmsave" contains /etc/fugu/config.json.rpmsave 8099
fi
check "pufferpanel package still installed" pkg_installed pufferpanel

if [ "$FAMILY" = deb ]; then
	step "purge"
	pm purge apt-get purge -y fugu
	check "config removed" test ! -e /etc/fugu
	check "data removed" test ! -e /var/lib/fugu
	check "logs removed" test ! -e /var/log/fugu
	check "web folder removed" test ! -e /var/www/fugu
	check "fugu user removed" sh -c '! getent passwd fugu'
	check "fugu group removed" sh -c '! getent group fugu'
	check "backups survive purge" sh -c 'ls /var/backups/fugu/pre-upgrade-*.tar.gz'
	check "pufferpanel package still installed" pkg_installed pufferpanel
fi

step "install and remove without systemd"
rm -f /usr/bin/systemctl
[ -e /usr/bin/systemctl.real ] && mv /usr/bin/systemctl.real /usr/bin/systemctl
rm -rf /run/systemd/system
pm nosystemd-install pkg_install "$OLD_PKG"
check "install succeeds without systemd" pkg_installed fugu
check "database present" test -s /var/lib/fugu/database.db
pm nosystemd-remove pkg_remove fugu
if pkg_installed fugu; then bad "remove succeeds without systemd"; else ok "remove succeeds without systemd"; fi

printf '\n%s: %d passed, %d failed\n' "$PRETTY_NAME" "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
