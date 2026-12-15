# Panel load test

Small tools to compare the API latency and throughput of two panel builds on the same data. Results and
how they were measured are in [docs/performance.md](../../docs/performance.md).

- `seed`: fills an **empty, throwaway** database with 50 users, 200 servers and two OAuth2 clients
  (`loadtest-admin` / `loadtest-user`, secret `loadtest-secret`). It refuses to run without `-throwaway`
  and on a database that already has users.
- `loadgen`: closed-loop load generator. N clients send requests back to back for a fixed time per
  endpoint (`GET /api/servers` in three variants, `/api/users`, `/api/self`, `/`, the hashed JS bundle
  linked from `index.html`) with OAuth2 tokens, and print req/s, p50/p90/p99 latency and, with `-pid`,
  the CPU time the panel process used per request.
- `run.sh`: seeds a fresh sqlite database per build, starts the panel, runs `loadgen`, stops the panel.

Go is Linux-only here, so everything runs in a container. To compare the current checkout with an older
commit (the old checkout needs `client/frontend/dist`, and a copy of `seed`, which only uses APIs that
exist in every v3 version):

```sh
mkdir -p /tmp/lt/bin
git worktree add /tmp/lt/old <commit>            # or: git archive <commit> | tar -x -C /tmp/lt/old
cp -R client/frontend/dist /tmp/lt/old/client/frontend/
mkdir -p /tmp/lt/old/tools/loadtest && cp -R tools/loadtest/seed /tmp/lt/old/tools/loadtest/

docker run --rm -v "$PWD":/src -v /tmp/lt:/lt -v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build \
  golang:1.27 sh -c '
    cd /src && go build -o /lt/bin/fugu-new ./cmd && go build -o /lt/bin/seed-new ./tools/loadtest/seed &&
    go build -o /lt/bin/loadgen ./tools/loadtest/loadgen &&
    cd /lt/old && go build -o /lt/bin/fugu-old ./cmd && go build -o /lt/bin/seed-old ./tools/loadtest/seed'

# interleave the builds, the host is rarely quiet enough for a single run
docker run --rm --cpus 4 -v /tmp/lt:/lt -v "$PWD/tools/loadtest":/t golang:1.27 \
  sh -c 'DUR=8s /t/run.sh /lt/bin old new old new old new'
```

Latency and req/s depend a lot on what else runs on the machine. The CPU time per request is the most
stable number to compare builds.

To see where a build spends its time, build it with `-tags pprof` (serves `net/http/pprof` on
`FUGU_PPROF_ADDR`, default `127.0.0.1:6060`) and take a CPU profile while `loadgen -only <endpoint>` runs,
see [docs/performance.md](../../docs/performance.md#measuring-again).
