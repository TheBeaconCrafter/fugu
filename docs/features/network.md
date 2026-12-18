# Minecraft network (Fugu 0.2.0)

Design and API contract for the Minecraft network screen. This is the reference
for the backend (`network/`, `restic/`, `web/api/network*.go`) and for the UI
(`client/frontend/src/views/network/`). Keep it in sync with the code.

## Goals

One screen to run a proxy network of Minecraft servers. It is built for a real
setup (two Velocity proxies linked by BeaconLabsVelocity over Redis and MySQL,
about 25 Paper/Fabric/Forge/NanoLimbo backends on several nodes), but must work
for any setup: a single Paper server without a proxy, BungeeCord, or Velocity
without BeaconLabs.

- See every server at a glance (compact, no banners), grouped and filterable.
- Spin up a temporary or permanent server from a blueprint and have it joinable
  through the proxies within seconds.
- Upgrade server software and plugins across selected servers or groups, from a
  download the panel finds for you or from an uploaded jar.
- Apply config across servers and groups, with per-server variables, and edit
  key config files in a simple form.
- Manage server access (BeaconLabs server guard + LuckPerms) in one place.
- Back up everything or selected servers now; trigger restic backups of Fugu.
- Describe all of it declaratively (YAML), export and import with a plan.

Non-goals for 0.2.0: Bedrock, Docker-only networks (Docker servers work, but
file operations go through the daemon file API like host servers), Pterodactyl
style eggs.

## Compatibility

Everything is additive (AGENTS.md section 3):

- New tables, a new additive migration, new global scopes, new config keys with
  defaults that keep the screen switched off.
- The panel reaches servers only through existing upstream daemon endpoints
  (files, console, power, install, status). Upstream PufferPanel nodes work for
  everything except restic, which needs a Fugu daemon (feature `fugu-restic`).
- Servers created by the network are normal Fugu servers with a normal server
  definition; deleting Fugu's network data never touches them.

## Enabling

| Key | Default | Meaning |
| --- | --- | --- |
| `panel.network.enable` | `false` | Shows "Network" in the sidebar's Overview group. |
| `panel.network.portRange` | `"25600-25799"` | Ports the network picks for new servers. |
| `panel.network.artifactCacheMB` | `2048` | Panel disk cache for downloaded jars (also the upload limit). |
| `panel.network.artifactsFolder` | `"network-artifacts"` | Folder of the jar cache; relative paths resolve against `daemon.data.root`. |
| `panel.network.jobConcurrency` | `4` | Servers a job works on at the same time. |
| `panel.network.pluginAutoUpdateHours` | `24` | Hours between automatic plugin updates of blueprint servers (0: off; 0 to 8760). See "Plugin auto-update". |

Turn it on in **Settings → Integrations → Minecraft network** ("Show the
Network screen"), or set the key in `config.json` / `FUGU_PANEL_NETWORK_ENABLE`.
`enable`, `portRange`, `artifactCacheMB` and `jobConcurrency` are panel
settings in that section (backend group `network`); `artifactsFolder` is only
set in `config.json`. Saving the toggle updates the sidebar without a reload.
With the screen on, BeaconLabs moves from the sidebar into the network's own
navigation. The feature flag the frontend checks is `network` (`/api/config` →
`features`).

Scopes (global, non-server):

| Scope | Allows |
| --- | --- |
| `network.view` | Read the network screen, inventory, jobs, plans. |
| `network.edit` | Groups, blueprints, config sets, access, declarative import, run jobs. |
| `network.servers.create` | Spin up and tear down servers (also needs `server.create`). |
| `backups.restic` | Restic settings and runs. |

Admins have all of them. BeaconLabs keeps its own `beaconlabs.*` scopes.

## Concepts

**Member.** A Fugu server of type `minecraft-java` (or any server marked by
hand) that belongs to the network. Fields: role (`proxy`, `backend`, `limbo`,
`standalone`), proxy name (its key in velocity.toml `[servers]`), software
(detected, can be overridden), groups, temporary expiry, blueprint it came from.
Members are discovered automatically; nothing is stored until the user changes
something.

**Software.** Detected per server: `velocity`, `bungeecord`, `waterfall`,
`paper`, `purpur`, `folia`, `spigot`, `vanilla`, `fabric`, `forge`, `neoforge`,
`nanolimbo`, `unknown`, plus the version and the jar file the run command uses.

**Group.** A named set of members (`survival`, `paper-26`, `minigames`). A
member can be in several groups. Groups can also be dynamic: a selector
(`software: paper`, `role: backend`, `node: nc1`, `name: "survival*"`).

**Selector.** How jobs, config sets and access rules pick servers:
`{ servers: [ids], groups: [names], match: { software, role, node, name, version } }`.
The union of `servers` and `groups`, filtered by `match` when given.

`match.version` filters by the detected version; any entry may match. Servers
whose version Fugu could not detect never match a version filter. Syntax:

| Expression | Picks |
| --- | --- |
| `26.2` | 26.2 and its patches (26.2.1, ...); `26` picks every 26.x |
| `1.21.x`, `26.*` | the same, written out |
| `26.0+` | 26.0 and later |
| `>=26.0`, `<26.2`, `!=26.1`, `~> 1.21` | a comparison; `>=1.21, <26` must all hold |
| `26.0 - 26.2` | an inclusive range (26.2.x included) |

Pre-releases count as their release (`>=26.0` picks `26.1-rc1`). An expression
Fugu cannot parse is a 400 in plans and group saves. Groups can use it too
(`paper-26`: `match: { software: [paper], version: ["26.0+"] }`).

**Blueprint.** A recipe for new servers: software + version, memory, Java
version, plugins, config files (stored content, may use variables), proxy
registration, access rule, groups, node and port preferences.

**Config set.** Files to apply across a selector. Each file is either a full
template or a list of key patches for a known format (properties, YAML, TOML,
JSON). Variables come from the server, its groups and the set.

**Job.** A long-running action over several servers (software upgrade, plugin
upgrade, config apply, spin-up, teardown, backup, access apply). Jobs run on
the panel, report progress per server and keep a log. A server step always
backs up what it replaces first, so a step can be rolled back.

**Plan.** The diff a job or a declarative import would make, computed without
changing anything. Every write action has a plan endpoint the UI shows first.

## Detection

The network pages (overview, members, groups, plugin matrix) read a shared
inventory snapshot (`network/inventory_cache.go`): a build younger than 15 s
is served as is, an older one (up to 10 min) is served while a new build runs
in the background, and only an older or missing one is waited for. A build
in which a server could not be detected (its daemon was still starting or
is unreachable) is served as is for only 2 s (`InventoryRetry`), doubling
with every such build in a row up to 15 s, so servers do not show as
unknown for long after a restart and an offline node does not cause a
rebuild every few seconds.
Concurrent requests share one build. `GET /api/network` adds `detectedAt`
and `refreshing`; while `refreshing` is true the screen loads the overview
again every 3 s. Job steps, rollbacks, member and group changes, key file
writes and server create/edit/delete/rename invalidate the snapshot, so they
show at once. A request never waits long while an older snapshot exists:
a snapshot older than 10 min is waited for at most 3 s
(`InventoryStaleWait`), an invalidated one at most 15 s
(`InventoryChangedWait`); after that the older snapshot is answered with
`refreshing: true`, and a failed build answers the older snapshot too. The
panel starts a build right at startup and once more 16 s later (when remote
nodes had time to come up). Jobs and plans still build a fresh inventory.

A build asks each server's status and player count while its files are
read, lists `plugins/` and `mods/` while the software is detected, and reads
the server's cached jar descriptors (`network_plugin_cache`) with one query
instead of one per jar.

Per member, cached (invalidated by file size/mtime and on job completion):

1. Run command and jar name from the server definition (`-jar <file>`, the
   `fabric-server-launch.jar`, Forge `@libraries/...` args).
2. Marker files: `velocity.toml` (Velocity), `config.yml` + `BungeeCord.jar`
   or `waterfall.yml`, `config/paper-global.yml` (Paper), `purpur.yml`,
   `fabric-server-launcher.properties`, `settings.yml` + `NanoLimbo*.jar`,
   the template's `modlauncher` variable (Minecraft: Java Edition template),
   `libraries/net/minecraftforge/forge`, `libraries/net/neoforged/neoforge`
   (the loader folders: Paper keeps NeoForged's remapping tools in
   `libraries/net/neoforged`), then `spigot.yml`. These only count when the
   jar names no software (missing, or unreadable on a slow node).
3. Version: `version_history.json` (Paper/Purpur `currentVersion`), the first
   64 KB of `logs/latest.log` ("Starting minecraft server version",
   "This server is running Paper version", "Booting up Velocity"), Fabric
   `.fabric/server/` metadata, Forge version from the libraries path, else the
   template's `version` variable (marked low confidence).
4. Plugins: every `plugins/*.jar` (and `mods/*.jar`), parsed from
   `plugin.yml`, `paper-plugin.yml`, `bungee.yml`, `velocity-plugin.json`,
   `fabric.mod.json`, `META-INF/mods.toml`: id, name, version, platform,
   authors. Jars are read once and cached by (server, file, size, mtime).

Proxies: `velocity.toml` `[servers]`, `try`, `[forced-hosts]`,
`player-info-forwarding-mode`, `forwarding-secret-file`; BungeeCord
`config.yml` `servers:`. Backend addresses are mapped to Fugu servers through
the node addresses (see "Node addresses"): a `127.0.0.1`/`localhost` address
means the proxy's node; any other host must be a known address of a node (or
the IP a server binds to); then the port must pick exactly one server on those
nodes. An unknown host is never mapped by its port alone, and a port two servers
share on the node is left unmapped too. Unmatched entries are shown as external
servers.

BeaconLabs: the proxy's `plugins/beaconlabsvelocity/servers.yml` (server
guard) and `config.yml` (`lobby-server`, `limbo-server`, redis `proxy-id`).

### Inventory details (as built)

- **Who is a member:** every server whose type contains `minecraft` (not
  `bedrock`) or is a software name (`paper`, `velocity`, ...), plus any server
  with a `network_members` row (set one with `PUT /members/:id`).
- **Detection order:** run command (`-jar <file>`, variables resolved;
  `@libraries/net/minecraftforge|neoforged/...` args, also read from `run.sh`),
  then the jar itself (manifest `Main-Class` / `Implementation-*`, bundled
  `version.json`, paperclip `META-INF/versions.list`, Fabric
  `install.properties`; AdvancedSlimePaper (`aspaper-<mc>.jar` bundled, or
  `asp-server.jar`) is `asp`, Pufferfish/Leaf count as `paper`), the jar file
  name, marker files, `version_history.json` / `version.json`, the first 64 KB
  of `logs/latest.log`, the template display name and `version` variable.
  Without `-jar`, the first root jar matching `server.jar`,
  `fabric-server-launch.jar`, `velocity*.jar`, `paper*.jar`, ... is used.
  Confidence: `high` when the jar (or Forge libraries) named software and
  version, `medium` for marker/log/file-name versions, `low` for template only.
  `detection.build` carries the Paper build, Velocity build or Fabric loader.
- **Jar reading:** through the daemon file API; jars up to 16 MB in memory,
  bigger ones spooled to a temp file, over 128 MB not read. Parsed jars are
  cached in `network_plugin_cache` (server, file, size, mtime); detections are
  cached in memory for 20 s.
- **Timeouts:** 5 s per daemon call (60 s per jar read), 8 servers at a time.
  A connection error or timeout marks the node unreachable for that build, so
  its other servers fail at once; errors show up as warnings.
- **Roles:** stored role, else proxy software → `proxy`, NanoLimbo → `limbo`,
  listed by a proxy → `backend`, else `standalone`. `proxyName` defaults to
  the first proxy (by name) that lists the server.
- **Warnings** (`kind`, `severity` info/warning/error): `proxy-error`,
  `server-error`, `not-on-proxy` (only when there is a proxy),
  `version-drift` (per software), `plugin-drift`, `temporary-expiring`
  (within 24 h), `temporary-expired`.
- `ProxyServerEntry.tryIndex` is `-1` when the server is not in `try`.
  `member.access` is the BeaconLabs guard rule (`always`, `permission`,
  `blocked`, `open`) on the first listing proxy with BeaconLabs.
- `POST /members/refresh` is **synchronous**: it drops the cached detections
  and jar descriptors (of `servers`, or all) and answers the fresh overview.

### Excluded servers

An admin can hide servers from the network screen, for example a BungeeCord
proxy that is not part of the network. The flag is stored in
`network_members.excluded` (boolean, default `false`, added by the migration
`fugu-network-20261216-member-excluded`).

An excluded server is **not detected** and appears nowhere in the inventory:
not in `proxies`, `members`, `externals`, `warnings`, group `members`,
selector matches, the plugin matrix (`GET /plugins`), `GET /access`,
`GET /declarative` or any plan. `GET /members/:id` answers 404 for it and a
selector that names it explicitly fails like an unknown server (`400
unknown servers or groups`). The teardown ticker and the plugin auto-update
skip it. An excluded proxy's server list is not read, so it creates no
`not-on-proxy`, `proxy-error` or `version-drift` warnings and its servers
count as on no proxy. The ports of excluded servers stay taken for spin-up
(free ports read every server of the node).

When a visible proxy lists an excluded server, the entry stays in that
proxy's `servers` with `serverId` set and `"excluded": true`; it is neither a
member nor an external server. Member settings (role, proxy name, notes,
blueprint, explicit group lists) are kept while a server is excluded and
come back when it is included again. The declarative file neither exports
nor changes excluded servers: their explicit group memberships survive an
apply, and a `servers:` entry naming one is ignored with a warning.

API:

- `GET /excluded` (`network.view`) → `ExcludedServer[]`, sorted by name:
  `[{ serverId, name, nodeId, nodeName, type, notes?, missing? }]`
  (`missing: true` when the server no longer exists).
- `POST /excluded` (`network.edit`) `{ "servers": ["b3eebddf", "Bungee"] }`
  (ids, slugs, proxy names or names) → `200` with the updated list. An empty
  list → `400 ErrFieldRequired`; an unknown reference → `404
  ErrServerNotFound` and nothing changes.
- `DELETE /excluded/:serverId` (`network.edit`) → `200` with the updated list
  (including a server that is not excluded is a no-op; unknown server → 404).

### Inventory API shapes

- `GET /` → `Overview` `{ enabled, proxies[], members[], groups[],
  externals[], warnings[], jobs[] }` (active jobs only).
- `GET /members/:id` (id, slug, proxy name or name) → `{ member, detection,
  proxyEntries: [{ proxyServerId, proxyName, entry, access }], proxy? }`.
- `PUT /members/:id` `{ role?, proxyName?, software?, notes?, groups?, blueprintId? }`:
  omitted fields stay, `""` goes back to detection; `groups` replaces the
  explicit memberships (dynamic matches unaffected). Role and software must be
  known values, proxyName `[A-Za-z0-9_.-]{1,100}`, groups must exist (400).
- Groups: `POST /groups` and `PUT /groups/:name` take `{ name, display,
  description, color, servers, match, vars }` (name `[a-z0-9][a-z0-9-]{0,62}`,
  ignored by PUT; servers by any reference, stored as ids; duplicate → 409
  `ErrNetworkGroupExists`, missing → 404 `ErrNetworkGroupNotFound`) and answer
  `GroupView` `{ name, display, description, color, servers, match, vars,
  members }`. `DELETE` → 204.
- `GET /plugins?servers=a,b` → `{ servers: [{ serverId, name, software,
  version }], plugins: [{ id, name, kind (plugin|mod), platforms, versions
  (newest first), latest, drift, installs: [{ serverId, version, file,
  platform, error? }] }] }`.
- Catalog: `GET /catalog/software/:type` → `[{ version, stable }]` for paper,
  folia, velocity, waterfall (fill v3), purpur, asp (InfernalSuite), fabric, vanilla (Mojang),
  nanolimbo (GitHub); spigot, bungeecord, forge, neoforge → 400
  The version `latest` resolves to also carries `latest: true` (for Paper the
  newest version with a stable build), so the UI can name it.
  `ErrNetworkCatalogUnsupported`. `GET /catalog/software/:type/:version` →
  `[{ type, version, build, channel, fileName, url, size, time, sha256,
  sha512, sha1, md5 }]`. `GET /catalog/plugins/search?q=&source=modrinth|hangar
  &platform=&mc=` → `[{ source, id, slug, name, description, author,
  downloads, iconUrl, platforms, gameVersions }]`.
  `GET /catalog/plugins/:source/:id/versions?platform=&mc=&asset=` → `[{ source,
  projectId, id, name, version, channel, platforms, gameVersions, published,
  fileName, url, size, sha256|sha512|sha1 }]`; a GitHub id is `owner:repo`.
  Upstream failures → 502 `ErrNetworkCatalogUpstream`; unknown version → 404.
  Requests send `User-Agent: Fugu/<version> (network catalog)` and are cached
  10 minutes.
- Artifacts: `GET /artifacts` → `[{ sha256, kind (software|plugin|mod|other),
  name, version, source, sourceRef, fileName, size, descriptor, createdAt,
  lastUsedAt }]`; `POST /artifacts` multipart `file` (+ optional `name`,
  `version`, `sha256` to verify) → 201; not a jar → 400 `ErrNetworkNotAJar`,
  too big → 413 `ErrNetworkArtifactTooLarge`; `DELETE /artifacts/:sha256` → 204.
  Jars live at `<artifactsFolder>/<sha256>.jar`; the least recently used are
  evicted beyond `artifactCacheMB`.

### Upgrade action requests

- `software-upgrade`: `{ selector, target: { type, version ("" or latest),
  build ("" or latest) } | { artifact: sha256 }, backup, restart, whenEmptyTimeoutMinutes }`.
  `latest` means the newest **stable** build (Paper/Folia channel `STABLE`):
  a Minecraft version with only alpha or beta builds is skipped for the
  newest version that has a stable one, and spin-ups pin that version and
  build (with a warning when none of the recent versions has a stable build).
  Example: every Paper server on 26.0 or later to the latest 26.3 build, each
  backed up right before:
  `{ "selector": { "match": { "software": ["paper"], "version": ["26.0+"] } },
  "target": { "type": "paper", "version": "26.3" }, "backup": true, "restart": "when-empty" }`.
  With `backup: true` each step runs a server backup (the server's backup
  policy and target, shown in the backup history) after the server was
  stopped and before the jar is replaced; the plan lists it as a `backup`
  change. If the backup fails, the step fails, the server is not changed and is
  started again when it was running. Rollback does not delete the backup.
  Skips servers already on the target (same type, version and build when
  given), proxies vs game servers, Forge/NeoForge, servers without a jar.
  Writes the jar under the name the run command uses, sets the template's
  `version` variable, keeps the old jar in `.fugu/previous/<timestamp>/`.
  Catalog jars are downloaded into the cache when the step runs.
- `plugin-install`, `plugin-upgrade`, `plugin-remove`: `{ selector, plugin
  (id, for upgrade/remove), source: { type: artifact|modrinth|hangar|github|url,
  id, version, platform, mc, asset, url, artifact, sha256, sha512 },
  restart, whenEmptyTimeoutMinutes }`. Their **plans download the jar into the
  panel cache** (never onto servers) to read its descriptor. Incompatible
  platforms are skipped with a warning; catalog Minecraft versions that do not
  list the server's version are warned about. New files are named
  `<Name>-<version>.jar` in `plugins/` (or `mods/`, or the installed jar's
  folder). A plugin whose jar disappeared after the plan fails its step.
- `plugin-upgrade` and `plugin-install` without `source` (or with
  `source.type` `""` or `auto`, optionally with `source.version`) pick the
  source **per server**, as in "Plugin updates and sources": the remembered
  mapping, then the built-in registry variant for the server's software
  (LuckPerms' Bukkit jar on Paper, its Velocity jar on Velocity, …).
  `plugin` may be the descriptor id (`luckperms`), the plugin name
  (`LuckPerms`) or the registry key. Servers without a known source, or
  whose resolved jar has a different descriptor id, are skipped with a note
  and a plan warning.
- `plugin-update`: see "Plugin updates and sources".
- `restart`: `none` (default; the plan says the running server's files are
  replaced and the change applies on its next restart), `restart`, or
  `when-empty` (polls the query until 0 players, at most
  `whenEmptyTimeoutMinutes`, default 60, then restarts anyway; the log says
  which). Stopping waits up to 2 minutes, then kills.
- Undo moves the backups back, deletes new files, restores variables and
  restarts per policy (`when-empty` restarts without waiting).

## Node addresses

A proxy reaches backends on its own node through `127.0.0.1` and backends on
other nodes through some address of that node. The panel collects, per node:

- the node's **public and private host** (loopback values are ignored: the
  local node's are `127.0.0.1`);
- the **extra addresses** stored for the node (table `network_node_addresses`,
  migration `fugu-network-20261216-node-addresses`): addresses the node is
  reached at from other nodes, such as a WireGuard or LAN address;
- for the panel's **local node**, the addresses of its own network interfaces
  (up, not loopback or link-local; container and VM bridges such as `docker*`,
  `br-*`, `veth*`, `virbr*`, `pelican*` are skipped because the same bridge
  addresses exist on every host);
- the **IPs every host name resolves to** (DNS, 2 s per lookup, answers kept
  5 minutes, failures 1 minute). Proxy entry host names are resolved the same
  way, so `play.example.org:25566` maps when it resolves to a node's IP;
- **learned private addresses**: an unknown RFC 1918, CGNAT (`100.64.0.0/10`)
  or IPv6 ULA address that proxy entries use with at least two different ports,
  when exactly one node runs a (non-proxy) server on every one of those ports.
  Public addresses are never learned this way, since they are often other
  people's servers.

From the mapped entries the inventory also learns **routes**: the host proxies
on node A use for servers on node B. A pair of nodes gets a route only when all
its entries agree on the host.

### Address for new proxy entries

Every place that writes a proxy entry (today: the spin-up registration, both the
`velocity.toml`/`config.yml` entry and `labsvelocity servers register`) asks the
same function, `AddressBook.BackendAddress(proxyNode, targetNode, port)`:

1. `127.0.0.1:<port>` when the proxy runs on the server's node;
2. the route learned from that proxy node's existing entries for the node;
3. the node's first extra address;
4. its private host, then its public host (when not loopback);
5. for the local node without any of the above, an interface address (a public
   IPv4 first). This is a guess: the plan carries a warning asking to set the
   node's addresses.

The register step notes which address and source it used
(`Proxy EU reaches LocalNode at 10.66.66.1:25610 (node address)`).

### Node address API

`GET /api/network/nodes` (`network.view`) lists every node:

```jsonc
[
  {
    "nodeId": 0, "name": "LocalNode", "local": true,
    "publicHost": "127.0.0.1", "privateHost": "127.0.0.1",
    "addresses": ["10.66.66.1"],                 // stored extra addresses, in order
    "known": [                                   // every address that maps to this node
      { "address": "10.66.66.1", "source": "node address" },
      { "address": "152.53.52.102", "source": "interface" }
    ],
    "routes": [ { "fromNodeId": 4, "host": "10.66.66.1" } ]  // hosts proxies on other nodes use for it
  }
]
```

Sources: `public host`, `private host`, `node address` (stored extra),
`interface` (local node), `dns` (a host name resolved to it), `learned`
(private address learned from entries). Routes come from the cached inventory;
an empty list means no proxy on another node points to this node yet.

`PUT /api/network/nodes/:id/addresses` (`network.edit`, `:id` is the node id,
`0` for the local node) replaces the node's extra addresses:

```json
{ "addresses": ["10.66.66.1", "wg-nc1.example.org"] }
```

Addresses are host names or IPs without port or scheme; they are trimmed,
lowercased and deduplicated; loopback, unspecified and multicast addresses are
refused (`400`), at most 16 per node. An empty list removes them. The answer is
the node's entry as above (routes are filled in on the next inventory build).
Unknown node: `404 ErrNetworkNodeNotFound`.

## Spin-up

`POST /api/network/servers` (`network.servers.create` + `server.create`) or the
`spinup` action through `/plan` and `/jobs` (same request, same scopes).

```jsonc
{
  "name": "bedwars01",            // proxy server name, ^[a-z0-9_-]{1,64}$, also the Fugu server name
  "display": "Bedwars 1",         // optional display name
  "node": "eu",                   // optional node name/nickname/id; default: the node of the first proxy
  "port": 25610,                  // optional; default: first free port (see Free ports)
  "blueprintId": 3,               // either a blueprint ...
  "spec": {                       // ... or an inline spec (the spec wins field by field)
    "software": { "type": "paper", "version": "1.21.4", "build": "" },  // paper, folia, purpur, vanilla, fabric
    "java": 21, "memory": 2048, "motd": "Bedwars", "maxPlayers": 50,
    "plugins": [ { "sha256": "<cached artifact>" }, { "url": "https://…/x.jar", "file": "x.jar" } ],
    "files":   [ { "path": "plugins/X/config.yml", "content": "…" } ],
    "patches": [ { "path": "server.properties", "format": "properties", "patches": [ { "path": "pvp", "value": false } ] } ],
    "proxies": ["na"], "access": { "mode": "permission" }, "groups": ["minigames"]
  },
  "proxies": ["na", "eu"],        // proxy ids, names or server ids; default: every proxy
  "register": true,               // default true: register on the proxies
  "try": false,                   // add to the try list
  "forcedHosts": ["bw.example.com"],
  "restartProxies": "none",       // none (default) | restart | when-empty: how a proxy without runtime registration picks it up
  "access": { "mode": "permission", "permission": "beaconlabs.server.bedwars01", "groups": ["default"] },  // open | permission | default
  "groups": ["minigames"],        // network groups to join
  "temporary": { "minutes": 120, "until": null, "teardownWhenEmptyMinutes": 15 }
}
```

Two more optional fields (Fugu 0.2.x):

```jsonc
{
  "inputs": { "paperVersion": "1.21.4", "difficulty": "hard", "pvp": false },  // values for the blueprint's spec.inputs
  "variables": { "greeting": "Welcome!" }                                      // free-form {{ .Vars.<name> }} values
}
```

- `inputs` needs `blueprintId`; inputs without a blueprint are a `400`.
  Each value is checked against the blueprint's declaration (see "Blueprint
  inputs"): an unknown name, a missing required input, a value of the wrong
  type, a number outside `min`/`max` or a select value that is not one of
  the options is a `400` (`ErrInvalidRequest`, message such as
  `unknown inputs: foo` or `input difficulty "brutal" is not one of peaceful, easy, normal, hard`).
  Missing inputs take their default.
- `variables` (`{ name: string }`) are added to the blueprint's `vars` and
  win over them; they are available as `{{ .Vars.<name> }}` in config
  patches and template files. Names match `^[A-Za-z][A-Za-z0-9_]{0,63}$`;
  at most 50 variables, 4 KB per value and 32 KB together; values must be
  UTF-8 text without NUL and without `${fugu-secret:`. Values are inserted
  as text and **never rendered as templates**, so `{{ secret "x" }}` in a
  value stays literal text.
- The plan's create step shows the resolved values as extra changes:
  kind `inputs` with summary `inputs: difficulty=hard, paperVersion=1.21.4, pvp=false (default), …`
  (`(default)` marks values the request did not give) and kind `variables`
  with `variables: greeting` (names only).
- The job stores the request's `inputs` and `variables` on the network
  member (`network_members.spin_up_args`, new column). Member views
  (`GET /`, `GET /members/:serverId`) return them as the optional field
  `spinUp: { inputs?: {…}, variables?: {…} }`, so the UI can prefill a
  re-spin and auto-update renders templated plugin versions with them.

`POST /servers` takes the same body plus `planHash` and `summary` and answers
`202` with the job. The plan (`Sequential`) has these steps:

1. **create** `<name> on <node>, port <port>`: a Fugu server owned by the user
   who started the job, with a generated `minecraft-java` definition
   (variables `version`, `memory`, `ip`, `port`, `javaversion`, `motd`, `eula`;
   install `javadl`, `paperdl`/`mojangdl` (purpur and fabric: the panel
   downloads `server.jar`), `eula.txt` and `server.properties` with
   `online-mode=false` behind a proxy; run `java${javaversion} -Xmx…M -jar
   server.jar nogui`; query `minecraft`). The IP is `127.0.0.1` when every
   proxy is on the same node, else `0.0.0.0`. A network member row is added
   (`role backend`, `createdByNetwork`, `temporaryUntil`, `blueprintId`).
   Default Java: ≤1.16 → 8, 1.17 → 16, 1.18–1.20.4 → 17, 1.20.5–1.21.x → 21,
   26+ → 25. Fabric needs `build` as `<loader>/<installer>`.
2. **install** (the daemon's install, waited for).
3. **write plugins and files** (only with plugins/files/patches): plugins come
   from the artifact cache (`sha256`) or are fetched into it (`url`).
4. **configure proxy forwarding** (`modern`, `legacy`, `none`): the proxy's
   `forwarding-secret-file` is read and written to `config/paper-global.yml`
   `proxies.velocity` (Paper keeps the keys on its first start), legacy sets
   `settings.bungeecord` in `spigot.yml`, Fabric gets FabricProxy-Lite's toml.
5. **start and wait until it answers** (status ping, up to 5 minutes).
6. **register on `<proxy>`** for every selected proxy (default: all of them),
   with the address that proxy uses for the server's node (see "Address for new
   proxy entries"): the `velocity.toml` `[servers]` entry
   (plus `try` / `[forced-hosts]`) as a line-level edit that keeps comments and
   layout (the plan shows the diff), then
   `labsvelocity servers register <name> <host:port>` when the proxy runs
   BeaconLabsVelocity 1.9.0+ (`runtimeRegister`) and is running. Otherwise
   `restartProxies` decides: `none` notes "joinable after the proxy restarts",
   `restart` restarts the proxy (stop, wait, start, wait until it answers),
   `when-empty` waits until the proxy has no players (at most an hour) first.
   BungeeCord/Waterfall proxies get their `config.yml` entry.
   Proxies linked by BeaconLabsVelocity over Redis still keep their own server
   lists (its cross-proxy channel carries players, transfers and chat, not
   servers), so every proxy gets its own entry and runtime register command.
   PufferLinkV only reads `/api/servers` and pings the proxy's registered
   servers; it needs nothing extra.
7. **access** steps (see Access), when `access` is given.
8. **add to groups**.

Rolling back a spin-up job undoes the steps newest first: groups, access,
unregister (runtime and velocity.toml), and finally stop and delete the server.

## Adding a server to proxies

Action `proxy-register` adds servers that already exist to proxies' server
lists, with the same step a spin-up uses (velocity.toml or config.yml, then
`labsvelocity servers register` when BeaconLabsVelocity 1.9.0+ runs, else
the restart policy). In the UI: a server's detail sheet → **Add to proxy**,
or its row menu → **Add to proxy…**.

```jsonc
{ "selector": { "servers": ["event001"] },
  "proxies": ["Proxy NA"],      // server ids or names; empty: every proxy
  "name": "event",              // key in the server list (one server only)
  "try": false,                 // also add it to the try list
  "restartProxies": "when-empty" } // none (default), restart, when-empty
```

Without `name` the server's proxy name is used, else one made from its name
(`Build Event` → `build-event`). Proxies the server is already on are
skipped with a warning, proxies themselves are left out, and a name already
used for another server on a proxy is refused (`400`). The address is picked
like a spin-up's (node addresses, loopback on the same node). Each step can
be rolled back (the entry is removed again, runtime unregister included).
The server must accept the proxy's forwarding (Paper: `proxies.velocity` in
`config/paper-global.yml`); the plan says so for modern forwarding.

## Free ports

`GET /api/network/ports?node=<ref>&count=10` (`network.view`, count ≤ 200,
node defaults to the node of the first proxy):

```json
{ "nodeId": 0, "nodeName": "LocalNode", "range": "25600-25799", "ports": [25600, 25601], "used": 3 }
```

A port is used when a server record on the node has it, any definition
variable whose name contains `port` on the node has it, any proxy entry
points at it, or a running spin-up reserved it.

## Teardown

Action `teardown` (`network.servers.create` + `server.delete` on top of
`network.edit`):

```json
{ "servers": ["bedwars01"], "groups": ["minigames"], "match": { "software": ["paper"] }, "force": false }
```

Per server: runtime unregister (`labsvelocity servers unregister <name>`),
velocity.toml entry, try and forced-hosts entries removed (diff in the plan),
guard rule removed (and `serverguard reload`), stop (kill after 2 minutes,
then wait until the process is gone), delete, member row and group
membership removed. Proxies are always refused. Servers the network did not
create are refused unless `force` is true; the plan then carries a loud
`WARNING: this server was NOT created by the network`. Teardown cannot be
rolled back.

## Bulk power

Action `power` (`network.edit`):

```json
{ "servers": ["lobby"], "groups": [], "action": "restart", "whenEmpty": true, "whenEmptyMinutes": 60,
  "sequential": true, "delaySeconds": 30, "wait": true }
```

`action` is `start`, `stop`, `restart` or `kill`. Servers already in the
wanted state are skipped. `restart` is stop (waiting until the process is gone,
killing it after 2 minutes) and start, so `wait` (default: `sequential`)
really waits for the new process to answer the status ping. `whenEmpty`
(restart and stop) waits until the server has no players, at most
`whenEmptyMinutes`, then goes on. `delaySeconds` (0–3600) waits between
servers (not after the last). A rolling restart is `sequential` + `whenEmpty`
+ `delaySeconds`.

## Temporary servers

A server the network created (`createdByNetwork`) is temporary when it has a
**lifetime** (`temporaryUntil`), an **empty timeout**
(`teardownWhenEmptyMinutes`) or both. Either one alone is enough; with both,
whichever comes first tears it down.

A ticker in the panel (started with `fugu run` when `panel.network.enable` is
on, stopped on shutdown) checks every minute: a member with
`temporaryUntil` in the past, or a running member that has been empty for
`teardownWhenEmptyMinutes`, gets a `teardown` job with the summary
`automatic teardown: …` (created by user 0, audit action
`network.temporary.teardown` as a system action with `reason` `expired` or
`empty`). It does not start a second job while one for the server is
pending. Empty time is counted in memory, so it starts again after a panel
restart. Members whose teardown is paused are skipped (and not counted).

Races with the user are settled per server:

- an automatic teardown step reads the stored state again right before it
  touches anything. When the teardown was cancelled or paused, the lifetime
  extended, the empty timeout turned off or (for `empty`) a player joined
  meanwhile, the step ends as `skipped` with a message such as
  `not torn down: the teardown was cancelled meanwhile`, and the server stays;
- once a teardown step started deleting (`temporary.tearingDown: true`),
  changes and cancels answer `409 ErrNetworkTeardownRunning`.

To share a temporary server, use **Share access…** in its countdown menu
(see `server-access.md`); the classic server list marks temporary servers.

### Spin-up request

`temporary` in a spin-up request (or blueprint default):

```jsonc
{ "minutes": 120,                  // lifetime from the job start, or
  "until": "2026-12-20T18:00:00Z", // an absolute end
  "teardownWhenEmptyMinutes": 15,  // empty timeout
  "preset": "4h-or-empty-30m" }    // fills the values not given
```

At least one of lifetime and empty timeout is required (`400` otherwise);
minutes are 0–525600. A blueprint with `temporary.enabled` but neither a
duration nor an empty timeout no longer makes servers temporary.

### Presets

`GET /api/network/temporary/presets` (`network.view`) for a dropdown:

```json
[ { "id": "empty-15m", "label": "When empty for 15 minutes", "emptyMinutes": 15 },
  { "id": "1h", "label": "After 1 hour", "durationMinutes": 60 },
  { "id": "4h-or-empty-30m", "label": "After 4 hours, or when empty for 30 minutes",
    "durationMinutes": 240, "emptyMinutes": 30 } ]
```

Built in: `empty-15m`, `empty-1h`, `1h`, `4h`, `4h-or-empty-30m`, `24h`,
`24h-or-empty-1h`, `7d`. `durationMinutes` / `emptyMinutes` are left out
when not part of the preset.

### State on members

Members (`GET /api/network`, `GET /api/network/members/:id`) carry
`temporary` when they are temporary (the old `temporaryUntil` and
`teardownWhenEmptyMinutes` fields stay). It is read from the database on
every request, so changes and the empty counter show at once even while the
inventory snapshot is older:

```jsonc
"temporary": {
  "expiresAt": "2026-12-20T18:00:00Z", // lifetime end (absent: none)
  "emptyMinutes": 15,                   // empty timeout (absent: off)
  "emptySince": "2026-12-20T16:02:00Z", // running and empty since (absent: players online, stopped, paused or not counted yet)
  "paused": true,                       // teardown cancelled, values kept for re-arming
  "teardownAt": "2026-12-20T16:17:00Z", // earliest teardown as things stand (absent when paused or unknown)
  "tearingDown": true                   // a teardown job deletes it right now
}
```

Filter temporary servers with `member.temporary != null`; count down to
`teardownAt`.

`GET /api/network/temporary` (`network.view`) lists only temporary servers,
from the database without asking any node (fast, soonest `teardownAt`
first): `[{ serverId, name, proxyName, nodeId, temporary }]`.

### Changing a running temporary server

All need `network.servers.create`. `:serverId` is a server id (or a member's
slug, proxy name or name). They answer
`{ serverId, temporary, before }` (`temporary` is `null` once the server is
permanent). `409 ErrNetworkNotTemporary` for servers the network did not
create (or, for cancel, that are not temporary), `409
ErrNetworkTeardownRunning` while it is being deleted, `400` for invalid
values.

| Method | Path | Body | Does |
| --- | --- | --- | --- |
| PUT | `/temporary/:serverId` | `TemporaryUpdate` | extend or change lifetime and empty timeout (makes a permanent network server temporary again); a paused teardown stays paused |
| POST | `/temporary/:serverId/cancel` | `{ permanent?: bool }` | `permanent: false` (default) pauses the teardown, keeping the values; `true` clears lifetime and empty timeout (the server stays for good) |
| POST | `/temporary/:serverId/resume` | `TemporaryUpdate` (optional) | re-arms a paused teardown; values are required when the server was made permanent or its lifetime ended while paused |
| POST | `/temporary/:serverId/teardown` | none | tears it down now: a `teardown` job (`202` with the job; also needs `server.delete`) |

`TemporaryUpdate` (omitted fields stay; `preset` first, explicit fields win):

```jsonc
{ "preset": "4h",              // a preset id: lifetime from now and empty timeout
  "expiresAt": "2026-12-21T00:00:00Z", // new end (future), or
  "durationMinutes": 120,      // end = now + minutes; 0 removes the lifetime, or
  "extendMinutes": 30,         // end = current end (or now, when none or over) + minutes
  "emptyMinutes": 10 }         // empty timeout; 0 turns it off
```

Only one of `expiresAt`, `durationMinutes` and `extendMinutes` per request.
A change that would leave neither lifetime nor empty timeout is refused
(use cancel with `permanent`).

## Access (BeaconLabs server guard + LuckPerms)

`GET /api/network/access` (`network.view`) takes the proxy list from the
inventory cache (`network.CachedInventory`, so it answers at once after the
first build) and reads `servers.yml` and LuckPerms of every proxy in parallel:

```jsonc
{
  "proxies": [ { "serverId": "a1b2", "name": "Proxy NA", "software": "velocity", "running": true,
                 "beaconlabs": true, "guardDefault": "BLOCK",
                 "guardFile": "plugins/beaconlabsvelocity/servers.yml",
                 "luckperms": "mariadb", "luckpermsReadable": true,
                 "luckpermsSource": "MariaDB database luckperms on localhost:3306",
                 "luckpermsContext": "global and server=proxy",
                 "notes": [], "error": "" },
               { "serverId": "e5f6", "name": "Proxy EU", "luckperms": "mariadb", "luckpermsReadable": false,
                 "notes": ["LuckPerms uses MariaDB at localhost, which is the proxy's node nc-eu; the panel runs on another node …"] } ],
  "entries": [ { "name": "survival", "serverId": "c3d4",
                 "rule": "permission",              // always-allowed | permission | default
                 "permission": "beaconlabs.server.survival",
                 "effective": "permission",         // what applies on the first proxy: allowed | permission | blocked
                 "groups": ["vip"],                 // groups that set the permission themselves (editable)
                 "inheritedGroups": ["admin", "vip+"], // groups that get it through parents (group.<name>) or wildcards
                 "groupsKnown": true,               // false: LuckPerms storage could not be read
                 "proxies": ["a1b2"], "rules": { "e5f6": "default" } } ],  // rules: proxies that disagree
  "luckpermsProxy": "a1b2",                         // whose LuckPerms the entries show
  "luckpermsGroups": ["admin", "default", "vip", "vip+"],  // every group there (for pickers)
  "inventoryAt": "2026-12-16T10:00:00Z",
  "notes": []
}
```

LuckPerms storage that Fugu reads:

- `yaml` / `json`: the group files in `plugins/luckperms/<storage>-storage/groups`
  (permissions, `parents`, `context`, `expiry`).
- `MySQL`, `MariaDB`, `PostgreSQL`: the `<table-prefix>groups` and
  `<table-prefix>group_permissions` tables (prefix from `data.table-prefix`,
  default `luckperms_`), with `data.address` (default ports 3306 / 5432),
  `data.database`, `data.username` and `data.password` of the proxy's
  `config.yml` (`split-storage.methods.group` wins when split storage is on).
  Fugu runs two read-only `SELECT`s over one connection that is closed right
  after (3 s connect, 5 s query timeout). A loopback `data.address`
  (`localhost`, `127.0.0.1`) is the proxy's own machine: Fugu connects only
  when the proxy runs on the panel's node and not in Docker; otherwise the
  proxy gets a note and another proxy that shares the database is used. A
  real host name is connected to from the panel. When that host is an
  address of the panel's own machine (a local interface address, directly
  or through DNS, or an address of the panel's node), Fugu connects to
  `127.0.0.1` first and to the configured host only when that fails: a
  server often cannot reach its own public IP. When it is an address of the
  proxy's node on another node, that node's private and extra addresses
  (Node addresses) are tried first. `luckpermsSource` then ends with
  `(connected through 127.0.0.1:3306)`; when every address fails the note
  names each try, e.g. `could not read LuckPerms groups from MariaDB
  database luckperms on 152.53.52.102:3306: … (tried 127.0.0.1:3306
  (152.53.52.102 is an address of the panel's own node) first: …)`.
  Proxies whose config points at the same database (same driver, host after
  this mapping, port, database, table prefix and credentials; `localhost` on
  the panel's node and the node's public IP count as the same host) read it
  once per request; contexts are applied per proxy afterwards.
- Others (`h2`, `sqlite`, `mongodb`): groups are unknown (`groupsKnown: false`).

Only nodes that apply to every player on the proxy count: server `global` or
the proxy's LuckPerms `server:` name, world `global` (on a proxy the world is
the backend server), no other contexts, not expired. `luckpermsContext` says
which. `groups` are direct `true` nodes; `inheritedGroups` resolve like
LuckPerms (own nodes first, then parents depth first; an exact node beats a
wildcard, `beaconlabs.server.*` beats `beaconlabs.*` beats `*`). Entries show
the LuckPerms of the best proxy (readable storage, with BeaconLabsVelocity,
first in the list).

Action `access-apply` (`network.edit`):

```json
{ "entries": [ { "name": "survival", "mode": "permission", "permission": "beaconlabs.server.survival",
                 "groups": ["vip", "vip+"], "exactGroups": true } ],
  "proxies": ["na"], "luckpermsProxy": "na" }
```

`mode` is `open` (in `always-allowed`), `permission` (a `permissions:`
entry) or `default` (no rule: the guard's `default-action` applies). Without
`permission`, permission mode keeps the name's current permission from
`servers.yml` (`bw1: beaconlabs.server.bw` stays) and only falls back to
`beaconlabs.server.<name>` for new names. `groups` are only used in
permission mode; in `open`/`default` they are ignored with a plan warning.
Group names are lower-cased and must exist when the storage is readable.

One step per BeaconLabsVelocity proxy (default: all of them) patches
`servers.yml` (comments kept; the plan shows the diff) and sends
`serverguard reload` when the proxy runs. Undoing a guard step restores the
whole previous `servers.yml`.

One LuckPerms step on `luckpermsProxy` (default: the best proxy with
LuckPerms: running, readable storage, with BeaconLabsVelocity) changes groups
through LuckPerms itself, so it writes its storage and syncs the other proxies:

- each listed group that does not already set the permission gets
  `lpv group <group> permission set <permission> true` (`lpb` on
  BungeeCord/Waterfall); with `exactGroups`, groups that set it and are not
  listed get `… permission unset <permission>` (needs readable storage,
  otherwise a warning); then `lpv networksync`;
- every command waits for LuckPerms' reply (`… in context global.`) and fails
  on `could not be found`;
- the undo reverts each change (`unset`, or `set … false` when the group had
  it set to false before);
- a stopped proxy with yaml/json storage gets its group files edited instead
  (global context only); with database storage the step fails with
  "start the proxy and run the job again", Fugu never writes the LuckPerms
  database.

`go test ./network -run TestReadLuckPermsRealDatabases` reads real servers
when `FUGU_TEST_LP_MARIADB` / `FUGU_TEST_LP_POSTGRES` name a `host:port` with
user `lp`, password `lp` and database `luckperms`; it is skipped otherwise.

## End-to-end test

`make test-network-e2e` (or `test/e2e/network/run.sh`) builds fugu, starts
panel + daemon in `eclipse-temurin:25-jdk`, creates a real Velocity proxy
(`VELOCITY_VERSION`, default 4.4.1) and spins up a real Paper server
(`PAPER_VERSION`, default 1.21.4) from fill.papermc.io through
`POST /api/network/servers`. It checks the forwarding secret in
`paper-global.yml`, `online-mode=false`, the velocity.toml entry, a status
ping of the backend and through the proxy (ping passthrough after the proxy
restart), runs a bulk restart and tears the server down again. With
`BLV_JAR=/path/to/beaconlabsvelocity-1.9.0.jar` the proxy gets
BeaconLabsVelocity and the server is registered at runtime instead
(`labsvelocity servers register/list/unregister`). Needs Docker and internet
access; takes about 1.5 minutes. `E2E_KEEP=1` keeps the container.

## Software and plugin catalog

Providers (panel side, cached, with checksums):

| Kind | Source |
| --- | --- |
| Paper, Folia, Velocity, Waterfall | PaperMC fill API v3 (`https://fill.papermc.io/v3/projects/<p>/versions/<v>/builds`) with sha256 |
| Purpur | `https://api.purpurmc.org/v2/purpur/<v>/<build>` with md5 |
| ASP (AdvancedSlimePaper) | InfernalSuite build API (`https://api.infernalsuite.com/v1/projects/asp/mcVersion/<v>`) with sha256; builds of `main` and `develop` are stable, `dev/`, `ver/` and `mc/` branches previews, pull requests and feature branches are left out. A build is the first 8 characters of its id. |
| Fabric | `https://meta.fabricmc.net/v2/versions/loader/<mc>/<loader>/<installer>/server/jar` |
| Vanilla | Mojang piston meta with sha1 |
| NanoLimbo | GitHub releases `Nan1t/NanoLimbo` |
| Plugins | Modrinth API v2 (sha512), Hangar API v1 (sha256), GitHub releases (repo + asset pattern), InfernalSuite builds (`source: infernalsuite`, `id: asp`: the ASP plugin of the server's Minecraft version), direct URL |
| Any | Uploaded jar |

**Builds without a version number.** ASP builds carry no number and the ASP
plugin is versioned by commit, so the network reads the sha256 of every jar it
inspects (`plugins[].sha256`, `jarSha256` on a detection; cached with the
descriptor, older cache rows are read once more). A server jar whose sha256 is
a known build shows that build (`update.installedBuild`) and is current when it
is the latest; a jar in no build list is offered the latest build. A plugin whose
installed and newest jars are the same file is current, and a plugin versioned
by commit (`IsCommitVersion`) is updated whenever the newest jar differs.

Downloads land in the panel artifact cache (`<data>/network-artifacts/<sha256>`),
verified, then are written to servers through the daemon file API. An uploaded
jar is inspected (plugin descriptor, or server software by manifest) so the UI
can say what it is.

**GitHub releases** (`source: github`, `id: owner/repo`):

- The version is the release tag without a leading `v` (`v1.4.0` → `1.4.0`);
  `version: "1.4.0"` matches the tag `1.4.0` or `v1.4.0`. Releases are
  ordered by publish date, newest first.
- `asset` is a regular expression (Go syntax) matched against the asset
  file names, e.g. `^BeaconLabsCore-.*\.jar$`. Without it the first `.jar`
  asset is used. The first matching asset is downloaded.
- Prereleases (and drafts) are skipped for `latest` and auto-update unless
  the plugin, mapping or registry entry sets `prerelease: true`; a pinned
  `version` may name a prerelease tag. On Modrinth and Hangar, `prerelease:
  true` lets beta builds count (alpha builds never do): FancyHolograms and
  FancyNpcs only publish betas.
- Minecraft compatibility: GitHub releases carry no Minecraft or platform
  metadata, so a GitHub release counts as compatible with every Minecraft
  version (`gameVersions` is empty). The platform comes from the asset
  pattern (`Bukkit\.jar$` vs `Fabric\.jar$`) and from the registry
  variant. Auto-update and `plugin-update` still never cross a major
  version without `allowMajor`, which is the main guard for GitHub plugins.
  Modrinth and Hangar releases are filtered by their listed game versions.
- Rate limits: without a token GitHub allows 60 API requests an hour per IP.
  Set `panel.network.githubToken` (config key, default empty, also
  `PUFFER_PANEL_NETWORK_GITHUBTOKEN` / `FUGU_PANEL_NETWORK_GITHUBTOKEN`, a
  secret settings entry under the network group) to a token without any
  scopes (public repositories) to get 5000 an hour. It is sent as
  `Authorization: Bearer …` to `api.github.com` only.

**Catalog HTTP cache** (all providers): answers are cached for 10 minutes
per URL. After that the panel revalidates with `If-None-Match` (ETag);
a `304` renews the entry without counting against GitHub's limit. When a host
answers `429`, or `403` with `X-RateLimit-Remaining: 0` or `Retry-After`,
the panel stops calling that host until `Retry-After` seconds, else
`X-RateLimit-Reset`, else one minute have passed, and serves the stale cached
answer meanwhile. Without a cached answer the call fails with
`ErrNetworkCatalogRateLimited` (HTTP `429` on the catalog and plugin routes;
the message suggests setting `panel.network.githubToken`).

Software upgrade step per server: if running and policy is `restart`, announce
in console, stop and wait; move the current jar to
`.fugu/previous/<jar>.<timestamp>`; write the new jar under the jar name the
run command uses; for Paper/Purpur clear nothing else; set the template
`version` variable when the server has one; start again if it was running.

Plugin upgrade step: find the installed jar by plugin id (not by file name),
move it to `.fugu/previous/<timestamp>/plugins/`, write the new jar (keeping a stable file
name pattern `<Name>-<version>.jar`), then restart per policy. Installing a
plugin that is not present and removing one are the same job type.

Restart policies: `none` (takes effect on next restart), `restart` (stop,
replace, start), `when-empty` (wait until the query reports 0 players, max 1 h).

## Config sets and key files

A config set picks members with a `selector` and changes files on each of
them. Each file is patched key by key, rendered from a template, or written
raw:

```json
{
  "name": "tab-bridge",
  "description": "server name for TAB",
  "selector": { "groups": ["paper"], "servers": ["lobby"], "match": { "software": ["paper"], "role": ["backend"], "node": ["nc1"], "name": "surv*" } },
  "vars": { "motd": "Welcome" },
  "serverVars": { "lobby": { "motd": "Hub" } },
  "files": [
    { "path": "server.properties", "patches": [
      { "op": "set", "path": "motd", "value": "{{ .Vars.motd }}" },
      { "op": "set", "path": "max-players", "value": 50 } ] },
    { "path": "plugins/TAB-Bridge/config.yml", "patches": [
      { "op": "set", "path": "server-name", "value": "{{ .Server.ProxyName }}" } ] },
    { "path": "plugins/Foo/forward.secret", "raw": "{{ secret \"forwarding\" }}" },
    { "path": "settings.yml", "format": "yaml", "template": "name: {{ .Server.Name }}\n" }
  ]
}
```

### Patch engine

`network.PatchFile(format, content, patches)` edits a file and returns the
new bytes. A patch list that changes nothing returns the input bytes
unchanged. Formats:

| Format | Files (guessed from the path) | Key syntax |
| --- | --- | --- |
| properties | `*.properties`, `eula.txt` | `motd` (the whole key, dots included) |
| yaml | `*.yml`, `*.yaml` | `proxies.velocity.secret`, `list[0].name` |
| toml | `*.toml` | `servers.lobby`, `forced-hosts."a.b.c"` |
| json | `*.json`, `*.mcmeta` | `a.b[2]` |

Path segments are separated by dots. Write `\.` or quote a segment for a
literal dot, and use `[n]` for list indexes.

Operations:
- `set` creates or replaces a value. Setting a map onto an existing map only
  touches the children that differ. A new scalar keeps the type of the old
  one: `"20"` stays a number when the file has a number there.
- `unset` removes a key or list item.
- `append` adds to a list (and creates the list if needed).
- `remove` drops list items equal to the value.

The engine edits text, not a re-encoded tree. Comments, key order, quoting
style, indentation and line endings stay as they were, and only the touched
lines change. After every edit it decodes the result and compares it with
the expected tree. If they differ, the edit is refused, so a file is never
written in a state that means something else. YAML falls back to a node
re-encode when a line edit cannot be verified (anchors, flow styles), at
the cost of formatting in that block. JSON keeps the file's indentation;
non-ASCII in properties is written as `\uXXXX`.

Limits: TOML arrays of tables (`[[x]]`) cannot be edited and are refused.
YAML files with duplicate keys and invalid files in any format are refused.

### Templates and variables

Patch values, `template` and `raw` are Go `text/template`s with
`missingkey=error`:

| Name | Value |
| --- | --- |
| `.Server.ID`, `.Server.Name`, `.Server.IP`, `.Server.Port`, `.Server.Node`, `.Server.NodeID`, `.Server.ProxyName` | the target server |
| `.Member.ProxyName`, `.Member.Role`, `.Member.Software`, `.Member.Version`, `.Member.Groups` | its network member |
| `.Group.Names`, `.Group.Vars` | its groups and their merged variables |
| `.Vars.<name>` | set `vars`, then group vars (groups in name order), then `serverVars`. The last one wins |

Functions: `secret "name"`, `lower`, `upper`, `trim`, `replace old new s`,
`join sep list`, `quote`, `default fallback value`. Variable values are not
rendered again, so a variable cannot hold a template. Previews and plans
show secrets as `<secret:name>`. Only the job writes the real value.

### Secrets

Secrets are encrypted with the backup secret key (`panel.backups.secretKey`)
and are never returned by the API or written to exports. Names use letters,
digits, `.`, `_` and `-` (at most 100). Values are at most 16 KB.

### Applying

`POST /configsets/:id/preview` (`{ servers?: [ids], spec? }`, where `spec`
previews an unsaved set) renders every target without writing anything:
`{ servers: [{ serverId, name, files: [{ path, format, exists, changed, before, after, truncated, error }] }], warnings }`.

The `config-apply` action (`POST /plan` and `/jobs` with
`{ "action": "config-apply", "request": { "configSet": "tab-bridge" | id, "selector"?, "restart": "none" | "restart" } }`,
or `"spec"` instead of `"configSet"`) makes one step per server.
Up-to-date servers and servers whose files fail to render are skipped, with
a note. Before writing, the job checks that each file still has the hash
the plan saw; a file edited in the meantime fails the step. It keeps the
old file as `.fugu/previous/<yyyymmdd-hhmmss>-job<id>/<path>` and restarts
running servers when `restart` is `restart`.

Rollback restores the backup, or deletes the file if the job created it. If
the file changed again after the job, rollback first keeps the current copy
as `<path>.fugu-undo`. It restarts the server if the job did.

### Key files

`GET /keyfiles/:serverId` lists the known config files that exist on a
server, each with an editor field list: `[{ path, label, format, size, modified, fields }]`.
Known files:
- `server.properties`, `eula.txt`
- `bukkit.yml`, `spigot.yml`
- `config/paper-global.yml`, `config/paper-world-defaults.yml`
- `velocity.toml` and Bungee `config.yml`
- the BeaconLabs `servers.yml` and `config.yml` (and any `*.yml` in that folder)
- LuckPerms `config.yml`
- NanoLimbo `settings.yml`

`GET /files/:serverId?path=` reads one file:
`{ path, format, exists, raw, tree, editor: [{ key, label, type, options, exclude, secret, help, value }], error? }`.
The editor `type` is one of `string`, `text`, `int`, `bool`, `enum`, `list`
or `map`. `PUT /files/:serverId?path=` takes `{ raw }` or `{ patches, format? }`.
It refuses content that does not parse, keeps the previous file under
`.fugu/previous/`, and answers the new view with `backup` set. Paths are
relative to the server folder; `..` and absolute paths are refused.

Both reads need `network.edit`, not `network.view`: the raw content of these
files holds passwords (database credentials in the BeaconLabs `config.yml`,
the Velocity forwarding secret), so viewers of the network screen cannot read them.

### Blueprints

A blueprint is a reusable server recipe that spin-up uses
(`network.LoadBlueprint(db, id)` returns the `BlueprintSpec` and its files):

```json
{
  "name": "minigame",
  "display": "Minigame",
  "description": "temporary minigame server",
  "spec": {
    "software": { "type": "paper", "version": "26.3", "build": "", "artifact": "" },
    "java": 25, "memory": 2048, "role": "backend",
    "plugins": [
      { "source": "modrinth", "id": "luckperms", "version": "latest" },
      { "source": "url", "url": "https://...", "sha256": "..." },
      { "source": "artifact", "sha256": "...", "file": "LuckPerms.jar", "name": "LuckPerms" },
      { "source": "copy", "from": "lobby", "file": "plugins/Foo.jar", "sha256": "..." }
    ],
    "config": [ { "path": "server.properties", "patches": [ { "op": "set", "path": "motd", "value": "{{ .Server.Name }}" } ] } ],
    "proxy": { "register": ["na", "eu"], "namePattern": "mg-{n}", "try": true, "forcedHosts": ["mg.example.com"] },
    "access": { "mode": "permission", "permission": "beaconlabs.server.mg", "groups": ["staff"] },
    "groups": ["minigames"],
    "temporary": { "enabled": true, "duration": "4h", "teardownWhenEmptyMinutes": 10 },
    "node": "nc1",
    "vars": { "motd": "Have fun" }
  },
  "files": [ { "path": "plugins/Foo/config.yml", "template": true, "content": "name: {{ .Server.Name }}\n" } ]
}
```

Plugin sources are `modrinth`, `hangar`, `github`, `url`, `artifact` and
`copy`. Access modes are `open`, `permission`, `always` and `blocked`. A
file's `content` is text, or base64 with `"encoding": "base64"`. A blueprint
holds at most 200 files and 32 MB. A `PUT` without `files` keeps the stored
files.

`POST /blueprints/:id/import` (`{ server, files: [paths], plugins: [ids or file names], template? }`)
copies files and plugins from an existing server into the blueprint. A
plugin with a known download source (a remembered mapping or the built-in
registry, see below) is added as that source (`modrinth`, `hangar` or
`github`) on latest with `autoUpdate: true`, so new servers download it
instead of copying the server's jar. Other jars go into the artifact cache
(`source: artifact`). If the cache refuses a jar, the blueprint gets a
`copy` reference pinned by sha256 instead, with a warning. An entry of the
same plugin from another source (a jar copied before its source was known)
is replaced. The answer is `{ files, plugins, warnings, blueprint }`.

**Secrets in blueprint templates.** Blueprint file contents and config patch
values may use `{{ secret "name" }}`. Spin-up checks at plan time that the
secret exists (otherwise the plan fails with
`secret "name" is not set (PUT /api/network/secrets/name)`), but the plan and
the job only store the placeholder `${fugu-secret:name}`. The job step that
writes files and patches replaces the placeholder with the real value just
before writing, so secret values never show up in plans, job logs or job
records.

### Blueprint inputs

A blueprint can declare inputs that spin-up asks for (Fugu 0.2.x, optional
field `spec.inputs`):

```jsonc
{
  "spec": {
    "software": { "type": "paper", "version": "{{ .Inputs.paperVersion }}" },
    "inputs": [
      { "name": "paperVersion", "label": "Paper version", "type": "version", "default": "latest",
        "versionOf": "software" },
      { "name": "coreVersion", "label": "BeaconLabsCore version", "type": "version", "default": "latest",
        "versionOf": "plugin:github:TheBeaconCrafter/BeaconLabsCore" },
      { "name": "difficulty", "type": "select", "options": ["peaceful", "easy", "normal", "hard"], "default": "easy" },
      { "name": "pvp", "type": "bool", "default": true },
      { "name": "viewDistance", "type": "number", "default": 10, "min": 2, "max": 32 },
      { "name": "motd", "type": "string", "required": true, "description": "Shown in the server list" }
    ],
    "plugins": [
      { "source": "github", "id": "TheBeaconCrafter/BeaconLabsCore", "asset": "^BeaconLabsCore-.*\\.jar$",
        "version": "{{ .Inputs.coreVersion }}", "autoUpdate": true }
    ],
    "config": [ { "path": "server.properties", "patches": [
      { "op": "set", "path": "difficulty", "value": "{{ .Inputs.difficulty }}" },
      { "op": "set", "path": "pvp", "value": "{{ .Inputs.pvp }}" } ] } ]
  }
}
```

`BlueprintInput` fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `name` | string, required | `^[A-Za-z][A-Za-z0-9_]{0,63}$`, unique; used as `{{ .Inputs.<name> }}` and as the key in the spin-up `inputs` |
| `label` | string | UI label (≤ 200 chars) |
| `type` | `string` \| `version` \| `select` \| `bool` \| `number` | value type |
| `default` | string, bool or number | value when the request leaves it out; checked like a request value |
| `options` | string[] | `select` only, 1–200 options of 1–200 chars |
| `required` | bool | the request must give it (a `string` must not be empty) unless there is a default |
| `description` | string | help text (≤ 1000 chars) |
| `min`, `max` | number | `number` only |
| `versionOf` | string | UI hint for version pickers: `software` (the blueprint's software type) or `plugin:<source>:<id>`; the backend ignores it |

Values: `string` and `select` are strings (≤ 4 KB, UTF-8, no NUL, no
`${fugu-secret:`); `version` is `latest` (also for an empty value) or
`^[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$` without `..`; `bool` is `true`/`false`
(also as the strings `"true"`/`"false"`); `number` is a JSON number (or a
numeric string) within `min`/`max`, rendered without a trailing `.0`.
Without a default and not required: `version` → `latest`, `bool` → `false`,
`number` → `0`, `select` → the first option, `string` → `""`. At most 50 inputs.

Where inputs (and `.Vars`) can be used: `software.version`,
`software.build`, plugin `version` (catalog sources only: `modrinth`,
`hangar`, `github`, `auto`), config patch values and template files
(`"template": true`). Inputs are values, not templates: a value containing
`{{ … }}` is inserted literally. Saving a blueprint checks that the
templates parse; spin-up checks that the rendered plugin version is
`latest`, empty or a version. A plugin whose version is a template counts
as tracked for auto-update only while its rendered value is empty or
`latest` for that server (rendered with the inputs stored on the member;
servers without stored inputs use the defaults).

`GET /blueprints`, `GET /blueprints/:id` and `GET /blueprint-templates`
return `spec.inputs` as declared.

**Plugin source `auto`** (`{ "source": "auto", "id": "luckperms" }`): `id`
is a registry key (see "Plugin updates and sources"); spin-up and
auto-update pick the remembered mapping or the registry variant for the
server's software. `id` must match `^[a-z0-9][a-z0-9_.-]{0,99}$`.

**`prerelease`** (bool, catalog sources only): allow prerelease releases for
`latest` and auto-update of this plugin.

### Built-in blueprint templates

Fugu ships ready-made blueprints that can be copied into the database. They
are embedded in the binary (`network/blueprint_templates/*.json`) and never
change stored blueprints.

`GET /api/network/blueprint-templates` (`network.view`) →

```jsonc
[
  {
    "id": "paper-velocity-backend",          // stable template id
    "name": "paper-backend",                  // default blueprint name
    "display": "Paper backend behind Velocity",
    "description": "…",
    "secrets": ["velocity-forwarding-secret"], // network secrets the template references; set them first
    "notes": ["…"],                           // optional hints for the UI
    "spec": { /* BlueprintSpec, same shape as a blueprint's spec */ },
    "files": [ /* optional, same shape as blueprint files */ ]
  }
]
```

`POST /api/network/blueprint-templates/:id` (`network.edit`), body optional:
`{ "name"?: "…", "display"?: "…" }` (defaults: the template's name and
display). Creates a normal blueprint and answers `201` with the
`BlueprintView` (the same shape `GET /blueprints/:id` returns). An unknown
template id is `404` `ErrNetworkBlueprintTemplateNotFound`; a name that is
already taken or invalid is `400`. The template's secrets do not have to exist
to create the blueprint, only to spin up servers from it.

`paper-velocity-backend` is a Paper server for a Velocity network with modern
forwarding: latest stable Paper, `role backend`, `autoUpdate` on for its
catalog plugins (LuckPerms and PlaceholderAPI from Modrinth, TAB-Bridge from
GitHub `NEZNAMY/TAB-Bridge`), `server.properties` with `online-mode=false`,
`prevent-proxy-connections=false`, `enable-status=true` and view/simulation
distance 10, `config/paper-global.yml` `proxies.velocity` enabled with
`online-mode: true` and `secret: {{ secret "velocity-forwarding-secret" }}`,
`spigot.yml` `settings.bungeecord: false` and `bukkit.yml`
`settings.update-folder: update`. Set the secret to the proxy's `forwarding.secret` content with
`PUT /api/network/secrets/velocity-forwarding-secret` before spinning up.

Its inputs: `paperVersion` (version, default `latest`), `difficulty`
(select peaceful/easy/normal/hard, default `easy`), `gamemode` (select
survival/creative/adventure/spectator, default `survival`), `pvp` (bool,
default `true`), `viewDistance` and `simulationDistance` (number 2–32,
default 10), used in `server.properties`.

`beaconlabs-paper-backend` (default name `beaconlabs-backend`) is the same
Paper backend for a BeaconLabsVelocity network: the inputs above plus
`beaconlabsCoreVersion` and `beaconlabsVelocityLinkVersion` (version,
default `latest`), and the plugins LuckPerms, PlaceholderAPI and TAB-Bridge
(`source: auto`) and `TheBeaconCrafter/BeaconLabsCore` /
`TheBeaconCrafter/BeaconLabsVelocityLink` from GitHub releases (assets
`^BeaconLabsCore-.*\.jar$`, `^BeaconLabsVelocityLink-.*\.jar$`, version
`{{ .Inputs.beaconlabs…Version }}`, `autoUpdate: true`). Note: `latest` is
the newest GitHub release, which may be older than a build installed by hand
(auto-update never downgrades).

### Plugin auto-update

Blueprints can keep the catalog plugins of their servers on the newest
compatible release. Two spec fields opt in (both additive, absent in older
blueprints):

```json
{
  "spec": {
    "autoUpdate": { "enabled": true, "plugins": true },
    "plugins": [
      { "source": "modrinth", "id": "luckperms" },
      { "source": "hangar", "id": "PlaceholderAPI", "autoUpdate": true },
      { "source": "modrinth", "id": "worldedit", "version": "7.3.10" },
      { "source": "github", "id": "NEZNAMY/TAB-Bridge", "asset": "Bukkit\\.jar$", "autoUpdate": false }
    ]
  }
}
```

- `spec.autoUpdate.enabled` (bool): the blueprint's servers are updated at
  all. Without it nothing is tracked.
- `spec.autoUpdate.plugins` (bool): default for plugins without their own
  `autoUpdate`. Plugins with a pinned `version` (not empty or `latest`) are
  never tracked by default.
- `plugins[].autoUpdate` (bool, optional): per plugin. `true` needs a catalog
  source (`modrinth`, `hangar`, `github`) and an empty or `latest` version,
  otherwise saving the blueprint answers `400`.

Servers count as "from the blueprint" when their member row has
`blueprintId` (spin-up records it; `PUT /members/:id { "blueprintId": 3 }`
links an existing server, `0` unlinks it; an unknown id → 400). Excluded
servers are skipped.

**Action `plugin-autoupdate`.** Request `{ selector?, blueprint? }` (both
optional: every server of every blueprint with `autoUpdate.enabled`;
`blueprint` is an id or name). An empty selection → 400. One plan step per
server; `step.data` is `{ blueprint, items: AutoUpdateItem[] }`:

```json
{ "plugin": "LuckPerms", "source": "modrinth", "id": "luckperms", "pluginId": "luckperms",
  "status": "update", "from": "5.4.100", "to": "5.4.145", "mode": "update-folder",
  "file": "plugins/LuckPerms-5.4.100.jar", "target": "plugins/LuckPerms-5.4.145.jar",
  "updateFolder": "plugins/update", "artifact": "<sha256>", "message": "6.0.0 is a major update; update with plugin-upgrade" }
```

`status` is one of:

| status | meaning |
| --- | --- |
| `update` | the job applies it (`mode` `update-folder` for a running Paper/Bukkit server, applied at its next restart, or `replace`) |
| `staged` | no longer produced (older Fugu versions staged jars in the update folder); kept for compatibility |
| `pending` | newer release, but the server runs and has no update folder (proxies, mod loaders); applied by a run while it is stopped |
| `held` | the only newer release is a new major version, or the versions cannot be compared; update by hand with `plugin-upgrade` |
| `current` | up to date |
| `not-installed` | the server no longer has the plugin; it is not installed again |
| `none` | no release for the server's platform and Minecraft version (or the version is unknown) |
| `error` | catalog or download failure (also listed in `plan.warnings`) |

How a candidate is chosen: catalog versions for the server's platform and
Minecraft version (detected `member.version`; proxies are not filtered by game
version), release channel only (`release`/`stable`/empty), and versions whose
`gameVersions` do not list the server's Minecraft version are skipped. The
newest one tells which plugin descriptor id to look for on the server. The
update is the newest release of the **installed major version** (first
version number, from the jar descriptors); a newer major is only reported in
`message` (`held` when nothing in the installed major is newer). Never a
downgrade.

How it is applied (the server is never started, stopped or restarted):

- Paper, Purpur, Folia, Spigot with the jar directly in `plugins/`: the jar
  is replaced (`plugins/<Name>-<version>.jar`, the old one moved to
  `.fugu/previous/<time>/`), also while the server runs: it keeps the old
  jar open and loads the new one on its next start (mode `update-folder`).
  The update folder is not used, because Bukkit only applies a staged jar
  under the installed jar's file name, which kept the old version in the
  name. A jar an older Fugu staged there under the installed name is moved
  to `.fugu/previous/<time>/` too.
- Velocity, BungeeCord, Waterfall and mod loaders: only while stopped
  (replace); while running the item is `pending`. If a server started between
  plan and run, Paper is still updated (applied at its next restart) and the
  others are left pending (logged).
- Rollback (`POST /jobs/:id/rollback`) deletes the new jar and restores the
  previous one.

**Ticker.** Every `panel.network.pluginAutoUpdateHours` (counted from the
last `plugin-autoupdate` job or the last check of this panel process) the
ticker plans `plugin-autoupdate` in the background (30 min timeout). It
starts a job (created by user `0`) only when an item is `update`, `pending`,
`held` or `error`, with a summary such as `automatic plugin update: 3
update(s) on 2 server(s), 1 pending until stopped, 1 held (major version)`
or `automatic plugin update: nothing to update, 1 pending until stopped`.
A manual run is `POST /plan` + `POST /jobs` with `action:
"plugin-autoupdate"`.

**Status.** `GET /autoupdate` (`network.view`) → `AutoUpdateStatus`:

```json
{
  "intervalHours": 24,
  "lastCheck": "2026-12-16T12:00:00Z",
  "nextCheck": "2026-12-17T12:00:00Z",
  "lastJob": { "id": 42, "action": "plugin-autoupdate", "status": "success", "summary": "...", "total": 7, "done": 7, "failed": 0, "steps": [] },
  "blueprints": [ { "id": 3, "name": "backend", "display": "", "servers": ["6cbbd27c"],
                    "plugins": [ { "source": "modrinth", "id": "luckperms", "name": "LuckPerms", "tracked": true } ] } ],
  "servers": [ { "serverId": "6cbbd27c", "name": "survival", "blueprint": "backend", "status": "success", "items": [ /* AutoUpdateItem */ ] } ],
  "pending": [ { "serverId": "86a4b2c8", "name": "proxy", "plugin": "LuckPerms", "status": "pending", "from": "5.4.100", "to": "5.4.145", "...": "AutoUpdateItem fields" } ]
}
```

`lastCheck`, `nextCheck` (absent when the interval is 0) and `lastJob` are
optional. `blueprints` lists only blueprints with `autoUpdate.enabled`;
`servers` and `pending` (items with status `pending`, `staged` or `held`)
come from the last `plugin-autoupdate` job's plan, `servers[].status` is that
job step's status.

## Plugin updates and sources

"Just update": the panel works out where each installed plugin comes from,
per server software, so updating does not need a catalog choice.

### Platform keys and the registry

Every server software maps to an ordered list of plugin platform keys:
`paper` → `paper, spigot, bukkit`; `purpur` → `purpur, paper, spigot,
bukkit`; `asp` → `asp, paper, spigot, bukkit`; `folia` → `folia`; `spigot` → `spigot, bukkit`; `velocity`;
`bungeecord` → `bungeecord, waterfall`; `waterfall` → `waterfall,
bungeecord`; `fabric`; `forge`; `neoforge` (also `bukkit` and `sponge` as
keys). The first variant whose `platforms` contain one of the keys wins, in
that order.

`GET /plugins/registry` (`network.view`) returns the built-in registry
(`network/known_plugins.json`), `LogicalPlugin[]`:

```jsonc
[
  {
    "key": "luckperms",                 // logical plugin key, used by source "auto", plugins=… and mappings
    "name": "LuckPerms",
    "ids": ["luckperms"],               // plugin descriptor ids that are this plugin (lowercase)
    "notes": "",                        // optional
    "variants": [
      { "platforms": ["paper", "purpur", "folia", "spigot", "bukkit", "velocity", "bungeecord", "waterfall",
                      "fabric", "forge", "neoforge", "sponge"],
        "source": "modrinth", "id": "luckperms", "asset": "", "prerelease": false }
    ]
  }
]
```

Seeded (checked against the Modrinth, Hangar and GitHub APIs): LuckPerms,
PlaceholderAPI, TAB, TAB-Bridge (GitHub `NEZNAMY/TAB-Bridge`, `Bukkit.jar`
or `Fabric.jar`), ViaVersion / ViaBackwards / ViaRewind (Modrinth; Hangar on
Spigot/Bukkit), Geyser (ids `geyser`, `geyser-spigot`, `geyser-velocity`, …),
Floodgate (Hangar for Bukkit family and proxies, Modrinth for Fabric/NeoForge),
FastAsyncWorldEdit, WorldEdit, spark (Fabric/Forge/NeoForge only; Paper
bundles spark), BeaconLabsCore, BeaconLabsVelocityLink, BeaconLabsLobby and
BeaconLabsMinigames (GitHub, Paper and Purpur), BeaconLabsVelocity,
PufferLinkV and ViaServerConfig (GitHub, Velocity). The BeaconLabs plugins
come from the releases of the `TheBeaconCrafter/<name>` repositories. Also
FancyHolograms and FancyNpcs (Modrinth betas), Multiverse-Core, AxiomPaper
(`axiom-paper-plugin`), BasicHomes, Simple Voice Chat (descriptor id
`voicechat`), VoidWorld, Ambassador, SignedVelocity and VelocityScoreboardAPI
(Modrinth), XClaim (Hangar) and the ASP plugin (descriptor `ASPaperPlugin`,
InfernalSuite, only on `asp`).

A descriptor whose version is an unfilled build placeholder (`${version}`, as
in ViaRewind's `velocity-plugin.json`) takes the version of the jar's other
descriptor or its manifest `Implementation-Version`.

Selectors and drift warnings count ASP as Paper: `software: [paper]` picks ASP
servers too, `software: [asp]` only ASP.

### Resolution order

For an installed plugin (descriptor id, name, server software, Minecraft
version) the source is, in this order:

1. a **remembered mapping** for the descriptor id (then for its registry
   key), for the server's platform keys in order, then the all-platform
   mapping (`platform: ""`) → `by: remembered`, confidence `high`;
2. the **registry** variant for the server's software → `by: known`,
   `high`. A registry plugin without a variant for that software is not
   searched: it resolves to nothing with a message (e.g. "spark has no known
   build for paper (Paper bundles spark …)");
3. a **blueprint** catalog plugin with the same name on the same query
   platform → `by: blueprint`, `medium`;
4. only where search is enabled, a **catalog search** (Modrinth, then
   Hangar): an exact name or slug match → `by: search`, `medium` (`low` when
   two results match equally well);
5. nothing → `by: none`, confidence `none`.

Spigot (SpigotMC/Spiget) is not a catalog source; plugins only published
there resolve to nothing and need a mapping to another source.

`PluginResolution` (embedded in the shapes below):
`{ logical?: "luckperms", platform?: "velocity", source?: { source, id, asset?, prerelease? }, by, confidence, message? }`.
`platform` is the registry or mapping platform that matched.

### Safety rules

- Only releases (`release`/`stable` channel; prereleases only when the
  source sets `prerelease`). On servers (not proxies), releases that list
  Minecraft versions must list the server's version; releases without that
  metadata (GitHub) count as compatible.
- The update is the newest compatible release **of the installed major
  version**. A newer major is never installed without `allowMajor: true`;
  if nothing newer exists in the installed major the item is `held` with a
  reason.
- Never a downgrade. Low-confidence matches are never used by the
  `plugin-update` action. A downloaded jar whose descriptor id differs from
  the installed one is refused (`mismatch`).

### Updates list

`GET /plugins/updates?servers=&plugins=&search=` (`network.view`):
`servers` (comma-separated server ids) and `plugins` (comma-separated
descriptor ids, names or registry keys) narrow the list; `search` (default
`true`) allows catalog searches for unknown plugins (at most 40 distinct
plugins per call). Every installed plugin and mod on every non-excluded
member is listed. Catalog lookups are shared between servers with the same
plugin, software and Minecraft version.
Members whose detection failed are not counted as up to date: they are
listed in `unchecked` (`[{ serverId, server, message }]`), and the Plugins
screen says how many servers could not be checked and looks again every 5 s
(six times at most).

```jsonc
{
  "checkedAt": "2026-12-16T12:00:00Z",
  "items": [
    {
      "serverId": "6cbbd27c", "server": "lobby", "software": "paper", "mc": "1.21.4",  // mc empty on proxies
      "plugin": "luckperms", "name": "LuckPerms", "file": "plugins/LuckPerms-5.4.100.jar", "installed": "5.4.100",
      "logical": "luckperms", "platform": "paper",
      "source": { "source": "modrinth", "id": "luckperms" }, "by": "known", "confidence": "high",
      "latest": { "version": "6.0.0", "number": "6.0.0", "channel": "release", "fileName": "LuckPerms-Bukkit-6.0.0.jar",
                  "published": "2026-12-01T00:00:00Z", "gameVersions": ["1.21.4"] },   // newest compatible release
      "target": { "version": "5.4.145", "number": "5.4.145", "...": "…" },             // newest in the installed major
      "major": true,                                                                     // latest is a newer major
      "status": "update",
      "message": "6.0.0 is a major update (allowMajor)"
    }
  ],
  "plugins": [ { "plugin": "luckperms", "name": "LuckPerms", "logical": "luckperms",
                 "servers": 3, "updates": 2, "held": 1, "unresolved": 0 } ],
  "warnings": []
}
```

`status`: `update` (target is newer than installed), `held` (only a newer
major exists; `message` says so), `current`, `unknown` (versions cannot be
compared), `unresolved` (no source; resolve and remember one), `none` (no
compatible release for this software/Minecraft version), `error` (catalog
failure, `message`). Items are sorted by plugin, then server.

### Plan "update these" (`plugin-update` action)

`POST /plan` / `POST /jobs` with `action: "plugin-update"`:

```jsonc
{
  "selector": { "match": { "software": ["paper"] } },  // optional; default every member
  "plugins": ["luckperms", "ViaVersion"],               // descriptor ids, names or registry keys ...
  "all": false,                                         // ... or all: true (or plugins: ["all"])
  "allowMajor": false,                                  // cross major versions
  "search": false,                                      // allow medium-confidence search matches
  "restart": "none",                                    // none | restart | when-empty
  "whenEmptyTimeoutMinutes": 60
}
```

Neither `plugins` nor `all` → `400`; a named plugin no selected server has →
`400`. One step per server that has a selected plugin; `step.data.items` are
`AutoUpdateItem`s (see Plugin auto-update; `status` adds `mismatch`).
Servers with nothing to update are `skip` steps with notes (held, none, …).
With `restart: none` running Paper-family servers get the jar in their
update folder (applied at the next restart) and running proxies/mod loaders
are `pending`; with `restart`/`when-empty` running servers are stopped,
updated (jar replaced) and started again. Rollback restores the previous
jars like auto-update.

### Resolve a plugin

`GET /plugins/resolve?plugin=&name=&main=&version=&software=&mc=&server=&search=&versions=`
(`network.view`) resolves one plugin; `POST /plugins/resolve` takes
`PluginResolveRequest` `{ plugins: [PluginResolveQuery], search?: bool, versions?: bool }`
(at most 50) and answers an array. `server` / `serverId` fills software,
Minecraft version, name and version from the server's detection. `search`
(default `true`) adds catalog candidates; `versions` (default `true`) looks
up the newest compatible release of the first 3 candidates.

```jsonc
{
  "query": { "plugin": "luckperms", "name": "LuckPerms", "main": "", "version": "5.4.100",
             "software": "velocity", "mc": "", "serverId": "86a4b2c8" },
  "logical": "luckperms", "platform": "velocity",
  "source": { "source": "modrinth", "id": "luckperms" }, "by": "known", "confidence": "high",
  "candidates": [
    { "source": "modrinth", "id": "luckperms", "slug": "luckperms", "name": "LuckPerms", "author": "Luck",
      "downloads": 1000000, "iconUrl": "https://…", "asset": "",
      "match": "known",            // the resolved source first (match = by, score 100); search hits: exact | slug | partial
      "score": 100,
      "latest": { "version": "5.4.145", "number": "5.4.145", "channel": "release", "fileName": "…", "gameVersions": [] },
      "error": "" }
  ],
  "warnings": []
}
```

### Remembered mappings

Stored in the new table `network_plugin_mappings` (primary key `plugin` +
`platform`).

- `GET /plugins/mappings` (`network.view`) →
  `[{ plugin, platform, source, id, asset?, prerelease?, createdBy, createdAt, updatedAt }]`.
- `PUT /plugins/mappings/:plugin` (`network.edit`), `:plugin` is the
  descriptor id (stored lowercase), body `PluginMappingRequest`
  `{ platform?: "" | platform key, source: "modrinth" | "hangar" | "github", id, asset?, prerelease? }`
  (`github` needs `owner/repo`; `asset` must compile) → `200` with the row.
  Replaces an existing mapping for the same plugin and platform. Invalid →
  `400`.
- `DELETE /plugins/mappings/:plugin?platform=` → `204`; unknown → `404`.

A mapping applies to the updates list, resolution, `plugin-update`,
`plugin-install`/`plugin-upgrade` without source, auto-update and `auto`
blueprint plugins.

## Backups

The network action `backup` runs "back up now" for a selection of members
through the existing scheduled backup jobs (`backup/jobs`, the same job as
`POST /api/servers/:id/backups/jobs`): one step per server, run with the
network job's concurrency. Each server's backup policy decides the target,
format, retention and whether the server is stopped; the plan says where each
archive goes ("uploaded to box (webdav), also kept on the node" or "kept on
the node") and notes servers whose policy stops them and servers with a backup
already running (the step then fails with `ErrBackupJobRunning`). A step waits
for the backup job and fails when it fails; warnings and the archive size go
to the step log. Undo does nothing (backups are not deleted).

```json
{ "action": "backup",
  "request": { "selector": { "servers": ["a1b2c3d4"], "groups": ["lobby"],
               "match": { "software": ["paper"], "role": ["backend"], "node": ["node-1"], "name": "sv-*" } },
               "all": false } }
```

`all: true` selects every member and ignores `selector`. The per-server
"last backup" overview needs no new route: use
`GET /api/backups/jobs?kind=server-backup&serverId=<id>&limit=1`
(`backups.panel`) or the server's own `GET /api/servers/:id/backups/jobs`
(`server.backup.view`). Panel backups stay on Settings → Backups.

## Restic

Settings → Backups → Restic (scope `backups.restic`). A profile belongs to
one node: the node's daemon runs `restic` itself, so `restic` (and `rclone`
for `rclone:` repositories) must be on that node's PATH.

| Field | Meaning |
| --- | --- |
| `name` | label |
| `nodeId` | node that runs it (`0` is the panel's local node) |
| `repository` | `rclone:hetzner_box:main-repo`, `sftp:…`, `s3:…`, `b2:…`, `rest:…`, `/abs/path`, … (never starts with `-`) |
| `password` | write-only, stored encrypted with `panel.backups.secretKey` |
| `rcloneConfig` | write-only rclone.conf contents, encrypted, optional |
| `env` | write-only extra environment (`B2_ACCOUNT_KEY`, …), encrypted; `RESTIC_PASSWORD*`, `RESTIC_REPOSITORY*`, `RCLONE_CONFIG`, `PATH`, `HOME`, `SHELL`, `IFS`, `LD_*` are refused |
| `host`, `tags` | `--host`, `--tag` (letters, digits, `._-:@`) |
| `paths` | absolute, no `..`; must be below the node's servers folder unless below one of `allowedRoots` |
| `allowedRoots` | explicit extra roots (not `/`); every path outside the servers folder gives a warning in the profile |
| `excludes` | `--exclude=` patterns |
| `flags` | allowlist: `--one-file-system` (`-x`), `--exclude-caches`, `--compression=auto\|off\|max` |
| `schedule`, `timezone` | optional 5-field cron, checked every 30 s by the panel; `nextRunAt` is computed |
| `keepLast/Daily/Weekly/Monthly` | when any is > 0, `forget --prune` runs after a successful backup |
| `initRepo` | run `restic init` when the repository does not exist yet (never otherwise) |

"Import script" (`POST /api/restic/import-script`) parses a bash backup
script without running it: variables, arrays, `export`, quoting, line
continuations, `restic -r … backup … --tag --host --exclude`, `forget --keep-*`
and `init`. Paths outside the default servers folders become `allowedRoots`
with a warning; a `--password-file` is reported as a note (Fugu cannot read
root's files, the user pastes the password). Notes have `level` `info` or
`warning` and the script line.

Running: `POST /api/restic/profiles/:id/run` (or a schedule, or the network
action `restic-backup`) sends the profile with its secrets to the node's
daemon `POST /daemon/restic/runs`. Only the panel can call the daemon routes
(they need the panel-signed request token). The daemon runs
`restic backup --json` as the fugu user with `RESTIC_PASSWORD`,
`RESTIC_REPOSITORY`, the extra env and `RCLONE_CONFIG` pointing at a 0600 temp
file removed afterwards (inherited `RESTIC_*`/`RCLONE_CONFIG` are dropped),
parses the JSON progress and summary, then `forget --prune` when retention is
set. One run per repository at a time (409 `ErrResticRunning`). The daemon
keeps the last 20 runs in memory only (not on disk); the panel polls every 2 s
and stores status, phase, snapshot id, bytes added, duration and the log
(secrets replaced by `***`, at most 1000 lines) in `restic_runs`. A run the
daemon no longer knows (node restarted) or a node unreachable for about
10 minutes fails the run. Exit code 3 (some files unreadable) and a failed
`forget` give `warning`. Run statuses: `running`, `success`, `warning`,
`failed`, `cancelled`; triggers `manual`, `schedule`, `job`.

Nodes advertise `fugu-restic` in `GET /daemon/features`. Upstream PufferPanel
daemons and older Fugu nodes don't: capabilities answer `supported: false`
and runs answer 409 `ErrResticNodeUnsupported` ("the node does not support
restic backups: … update it to Fugu 0.2 or newer").

The network action `restic-backup` runs profiles as a network job (one step
per profile, waits for the run, `warning` counts as success):

```json
{ "action": "restic-backup", "request": { "profiles": [1, 2], "all": false } }
```

### Restic API (`backups.restic`)

| Method | Path | Body → answer |
| --- | --- | --- |
| GET | `/api/restic/profiles` | → `[Profile]` |
| GET | `/api/restic/profiles/:id` | → `Profile` |
| POST | `/api/restic/profiles` | `ProfileRequest` → 201 `Profile` |
| PUT | `/api/restic/profiles/:id` | `ProfileRequest` → `Profile` (omitted `password`/`rcloneConfig`/`env` keep the stored values; `rcloneConfig: ""` and `env: {}` clear them; the password cannot be emptied) |
| DELETE | `/api/restic/profiles/:id` | → 204 (409 `ErrResticProfileBusy` while running; deletes its runs) |
| POST | `/api/restic/profiles/:id/run` | → 202 `Run` |
| GET | `/api/restic/runs?profile=&limit=` | → `[Run]` without log, newest first |
| GET | `/api/restic/runs/:id` | → `Run` with `log` |
| POST | `/api/restic/runs/:id/cancel` | → 202 `Run` |
| POST | `/api/restic/import-script` | `{ "script": "…" }` (max 256 KB) → `{ profile: Draft, notes: [{ level, line, message }] }` |
| GET | `/api/restic/capabilities/:nodeId` | → `Capabilities` |

```json
// ProfileRequest
{ "name": "box", "nodeId": 1, "repository": "rclone:box:main",
  "password": "secret", "rcloneConfig": "[box]\ntype = sftp\n…", "env": { "B2_ACCOUNT_ID": "…" },
  "host": "mc-1", "tags": ["fugu"], "paths": ["/var/lib/pufferpanel/servers"],
  "allowedRoots": [], "excludes": ["*.tmp"], "flags": ["--one-file-system"],
  "schedule": "0 4 * * *", "timezone": "Europe/Berlin",
  "keepLast": 0, "keepDaily": 7, "keepWeekly": 4, "keepMonthly": 6, "initRepo": false }

// Profile
{ "id": 1, "name": "box", "nodeId": 1, "nodeName": "node-1", "repository": "rclone:box:main",
  "hasPassword": true, "hasRcloneConfig": true, "envKeys": ["B2_ACCOUNT_ID"],
  "host": "mc-1", "tags": ["fugu"], "paths": ["/var/lib/pufferpanel/servers"], "allowedRoots": [],
  "excludes": ["*.tmp"], "flags": ["--one-file-system"], "schedule": "0 4 * * *",
  "timezone": "Europe/Berlin", "nextRunAt": "2026-12-17T03:00:00Z",
  "keepLast": 0, "keepDaily": 7, "keepWeekly": 4, "keepMonthly": 6, "initRepo": false,
  "warnings": [], "lastRun": { /* Run */ }, "createdAt": "…", "updatedAt": "…" }

// Run
{ "id": 7, "profileId": 1, "profileName": "box", "nodeId": 1, "daemonRunId": "…",
  "status": "success", "trigger": "manual", "snapshotId": "4f2c…", "bytesAdded": 12345,
  "durationMs": 8123, "error": "", "createdBy": 1, "networkJobId": 3,
  "startedAt": "…", "finishedAt": "…", "phase": "done",
  "progress": { "percentDone": 1, "totalFiles": 10, "filesDone": 10, "totalBytes": 0, "bytesDone": 0,
                "secondsElapsed": 8, "secondsRemaining": 0, "errorCount": 0 },
  "summary": { "snapshotId": "4f2c…", "filesNew": 1, "filesChanged": 0, "filesUnmodified": 9,
               "dirsNew": 0, "dirsChanged": 1, "dataAdded": 12345, "dataAddedPacked": 6000,
               "totalFilesProcessed": 10, "totalBytesProcessed": 99999, "totalDuration": 8.1 },
  "forget": { "kept": 7, "removed": 1 },
  "log": ["…"] }

// Capabilities
{ "nodeId": 1, "supported": true, "message": "",
  "capabilities": { "restic": { "found": true, "path": "/usr/bin/restic", "version": "0.18.0" },
                    "rclone": { "found": false, "error": "…" },
                    "serversFolder": "/var/lib/pufferpanel/servers", "user": "pufferpanel" } }
```

`Draft` (import result `profile`) has the `ProfileRequest` fields `name`,
`repository`, `password` (only when the script contains it), `env`, `host`,
`tags`, `paths`, `allowedRoots`, `excludes`, `flags`, `initRepo`.
Errors: 400 `ErrResticInvalid`, 404 `ErrResticProfileNotFound` /
`ErrResticRunNotFound` / `ErrResticNodeNotFound`, 409 `ErrResticProfileBusy` /
`ErrResticRunning` / `ErrResticNotRunning` / `ErrResticMissing` (restic not on
the node's PATH) / `ErrResticNodeUnsupported`, 500 `ErrResticSecret` (secret
key missing or changed), 502 when the node does not answer.

### Daemon restic API (panel token only, feature `fugu-restic`)

| Method | Path | Body → answer |
| --- | --- | --- |
| GET | `/daemon/restic/capabilities` | → `{ restic, rclone, serversFolder, user }` |
| POST | `/daemon/restic/runs` | `RunRequest` → 202 `DaemonRun` |
| GET | `/daemon/restic/runs` | → `[DaemonRun]` without log |
| GET | `/daemon/restic/runs/:id` | → `DaemonRun` with log |
| POST | `/daemon/restic/runs/:id/cancel` | → 202 `DaemonRun` (SIGINT, then kill) |

```json
// RunRequest
{ "repository": "rclone:box:main", "host": "mc-1", "paths": ["/var/lib/pufferpanel/servers"],
  "allowedRoots": [], "excludes": [], "tags": ["fugu"], "flags": [],
  "password": "secret", "rcloneConfig": "…", "env": {}, "init": false,
  "forget": { "keepLast": 0, "keepDaily": 7, "keepWeekly": 4, "keepMonthly": 6 },
  "label": "box" }

// DaemonRun
{ "id": "…", "label": "box", "repository": "rclone:box:main", "status": "running",
  "phase": "backup", "startedAt": "…", "finishedAt": null, "durationMs": 0,
  "progress": { … }, "summary": { … }, "forget": { … }, "exitCode": 0, "error": "", "log": [] }
```

The daemon checks the request again (same rules, paths against its own
servers folder); errors use the same `ErrRestic*` codes (400/404/409).

## Declarative configuration

`fugu-network.yaml` describes groups, members, blueprints, config sets and
the secret names:

```yaml
apiVersion: fugu.network/v1
kind: Network
groups:
  hub: { display: Hub, color: "#3b82f6", servers: [lobby], vars: { motd: Hub } }
  paper: { match: { software: [paper] } }
servers:
  lobby:                      # key: the proxy name (or the server name)
    server: a1b75380          # Fugu server id (or name)
    role: backend
    proxyName: lobby
    software: paper
    groups: [hub]
blueprints:
  minigame:
    display: Minigame
    software: { type: paper, version: "26.3" }   # BlueprintSpec fields inline
    memory: 2048
    files:
      - { path: server.properties, template: true, content: "motd={{ .Server.Name }}\n" }
configSets:
  tab-bridge:
    description: server name for TAB
    selector: { groups: [paper] }                 # ConfigSetSpec fields inline
    files:
      - path: plugins/TAB-Bridge/config.yml
        patches: [ { op: set, path: server-name, value: "{{ .Server.ProxyName }}" } ]
secrets: [forwarding]   # names only; values are never exported
```

Decoding is strict: unknown fields are an error with their line, and a file
holds a single document. A section that is present is authoritative: groups,
members, blueprints or config sets missing from it are deleted. An absent
section is left alone, so `servers: {}` clears every member, while leaving
out `servers:` keeps them. `secrets` only checks that the named secrets
exist (`missing`). It never creates or deletes them.

- `GET /declarative` exports the current state (`?download` sends it as a
  file).
- `POST /declarative/plan` (`{ yaml }`) answers
  `{ hash, noop, changes: [{ kind, name, op: create|update|delete|missing, summary, before, after }], configApply: [{ configSet, plan }], warnings }`
  (`before` and `after` are YAML text).
  `configApply` holds the `config-apply` plans of the config sets that
  change.
- `POST /declarative/apply` (`{ yaml, planHash, skipFiles? }`) checks the
  hash (`409 ErrNetworkPlanChanged` if the state moved). It writes every
  database change in one transaction, then starts one `config-apply` job per
  changed config set unless `skipFiles` is set. The answer is `{ plan, jobs }`.

Exporting and planning the export again gives `noop: true`.

Not in the file yet: access rules (owned by the access screen), software
and plugin pins, and restic profiles.

Automations have their own YAML (`apiVersion: fugu.automations/v1`), see
[automations.md](automations.md#export-and-import).

## API (all under `/api/network`, JSON)

Read (`network.view`):

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/` | `{ enabled, proxies[], members[], groups[], externals[], beaconlabs }` overview |
| GET | `/members/:serverId` | member detail with detection, plugins, proxy entries, access |
| POST | `/members/refresh` | `{ servers?: [] }` re-detect (job) |
| GET | `/groups` | groups with resolved members |
| GET | `/excluded` | servers hidden from the network screen (see Excluded servers) |
| GET | `/autoupdate` | plugin auto-update status (see Plugin auto-update) |
| GET | `/blueprints`, `/blueprints/:id` | list with file sizes; one blueprint with file contents |
| GET | `/blueprint-templates` | built-in blueprint templates (see Built-in blueprint templates) |
| GET | `/configsets`, `/configsets/:id` | `:id` is the id or the name |
| POST | `/configsets/:id/preview` | `{ servers?, spec? }` → rendered files per server |
| GET | `/keyfiles/:serverId` | known config files on the server with editor fields (`network.edit`) |
| GET | `/secrets` | `[{ name, updatedAt }]`, never values |
| GET | `/declarative` | YAML export |
| GET | `/access` | per proxy server name: rule, permission, LP groups, proxies it is on (see Access) |
| GET | `/ports?node=&count=` | free ports on a node (see Free ports) |
| GET | `/nodes` | nodes with their known addresses and learned routes (see Node addresses) |
| GET | `/plugins` | plugin matrix: plugin id → servers with version/file |
| GET | `/plugins/updates?servers=&plugins=&search=` | newest compatible version per installed plugin (see Plugin updates and sources) |
| GET | `/plugins/resolve?plugin=&name=&software=&mc=&server=…` | where one plugin comes from, with candidates |
| POST | `/plugins/resolve` | `{ plugins: [query], search?, versions? }` → results |
| GET | `/plugins/registry` | built-in per-software plugin registry |
| GET | `/plugins/mappings` | remembered plugin sources |
| GET | `/catalog/software/:type` | versions (newest first) |
| GET | `/catalog/software/:type/:version` | builds |
| GET | `/catalog/plugins/search?q=&source=&platform=&mc=` | |
| GET | `/catalog/plugins/:source/:id/versions?platform=&mc=` | |
| GET | `/jobs`, `/jobs/:id` | jobs with per-server steps and log |
| GET | `/files/:serverId?path=` | key file parsed: `{ path, format, exists, raw, tree, editor, error? }` (`network.edit`) |
| GET | `/temporary` | temporary servers `[{ serverId, name, proxyName, nodeId, temporary }]` (see Temporary servers) |
| GET | `/temporary/presets` | `[{ id, label, durationMinutes?, emptyMinutes? }]` |

Write (`network.edit`, plans first):

| Method | Path | Body |
| --- | --- | --- |
| PUT | `/members/:serverId` | `{ role, proxyName, software, groups, notes, blueprintId }` |
| POST | `/excluded` | `{ servers: [refs] }` hide servers from the network screen → excluded list |
| DELETE | `/excluded/:serverId` | include a server again → excluded list |
| POST/PUT/DELETE | `/groups[/:name]` | |
| POST/PUT/DELETE | `/blueprints[/:id]` | `{ name, display, description, spec, files? }`; create `201`, delete `204` |
| POST | `/blueprints/:id/import` | `{ server, files: [paths], plugins: [ids], template? }` copy from a server |
| POST | `/blueprint-templates/:id` | `{ name?, display? }` create a blueprint from a template → `201` blueprint |
| POST/PUT/DELETE | `/configsets[/:id]` | `{ name, description, selector, files, vars?, serverVars? }`; create `201`, delete `204` |
| PUT/DELETE | `/secrets/:name` | `{ value }`; `204` |
| PUT | `/nodes/:id/addresses` | `{ addresses: [] }` → the node's entry (see Node addresses) |
| PUT/DELETE | `/plugins/mappings/:plugin` | `{ platform?, source, id, asset?, prerelease? }` → mapping; delete `?platform=` → `204` |
| POST | `/plan` | `{ action, ... }` → plan (diffs, commands, warnings) |
| POST | `/jobs` | `{ action, ..., planHash }` → job |
| POST | `/jobs/:id/cancel`, `/jobs/:id/rollback` | |
| POST | `/jobs/:id/finalize` | `{ servers?: [ids] }` confirm the job and delete its rollback files (see Finalizing jobs) |
| PUT | `/temporary/:serverId` | `TemporaryUpdate` (`network.servers.create`, see Temporary servers) |
| POST | `/temporary/:serverId/cancel`, `/resume`, `/teardown` | see Temporary servers (`network.servers.create`) |
| PUT | `/files/:serverId?path=` | `{ raw }` or `{ patches, format? }` |
| POST | `/artifacts` | multipart jar upload → `{ sha256, kind, descriptor }` |
| POST | `/declarative/plan`, `/declarative/apply` | `{ yaml, planHash?, skipFiles? }` |

Plans and jobs share one body: `{ "action": "software-upgrade", "request": { ... },
"planHash": "...", "summary": "..." }`. `POST /plan` answers the plan
(`{ action, hash, steps: [{ serverId, name, changes, commands, notes, skip }],
warnings, sequential }`); `POST /jobs` plans again, answers `409
ErrNetworkPlanChanged` when `planHash` is given and differs, and otherwise
`202` with the job (`{ id, action, status, summary, total, done, failed, steps }`).
Job statuses: `pending`, `running`, `success`, `partial`, `failed`,
`cancelled`, `interrupted` (the panel restarted mid-job); step statuses add
`skipped` and `rolled-back`. `POST /jobs/:id/rollback` takes `{ steps?: [ids] }`.
`GET /jobs?limit=&active=true` lists without logs, `GET /jobs/:id` includes them.
Jobs also carry `rollbackAvailable` (any step can still be rolled back) and
`finalizedAt`; steps carry `rollbackAvailable` and, in `GET /jobs/:id`,
`rollbackFiles` (see Finalizing jobs).

### Finalizing jobs ("looks good")

Steps that replace files keep the old ones for a rollback under
`.fugu/previous/<run>/…` (software upgrades: the old jar; plugin changes:
the old plugin jar; config apply: the old config). After checking that a job
worked, `POST /api/network/jobs/:id/finalize` (`network.edit`) with
`{ "servers": ["a1b2"] }` (only those servers) or an empty body (all)
deletes those files through the daemon's file API and drops the steps'
rollback. Only the paths a step recorded in its own undo data and only below
`.fugu/previous/<run>/` are deleted; run folders are removed when they end up
empty. Steps without files (access, spin-up registration) just lose their
rollback. Answer:

```jsonc
{ "job": { /* JobView with logs */ "finalizedAt": "2026-12-17T10:00:00Z", "rollbackAvailable": false },
  "servers": [ { "serverId": "a1b2", "deleted": [".fugu/previous/20261217-093000/paper.jar"] },
               { "serverId": "c3d4", "deleted": [], "error": "…: permission denied" } ] }
```

A server whose files could not be deleted keeps its rollback (`error`
set). `finalizedAt` is set once no step of the job can be rolled back; a
rollback afterwards answers `409 ErrNetworkNothingToUndo`. Finalizing a
running job answers `409 ErrNetworkJobRunning`, an unknown server in
`servers` `400`. In the step log the finalize appears as `--- finalized`
with the deleted files.

| Field | Where | Meaning |
| --- | --- | --- |
| `rollbackAvailable` | job | some step can still be rolled back (job finished) |
| `finalizedAt` | job | when the job was finalized (absent: not yet, or only partly) |
| `rollbackAvailable` | step | succeeded and still has its rollback |
| `rollbackFiles` | step (detail only) | files finalize would delete |
| `canUndo` | step | unchanged: the step has undo data |

### Audit log

Every network mutation is recorded in the panel's audit log (`GET
/api/audit`, settings page) after it succeeded, with the user (or OAuth2
client) as actor. Automatic actions are system actions. Details hold a few
safe request and response fields; secret values, file contents and YAML are
never recorded. The audit page's action filter lists actions from the log,
so the `network.*` family shows up there by itself.

| Action | Target | Details |
| --- | --- | --- |
| `network.job.start` | `network.job` id | `action`, `summary`, `planHash` (any action without its own entry) |
| `network.server.spinup` | `network.job` id | `name`, `node`, `port`, `blueprintId`, `temporary`, `proxies`, `groups` (`POST /servers` or a `spinup` job) |
| `network.server.teardown` | `network.job` id | `action`, `summary` (a `teardown` job) |
| `network.access.change` | `network.job` id | `action`, `summary` (an `access-apply` job) |
| `network.job.cancel`, `network.job.rollback`, `network.job.finalize` | `network.job` id | rollback: `steps`, `status`; finalize: `servers`, `deletedFiles`, `failedServers`, `finalizedAt` |
| `network.temporary.update`, `.cancel`, `.resume` | `server` id | request fields, `before` and `after` state |
| `network.temporary.teardown` | `server` id | manual: `jobId`; automatic (system): `automatic`, `reason`, `summary`, `jobId` |
| `network.member.update` | `server` id | changed fields |
| `network.members.refresh` | `network` | `servers` |
| `network.exclude.add` / `network.exclude.remove` | `server` id(s) | `servers` |
| `network.group.create` / `.update` / `.delete` | `network.group` name | `display`, `servers`, `match` |
| `network.blueprint.create` / `.update` / `.delete` / `.import` | `network.blueprint` id | `name`, `display`; import: `server`, `files`, `plugins` |
| `network.configset.create` / `.update` / `.delete` | `network.configset` id | `name` |
| `network.file.update` | `server` id | `path` |
| `network.secret.set` / `.delete` | `network.secret` name | none (never the value) |
| `network.artifact.upload` / `.delete` | `network.artifact` sha256 | `fileName`, `version`, `source` |
| `network.node.addresses` | `node` id | `addresses` |
| `network.pluginmapping.set` / `.delete` | `network.plugin` descriptor id | `platform`; set: `source`, `id`, `asset`, `prerelease` |
| `network.declarative.apply` | `network` | `planHash`, `skipFiles` |
| `network.autoupdate.run` | `network.job` id | system: `automatic`, `jobId`, `summary` (or `error`) |

Settings changes of `panel.network.*` keys are recorded as
`settings.update` by the settings API.
While `panel.network.enable` is off every route except `/status` answers
`409 ErrNetworkDisabled`. `GET /declarative` answers YAML text;
`/declarative/plan` and `/declarative/apply` take `{ yaml, planHash?, skipFiles? }`.

`action` is one of `software-upgrade`, `plugin-install`, `plugin-upgrade`,
`plugin-remove`, `plugin-autoupdate`, `plugin-update`, `config-apply`, `access-apply`, `backup`, `restic-backup`, `spinup`,
`teardown`, `power` (start/stop/restart many). Spin-up also has the shortcut
`POST /servers` (`network.servers.create` + `server.create`); the `spinup`
and `teardown` actions need those scopes through `/plan` and `/jobs` too
(`teardown`: `network.servers.create` + `server.delete`).

Restic (`backups.restic`): `GET/POST/PUT/DELETE /api/restic/profiles[/:id]`,
`POST /api/restic/profiles/:id/run`, `GET /api/restic/runs[/:id]`,
`POST /api/restic/runs/:id/cancel`, `POST /api/restic/import-script`,
`GET /api/restic/capabilities/:nodeId` (shapes in "Restic API" above).

Errors use the upstream error format (`pufferpanel.CreateError`), codes
prefixed `ErrNetwork*` / `ErrRestic*`.

## Screen (UI)

Route `/network/...`, its own sidebar context `network` (like the server
screen), listed under Overview when `features.network` and `network.view`.
Sidebar items:

1. **Overview**: proxies (players, version, BeaconLabs proxy id), counts,
   running jobs, warnings (servers not on any proxy, version drift, plugins
   out of date, temporary servers expiring).
2. **Servers**: dense table (no banners): status dot, name, proxy name,
   software icon + version, players, node, port, groups, temporary badge;
   multi-select with bulk actions (start, stop, restart, upgrade software,
   upgrade plugins, apply config set, back up, add to group, tear down).
   Filters: group, software, node, role, status. Row click opens a side
   drawer with detail (plugins, access, proxy entries, key files).
3. **Spin up**: blueprint picker, name, temporary toggle with duration,
   node/port (auto), access, proxies; plan; progress until joinable.
4. **Blueprints**: list and editor (software, plugins, files, proxy, access,
   groups), "import from server" picker (files tree with checkboxes, plugins).
5. **Software**: per software type: servers and versions; pick target version
   (catalog) or upload; select servers; plan; job progress.
6. **Plugins**: matrix (plugins × servers, version cells, outdated marked);
   select cells/rows; upgrade from catalog or upload; install; remove.
7. **Config**: config sets list/editor with variable preview per server;
   key file editors per server.
8. **Access**: table of proxy server names: rule, permission, LuckPerms
   groups, on which proxies; edit inline; plan shows file diff and commands.
9. **Backups**: members with last backup, back up now (one/group/all);
   restic profiles with "run now" and last runs.
10. **BeaconLabs**: the existing BeaconLabs page (players, punishments,
    reports, ...) moved here; `/beaconlabs` redirects into it.
11. **Declarative**: export, upload/edit YAML, plan, apply.
12. **Jobs**: history and live progress (also a compact tray on every item).

UI rules: follow the existing theme and components, compact rows, no banners in
lists, no coloured left stripes, no pulsing "live" indicators, every write
shows its plan first, every long action shows per-server progress and can be
cancelled.
