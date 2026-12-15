#!/usr/bin/env bash
# shellcheck disable=SC2016 # the attack payloads below must stay unexpanded
# Unit tests for the health check helpers of migrate-from-pufferpanel.sh and
# rollback-to-pufferpanel.sh: web.host values from a config owned by the service user
# must never be executed by the root-run scripts, and the TCP fallback (no curl/wget)
# must still work. Needs bash, perl and timeout (all present in debian:bookworm).
#
#   bash scripts/test/health-check-test.sh

set -euo pipefail

repo=$(cd -- "$(dirname -- "$0")/../.." && pwd)
work=$(mktemp -d)
listener=
cleanup() {
	if [ -n "$listener" ]; then
		kill "$listener" 2>/dev/null || true
	fi
	rm -rf -- "$work"
}
trap cleanup EXIT

fails=0
ok() { printf '  ok: %s\n' "$*"; }
bad() {
	printf '  FAIL: %s\n' "$*" >&2
	fails=$((fails + 1))
}

config_with_host() {
	printf '{\n  "web": {\n    "host": "%s"\n  }\n}\n' "$1" >"$work/config.json"
}

for script in migrate-from-pufferpanel.sh rollback-to-pufferpanel.sh; do
	printf '### %s\n' "$script"
	# load only the helper functions, not the script's main part
	# shellcheck disable=SC1090
	source <(sed -n -e '/^warn() /p' -e '/^web_host_of() {/,/^}/p' -e '/^health_url_for() {/,/^}/p' -e '/^http_ok() {/,/^}/p' "$repo/scripts/$script")

	for case in \
		'0.0.0.0:8080|http://127.0.0.1:8080/api/config' \
		'10.1.2.3:9090|http://10.1.2.3:9090/api/config' \
		'panel.example.com:80|http://panel.example.com:80/api/config' \
		'[::1]:8080|http://[::1]:8080/api/config' \
		'[::]:8080|http://127.0.0.1:8080/api/config' \
		'$(:>PWNED):8080|http://127.0.0.1:8080/api/config' \
		'`:>PWNED`:8080|http://127.0.0.1:8080/api/config' \
		'a;:>PWNED;b:8080|http://127.0.0.1:8080/api/config' \
		'a b:8080|http://127.0.0.1:8080/api/config' \
		'127.0.0.1:80$(id)|http://127.0.0.1:8080/api/config'; do
		host=${case%%|*}
		want=${case#*|}
		config_with_host "$host"
		got=$(cd "$work" && health_url_for "$work/config.json" 2>/dev/null)
		if [ "$got" = "$want" ]; then ok "web.host $host -> $got"; else bad "web.host $host: got $got, want $want"; fi
	done
	if [ -e "$work/PWNED" ]; then bad "web.host value was executed"; else ok "no web.host value was executed"; fi

	# TCP fallback: hide curl and wget
	bin="$work/bin"
	mkdir -p "$bin"
	for tool in bash timeout sleep; do
		ln -sf "$(command -v "$tool")" "$bin/$tool"
	done

	port=$(perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new(Listen => 5, LocalAddr => "127.0.0.1:0", ReuseAddr => 1) or die; print $s->sockport')
	perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new(Listen => 5, LocalAddr => "127.0.0.1:" . $ARGV[0], ReuseAddr => 1) or die "listen: $!"; while (my $c = $s->accept) { close $c }' "$port" &
	listener=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then break; fi
		sleep 0.2
	done

	if (PATH=$bin && http_ok "http://127.0.0.1:$port/api/config"); then ok "tcp fallback reaches an open port"; else bad "tcp fallback failed against an open port"; fi
	kill "$listener" 2>/dev/null || true
	wait "$listener" 2>/dev/null || true
	listener=
	if (PATH=$bin && http_ok "http://127.0.0.1:$port/api/config"); then bad "tcp fallback reported a closed port as healthy"; else ok "tcp fallback fails on a closed port"; fi

	# payloads only use shell builtins: curl, wget and touch are not on PATH here
	(cd "$work" && PATH=$bin && http_ok 'http://$(:>PWNED2):1/api/config') || true
	(cd "$work" && PATH=$bin && http_ok 'http://127.0.0.1:1;:>PWNED3;:/api/config') || true
	if [ -e "$work/PWNED2" ] || [ -e "$work/PWNED3" ]; then bad "tcp fallback executed parts of the url"; else ok "tcp fallback never executes the url"; fi
	rm -f "$work"/PWNED*
done

if [ "$fails" -gt 0 ]; then
	printf '%d failure(s)\n' "$fails" >&2
	exit 1
fi
echo "all health check tests passed"
