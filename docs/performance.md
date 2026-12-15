# Performance

How the API and static file performance of Fugu compares with the PufferPanel
v3 commit it forked from (`296930ac`), how that was measured, and how to
measure it again.

All numbers come from one MacBook (Apple Silicon, 8 cores) running Docker
Desktop with the Linux arm64 `golang:1.27` image. The load generator, the
panel and sqlite share the container (`--cpus 4`). The host was not idle
(other containers were running), so expect a spread of about 10% between runs.
The server CPU time per request moves less than latency and req/s and is the
best number to compare builds with.

## Load test

Same seeded data for every build: 50 users, 200 servers (`user01` has 40 of
them, the other users 4 each), an admin and a regular OAuth2 client. Requests
use a bearer token from `POST /oauth2/token` (client credentials). 16
concurrent clients send requests back to back for 6 s per endpoint after a 2 s
warm-up. The builds ran interleaved (`old mid new old mid new`). The table
shows the mean of the two runs per build.

- **old**: `296930ac` (upstream PufferPanel v3)
- **mid**: the fork after the first round of performance work (static asset
  cache, no N+1 in the server list, no preloads in permission checks, sqlite
  statement cache, session lookup by key, one query per permission check)
- **new**: HEAD, with the scope lookup and server list changes from the
  profiling below

| Endpoint | Build | req/s | p50 ms | p99 ms | CPU µs/req |
|---|---|---:|---:|---:|---:|
| `GET /api/servers` (admin, 20 per page) | old | 3,984 | 3.83 | 8.02 | 331 |
| | mid | 5,476 | 2.75 | 6.37 | 250 |
| | new | 5,920 | 2.53 | 6.00 | 236 |
| `GET /api/servers?limit=100` (admin) | old | 1,842 | 8.28 | 17.48 | 670 |
| | mid | 2,146 | 7.08 | 15.60 | 578 |
| | new | 2,595 | 5.85 | 13.27 | 496 |
| `GET /api/servers?limit=50` (user with 40 servers) | old | 254 | 62.27 | 82.12 | 4,724 |
| | mid | 2,165 | 6.79 | 18.37 | 588 |
| | new | 2,692 | 5.61 | 12.85 | 474 |
| `GET /api/users` (admin) | old | 4,184 | 3.60 | 7.98 | 319 |
| | mid | 6,362 | 2.34 | 5.62 | 222 |
| | new | 6,472 | 2.33 | 5.28 | 218 |
| `GET /api/self` | old | 6,630 | 2.21 | 6.23 | 213 |
| | mid | 12,308 | 1.19 | 3.12 | 128 |
| | new | 11,574 | 1.23 | 3.75 | 136 |
| `GET /` (index.html) | old | 59,725 | 0.17 | 1.25 | 31 |
| | mid | 68,376 | 0.15 | 0.91 | 29 |
| | new | 54,865 | 0.21 | 1.64 | 34 |
| `GET /js/index-<hash>.js` (152 KB bundle) | old | 587 | 24.32 | 89.94 | 6,208 |
| | mid | 27,352 | 0.33 | 2.44 | 81 |
| | new | 26,534 | 0.34 | 3.26 | 82 |

What changed for each row:

- **Server list of a regular user** (10.6x req/s, 10x less CPU): upstream
  asked the database for the permission set of every server on the page
  (N+1). The fork reads all permission sets of the user once
  (`perf(api): avoid N+1 permission queries in server list`), parses them
  faster and loads fewer columns (below).
- **Hashed JS asset** (45x req/s, 76x less CPU): upstream read the file and
  gzipped it again for every request. The fork serves cached, precompressed
  bytes (`perf(web): cache and precompress static assets`). The response is
  smaller too (132 KB instead of 152 KB at the same `Accept-Encoding`).
- **Every authenticated endpoint** (`/api/self` 1.8x req/s): session lookup
  without preloads, the sqlite statement cache and one query per permission
  check.
- `index.html` is a small cached response in both builds. The "new" mean
  includes one run at 45k req/s next to one at 65k, which is host noise.
- `/api/self` "mid" and "new" run the same code for that endpoint, their
  difference is noise as well.

## Micro benchmarks

The same benchmark files compiled against `296930ac` and HEAD (they only use
APIs present in both), with the database opened by `database.GetConnection`,
so each version uses its own sqlite settings. `go test -bench Compat
-benchmem -count 6`, median ns/op, B/op and allocs/op of the last run.

| Benchmark | 296930ac | HEAD |
|---|---|---|
| `Session.Validate` (user token) | 45.1 µs, 21.4 KB, 269 allocs | 23.1 µs, 11.4 KB, 141 allocs |
| `Session.Validate` (client token) | 61.6 µs, 26.9 KB, 361 allocs | 31.2 µs, 14.9 KB, 193 allocs |
| `Permission.GetForUser` (41 sets of 14 scopes) | 369 µs, 162 KB, 2,407 allocs | 114 µs, 51 KB, 500 allocs |
| Permission check (`GetForUserAndServer` server + global) | 104 µs, 47 KB, 601 allocs | 22.5 µs, 12 KB, 127 allocs |
| `Server.Search` (admin, 100 servers) | 331 µs, 95 KB, 2,654 allocs | 235 µs, 76 KB, 2,026 allocs |
| `Server.Search` (user, 40 servers) | 174 µs, 49 KB, 1,186 allocs | 125 µs, 40 KB, 908 allocs |
| `GET /api/servers` handler (admin, 100 servers) | 463 µs, 205 KB, 3,133 allocs | 326 µs, 171 KB, 2,329 allocs |
| `GET /api/servers` handler (user, 40 servers) | 3,125 µs, 1,360 KB, 18,219 allocs | 280 µs, 135 KB, 1,620 allocs |
| `scopes.GetScope` (6 lookups) | 210 ns | 43 ns |
| `Permissions.AfterFind` (14 scopes) | 1,030 ns, 472 B, 6 allocs | 712 ns, 112 B, 1 alloc |

At HEAD the middleware no longer runs the two `GetForUserAndServer` calls of
the "permission check" row: `RequiresPermission` reads the server and the
global set with one query (`Permission.HasPermission`).

The benchmarks in the repository (`go test -run XXX -bench . -benchmem` in
`services`, `database`, `scopes`, `models`, `web`, `web/api`, `files` and the
root package) compare the alternatives of each change on HEAD, their numbers
are in the commit messages.

## Profiling

At HEAD (before the last two changes), CPU profiles of the panel under the
load test showed:

| Endpoint | Hotspot | Share of CPU |
|---|---|---:|
| `GET /api/servers?limit=50` (user) | `Permissions.AfterFind`: `scopes.GetScope` was a linear search over ~60 scopes for every scope of every set | 11% |
| `GET /api/servers?limit=100` (admin) | parsing `created_at` / `updated_at` of every server (`time.parse`), which the list never shows | ~6% |
| `GET /api/self` | `Session.Validate` and `HasPermission`: sqlite (cgo) itself | 40% + 17% |

The first two are fixed (`perf(scopes): ...`, `perf(servers): ...`). What
remains is mostly sqlite (cgo calls) and JSON encoding, which would need API
or storage changes.

## Test suite

`go test -count=1 ./web/tests` (the integration tests that install real
servers and download a JDK and the Minecraft server jar) in the same container:

| | Time | Result |
|---|---:|---|
| `296930ac` (as measured by the first performance round) | 490 s | FAIL (install timeout at 60 s) |
| before this round | ~395 s | FAIL (`TestServers_Restarts`) |
| HEAD | 285 s | PASS |

The fixed sleeps are gone (waits for conditions instead), the binaries folder
is on `PATH` correctly so the JDK is downloaded once instead of three times,
and the restart test now restarts a real Minecraft server (before, `java25`
was not found and it restarted a process that exited at once). Most of the
remaining time is downloads (JDK about 50 s, three server jars about 15 s
each), Minecraft starts in the restart test (5 restarts of about 13 s) and the
1 GiB archive test (about 15 s per node).

## Measuring again

The tools are in [tools/loadtest](../tools/loadtest/README.md): `seed` fills a
throwaway database, `loadgen` measures, `run.sh` runs several builds one after
the other. To profile a build under load, build it with the `pprof` tag:

```sh
go build -tags pprof -o fugu-prof ./cmd     # serves net/http/pprof on FUGU_PPROF_ADDR (127.0.0.1:6060)
# while loadgen runs:
go tool pprof -top fugu-prof 'http://127.0.0.1:6060/debug/pprof/profile?seconds=8'
```

Normal builds do not contain the pprof handler.
