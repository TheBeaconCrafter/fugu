#!/bin/sh
# Debian/RPM post-remove script of the fugu package.
systemctl daemon-reload || true
