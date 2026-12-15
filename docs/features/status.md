# Status page (Fugu)

An admin page that shows the whole installation at a glance: every node
(reachable or not, version, OS, host CPU, memory and disk, servers running)
and every server (state, CPU, memory, players, uptime), with totals for
servers, nodes, users, players, running backups and automation runs.

Everything is additive. Nodes running upstream PufferPanel or an older Fugu
keep working; they show up as **limited** (see [Older nodes](#older-nodes)).

## Web UI

- **`/status`**, sidebar entry *Status* under *Overview*, hotkey `g h`. Only
  listed for users with `status.view` (admins have it through `admin`).
- Header: panel version and uptime, users, backups running, automation runs,
  when the data was fetched, and a refresh button.
- Summary strip: servers running / total, nodes online / total (red when one
  is missing), players online with a small trend line, and the panel host's
  CPU and memory.
- *Needs attention*, shown only when something is wrong: nodes offline, servers
  crashed, disks at 90 % or more (red from 97 %), memory at 95 % or more,
  servers above 90 % CPU, and nodes without live data (limited). Errors come
  first. Nothing is shown when all is well.
- *Nodes*: one row per node with a CPU trend line, memory and disk bars,
  running / total servers and players. Offline and limited nodes say why on
  the same line (the reason is left out on phones, where the attention list
  carries it).
- *Servers*: one table with three views: *Running* (default, busiest first),
  *Needs attention* (crashed, unknown, installing or above 90 % CPU, most
  urgent first) and *All* (by name). A text filter matches name, type, id
  and node; every column sorts (missing values always last). The first 8
  rows are shown, with "Show all N" for the rest. Players show as
  `online / max`.
- The trend lines are kept in the browser from the last 40 refreshes; they
  start empty when the page opens and cost no extra request.
- The page refreshes every 15 seconds **only while the tab is visible**; a tab
  that comes back after a while refreshes at once. A failed refresh keeps the
  last data and says so in the header.

Files: `client/frontend/src/views/Status.vue`, helpers with tests in
`src/utils/status.js`, styles in `src/themes/default/pages/status.scss`, API
client `client/api/src/status.js`.

## API

### `GET /api/status` (panel)

Scope `status.view`. Returns:

```json
{
  "generatedAt": "2026-12-15T12:00:00Z",
  "panel": { "version": "3.1.0", "startedAt": "2026-12-10T08:00:00Z" },
  "totals": {
    "servers": 6, "running": 3, "stopped": 2, "installing": 0, "crashed": 1, "unknown": 0,
    "nodes": 2, "nodesOnline": 2, "users": 5, "playersOnline": 7, "playersKnown": true,
    "activeBackups": 0, "activeAutomationRuns": 1
  },
  "nodes": [{
    "id": 0, "name": "LocalNode", "isLocal": true, "state": "online",
    "version": "3.1.0", "os": "linux", "arch": "amd64", "startedAt": "…",
    "host": { "cpuPercent": 12.5, "cpuCores": 8, "load1": 0.8, "memoryTotal": 17179869184,
              "memoryUsed": 4294967296, "diskTotal": 0, "diskUsed": 0, "uptimeSeconds": 86400 },
    "responseMs": 3, "servers": 4, "running": 2, "players": 7
  }],
  "servers": [{
    "id": "a1b2c3d4", "name": "Survival", "type": "minecraft-java", "nodeId": 0,
    "state": "running", "cpu": 41.2, "memory": 2147483648, "players": 7, "maxPlayers": 20,
    "startedAt": "…"
  }]
}
```

- Node `state`: `online` (answered `/daemon/overview`), `limited` (reachable,
  but without the overview endpoint: only version/OS/arch from
  `/daemon/features`), `offline` (no answer in time; `error` says why).
- Server `state`: `running`, `stopped`, `installing`, `crashed` (the last exit
  was unexpected and nobody asked for it to stop), `unknown` (its node is
  offline or limited). Rows come from the panel database; `cpu`, `memory`,
  `players`, `maxPlayers` and `startedAt` are left out when not known.
- "Crashed" and server uptime are kept in the daemon's memory, so they reset
  when the daemon restarts.

### `GET /daemon/overview` (daemon)

Authenticated with the panel's node token like every `/daemon/server/...`
route. Returns the node's `NodeReport`: `version`, `os`, `arch`, `startedAt`,
`collectedAt`, `host` (as above) and `servers` (`id`, `state`, `cpu`,
`memory`, `players`, `maxPlayers`, `startedAt`, `backingUp`). Daemons that
have it list `fugu-overview` in `GET /daemon/features`. The JSON types live in
the `overview` package and are guarded by `testdata/contract.golden`.

## Cost

The page was built so it can stay open without loading the machines:

- **One request per node** per refresh, never one per server. The panel asks
  all nodes at the same time, each with a 4 second timeout
  (`overview.DefaultNodeTimeout`), so one slow or dead node costs at most that
  and the others still show. The node call (`services.Node.CallNodeBounded`)
  honours the timeout for the whole call, including the http/https probe,
  which it caches per node for 10 minutes.
- **Cached on both sides for 5 seconds**, with concurrent requests sharing one
  collection (`overview.Cache`): several admins or quick refreshes cause one
  fan-out, and a node asked twice in a row collects once.
- **On demand only.** The daemon collects stats when asked, for running
  servers only, concurrently (at most 32 at a time) and within 2.5 seconds;
  stats that are not back by then are left out. The periodic stats loop is
  untouched: it still only collects for servers with websocket listeners.
  Docker and process stats are themselves cached for 5 seconds per server.
- **Host figures are free**: `/proc` and `statfs` reads (CPU is the average
  since the previous call), no sampling sleep.
- **Players only where the template supports it**: servers whose template has
  `query.type` `minecraft` get a server list ping to their own `ip`/`port`
  with a 1 second timeout, in parallel with the stats. Other servers make no
  network call.
- The browser polls every 15 seconds and stops while the tab is hidden.

## Older nodes

Nodes without `/daemon/overview` (upstream PufferPanel, Fugu before this
page) answer 404 or, when they also run a panel, their web UI. The panel then
reads the unauthenticated `/daemon/features` and shows the node as
**limited** with its version, OS and architecture; its servers are listed with
state `unknown`. Nothing is asked per server.

## Permissions

New global scope `status.view` ("View the installation status page"). It is
not granted by default; `admin` implies it. The page shows infrastructure
details (hosts, versions, every server), so only give it to people who may see
the whole installation.
