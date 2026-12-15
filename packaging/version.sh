#!/bin/sh
# Prints the fugu package version derived from git tags (v<semver>), without the "v".
#
#   HEAD tagged v3.1.0             -> 3.1.0
#   12 commits after v3.1.0        -> 3.1.0+git12.1a2b3c4d   (sorts after 3.1.0, before 3.1.1)
#   no v* tag reachable            -> 0.0.0+git<commits>.<sha>
#
# VERSION in the environment wins (a leading "v" is stripped).
set -eu

if [ -n "${VERSION:-}" ]; then
	echo "${VERSION#v}"
	exit 0
fi

cd -- "$(dirname -- "$0")/.."

if ! git rev-parse --git-dir >/dev/null 2>&1; then
	echo "0.0.0"
	exit 0
fi

sha=$(git rev-parse --short=8 HEAD)
if tag=$(git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null); then
	echo "${tag#v}"
elif tag=$(git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null); then
	echo "${tag#v}+git$(git rev-list --count "$tag..HEAD").$sha"
else
	echo "0.0.0+git$(git rev-list --count HEAD).$sha"
fi
