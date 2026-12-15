#!/bin/sh
# Debian/RPM pre-install script of the fugu package.
set -e

if ! getent group fugu >/dev/null 2>&1; then
  groupadd --system fugu
fi
if ! getent passwd fugu >/dev/null 2>&1; then
  # no --create-home: the data root must not receive /etc/skel files
  useradd --system --home-dir /var/lib/fugu --no-create-home --gid fugu --shell /usr/sbin/nologin fugu
fi
