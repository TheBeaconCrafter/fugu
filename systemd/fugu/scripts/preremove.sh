#!/bin/sh
# Debian/RPM pre-remove script of the fugu package.
systemctl stop fugu || true
