#!/usr/bin/env bash
# Adds fugu .deb/.rpm packages to a static, signed APT + DNF/YUM repository and
# regenerates its metadata. The result is plain files (served from GitHub Pages by CI,
# see .github/workflows/build.yml, or from any web server):
#
#   <site>/fugu.asc                          public signing key (armored)
#   <site>/apt/dists/stable/{InRelease,Release,Release.gpg}
#   <site>/apt/dists/stable/main/binary-{amd64,arm64}/Packages{,.gz}
#   <site>/apt/pool/main/f/fugu/*.deb
#   <site>/rpm/repodata/{repomd.xml,repomd.xml.asc,...}
#   <site>/rpm/packages/*.rpm                (each one signed with rpmsign)
#   <site>/fugu.repo, <site>/fugu.sources    client snippets (when REPO_URL is set)
#
# Usage: build-repo.sh <site-dir> [package.deb|package.rpm ...]
#
# Environment:
#   GPG_KEY_ID      key (id, fingerprint or uid) to sign with; must be in the gpg keyring
#                   ($GNUPGHOME). Required.
#   GPG_PASSPHRASE  passphrase of that key, if it has one
#   KEEP_VERSIONS   newest versions kept per format and architecture (default 3; GitHub
#                   Pages sites are limited to 1 GB). 0 keeps everything.
#   REPO_URL        public URL of <site-dir>, used for the client snippets
#
# Tools: apt-ftparchive (apt-utils), createrepo_c, rpmsign (rpm), gpg, gzip. Debian and
# Ubuntu have all of them: apt-get install apt-utils createrepo-c rpm gnupg.
#
# Adding a version that is already in the repository replaces those package files.

set -euo pipefail

main() {
	if [ $# -lt 1 ]; then
		echo "usage: $0 <site-dir> [package ...]" >&2
		exit 2
	fi
	local site=$1
	shift
	: "${GPG_KEY_ID:?GPG_KEY_ID is required (the key must be in the gpg keyring)}"
	KEEP_VERSIONS=${KEEP_VERSIONS:-3}

	local tool
	for tool in apt-ftparchive createrepo_c rpmsign gpg gzip; do
		command -v "$tool" >/dev/null || {
			echo "missing tool: $tool (apt-get install apt-utils createrepo-c rpm gnupg)" >&2
			exit 1
		}
	done

	GPG_ARGS=(--batch --yes --pinentry-mode loopback --local-user "$GPG_KEY_ID")
	if [ -n "${GPG_PASSPHRASE:-}" ]; then
		PASSFILE=$(mktemp)
		trap 'rm -f "$PASSFILE"' EXIT
		printf '%s' "$GPG_PASSPHRASE" >"$PASSFILE"
		GPG_ARGS+=(--passphrase-file "$PASSFILE")
	else
		GPG_ARGS+=(--passphrase "")
	fi

	mkdir -p "$site/apt/pool/main/f/fugu" "$site/rpm/packages"

	local pkg
	for pkg in "$@"; do
		case "$pkg" in
		*.deb)
			echo "+ apt: $(basename "$pkg")"
			cp -f "$pkg" "$site/apt/pool/main/f/fugu/"
			;;
		*.rpm)
			echo "+ rpm: $(basename "$pkg") (signing)"
			cp -f "$pkg" "$site/rpm/packages/"
			sign_rpm "$site/rpm/packages/$(basename "$pkg")"
			;;
		*)
			echo "not a .deb or .rpm: $pkg" >&2
			exit 1
			;;
		esac
	done

	if [ "$KEEP_VERSIONS" -gt 0 ]; then
		prune "$site/apt/pool/main/f/fugu" '_[^_]*\.deb$' 's/^fugu_\([^_]*\)_\([^_]*\)\.deb$/\2 \1/'
		prune "$site/rpm/packages" '\.rpm$' 's/^fugu-\(.*\)\.\([^.]*\)\.rpm$/\2 \1/'
	fi

	build_apt "$site/apt"
	build_rpm "$site/rpm"

	gpg --batch --yes --armor --export "$GPG_KEY_ID" >"$site/fugu.asc"
	if [ -n "${REPO_URL:-}" ]; then
		write_snippets "$site" "${REPO_URL%/}"
	fi

	echo "repository ready in $site"
}

sign_rpm() {
	# rpmsign hands these to gpg; loopback pinentry so it never prompts.
	local extra="--batch --pinentry-mode loopback"
	if [ -n "${PASSFILE:-}" ]; then
		extra="$extra --passphrase-file $PASSFILE"
	else
		extra="$extra --passphrase ''"
	fi
	# Debian's rpm points %__gpg at gpg2, which Debian does not ship.
	rpmsign --addsign \
		--define "__gpg $(command -v gpg)" \
		--define "_gpg_name $GPG_KEY_ID" \
		--define "_gpg_sign_cmd_extra_args $extra" \
		"$1" >/dev/null
}

# prune <dir> <file regex> <sed expression printing "<arch> <version>">: keeps the
# KEEP_VERSIONS newest versions per architecture.
prune() {
	local dir=$1 pattern=$2 expr=$3 arch f
	local listing
	listing=$(cd "$dir" && find . -maxdepth 1 -type f -printf '%f\n' | grep -E "$pattern" | while read -r f; do
		printf '%s %s\n' "$(sed "$expr" <<<"$f")" "$f"
	done)
	[ -n "$listing" ] || return 0
	awk '{print $1}' <<<"$listing" | sort -u | while read -r arch; do
		awk -v a="$arch" '$1 == a {print $2, $3}' <<<"$listing" | sort -V -r -k1,1 |
			tail -n +"$((KEEP_VERSIONS + 1))" | while read -r _ f; do
			echo "- removing old $f"
			rm -f "${dir:?}/$f"
		done
	done
}

build_apt() {
	local root=$1 arch dist=dists/stable
	(
		cd "$root"
		rm -rf "$dist"
		for arch in amd64 arm64; do
			mkdir -p "$dist/main/binary-$arch"
			apt-ftparchive --arch "$arch" packages pool/main >"$dist/main/binary-$arch/Packages"
			gzip -9nk "$dist/main/binary-$arch/Packages"
		done
		local release
		release=$(mktemp)
		apt-ftparchive \
			-o APT::FTPArchive::Release::Origin=Fugu \
			-o APT::FTPArchive::Release::Label=Fugu \
			-o APT::FTPArchive::Release::Suite=stable \
			-o APT::FTPArchive::Release::Codename=stable \
			-o APT::FTPArchive::Release::Architectures="amd64 arm64" \
			-o APT::FTPArchive::Release::Components=main \
			-o APT::FTPArchive::Release::Description="Fugu game server management panel" \
			release "$dist" >"$release"
		mv "$release" "$dist/Release"
		chmod 0644 "$dist/Release"
		gpg "${GPG_ARGS[@]}" --clearsign -o "$dist/InRelease" "$dist/Release"
		gpg "${GPG_ARGS[@]}" --armor --detach-sign -o "$dist/Release.gpg" "$dist/Release"
	)
	echo "apt: $(find "$root/pool" -name '*.deb' | wc -l) package(s)"
}

build_rpm() {
	local root=$1
	rm -rf "$root/repodata"
	createrepo_c --quiet --general-compress-type=gz "$root" >/dev/null
	gpg "${GPG_ARGS[@]}" --armor --detach-sign -o "$root/repodata/repomd.xml.asc" "$root/repodata/repomd.xml"
	echo "rpm: $(find "$root/packages" -name '*.rpm' | wc -l) package(s)"
}

write_snippets() {
	local site=$1 url=$2
	cat >"$site/fugu.sources" <<SNIP
Types: deb
URIs: $url/apt
Suites: stable
Components: main
Signed-By: /etc/apt/keyrings/fugu.asc
SNIP
	cat >"$site/fugu.list" <<SNIP
deb [signed-by=/etc/apt/keyrings/fugu.asc] $url/apt stable main
SNIP
	cat >"$site/fugu.repo" <<SNIP
[fugu]
name=Fugu
baseurl=$url/rpm
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$url/fugu.asc
SNIP
}

main "$@"
