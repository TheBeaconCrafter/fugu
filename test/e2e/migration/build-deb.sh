#!/usr/bin/env bash
# Builds a .deb the same way the pufferpanel/build-deb GitHub action used by upstream
# .github/workflows/build.yml does (only the upstream package uses it now): the maintainer scripts are inlined into the action's
# preinst/postinst/prerm/postrm templates (install vs upgrade dispatch included),
# every file under /etc becomes a conffile, and dpkg-deb -Zxz builds the package.
#
#   build-deb.sh DATA_DIR PACKAGE VERSION ARCH SCRIPT_DIR OUT_DIR
#
# SCRIPT_DIR holds preinstall.sh postinstall.sh preupgrade.sh postupgrade.sh preremove.sh
# postremove.sh purge.sh (missing ones become no-ops). Runs as root (inside a container).

set -euo pipefail

[ $# -eq 6 ] || {
	echo "usage: $0 DATA_DIR PACKAGE VERSION ARCH SCRIPT_DIR OUT_DIR" >&2
	exit 2
}
data=$1 package=$2 version=$3 arch=$4 scripts=$5 out=$6

# body FILE: the file's content, or nothing when it does not exist
body() { [ -f "$scripts/$1" ] && cat "$scripts/$1" || true; }

rm -rf "$data/DEBIAN"
mkdir -p "$data/DEBIAN" "$out"

(cd "$data" && find etc -type f 2>/dev/null | sed 's|^|/|' | sort) >"$data/DEBIAN/conffiles"
(cd "$data" && find . -path ./DEBIAN -prune -o -type f -print | sed 's|^\./||' | sort | xargs -r md5sum) >"$data/DEBIAN/md5sums"

cat >"$data/DEBIAN/control" <<EOF
Package: $package
Version: $version
License: Apache 2.0
Vendor: pufferpanel-debbuilder
Architecture: $arch
Maintainer: e2e test <e2e@localhost>
Installed-Size: 0
Section: default
Priority: extra
Homepage: https://localhost
Description: $package (e2e test build)
EOF

{
	printf '#!/bin/sh\nbefore_upgrade() {\n    :\n%s\n}\n\nbefore_install() {\n    :\n%s\n}\n\n' "$(body preupgrade.sh)" "$(body preinstall.sh)"
	cat <<'EOF'
if [ "${1}" = "install" -a -z "${2}" ]
then
    before_install
elif [ "${1}" = "upgrade" -a -n "${2}" ]
then
    upgradeFromVersion="${2}"
    before_upgrade "${upgradeFromVersion}"
elif [ "${1}" = "install" -a -n "${2}" ]
then
    upgradeFromVersion="${2}"
    before_upgrade "${upgradeFromVersion}"
elif echo "${1}" | grep -E -q '(fail|abort)'
then
    echo "Failed to install before the pre-installation script was run." >&2
    exit 1
fi
EOF
} >"$data/DEBIAN/preinst"

{
	printf '#!/bin/sh\nbefore_remove() {\n    :\n%s\n}\n\ndummy() {\n    :\n}\n\n' "$(body preremove.sh)"
	cat <<'EOF'
if [ "${1}" = "remove" -a -z "${2}" ]
then
    before_remove
elif [ "${1}" = "upgrade" ]
then
    dummy
elif echo "${1}" | grep -E -q "(fail|abort)"
then
    echo "Failed to install before the pre-removal script was run." >&2
    exit 1
fi
EOF
} >"$data/DEBIAN/prerm"

{
	printf '#!/bin/sh\nafter_upgrade() {\n    :\n%s\n}\n\nafter_install() {\n    :\n%s\n}\n\n' "$(body postupgrade.sh)" "$(body postinstall.sh)"
	cat <<'EOF'
if [ "${1}" = "configure" -a -z "${2}" ] || \
   [ "${1}" = "abort-remove" ]
then
    after_install
elif [ "${1}" = "configure" -a -n "${2}" ]
then
    upgradeFromVersion="${2}"
    after_upgrade "${2}"
elif echo "${1}" | grep -E -q "(abort|fail)"
then
    echo "Failed to install before the post-installation script was run." >&2
    exit 1
fi
EOF
} >"$data/DEBIAN/postinst"

{
	printf '#!/bin/sh\nafter_remove() {\n    :\n%s\n}\n\nafter_purge() {\n    :\n%s\n}\n\ndummy() {\n    :\n}\n\n' "$(body postremove.sh)" "$(body purge.sh)"
	cat <<'EOF'
if [ "${1}" = "remove" -o "${1}" = "abort-install" ]
then
    after_remove
elif [ "${1}" = "purge" -a -z "${2}" ]
then
    after_purge
elif [ "${1}" = "upgrade" ]
then
    dummy
elif echo "${1}" | grep -E -q '(fail|abort)'
then
    echo "Failed to install before the post-removal script was run." >&2
    exit 1
fi
EOF
} >"$data/DEBIAN/postrm"

chmod 0775 "$data/DEBIAN/preinst" "$data/DEBIAN/prerm" "$data/DEBIAN/postinst" "$data/DEBIAN/postrm"
chown -R root:root "$data"
dpkg-deb -Zxz -b "$data" "$out/${package}_${version}_${arch}.deb" >/dev/null
rm -rf "$data/DEBIAN"
echo "$out/${package}_${version}_${arch}.deb"
