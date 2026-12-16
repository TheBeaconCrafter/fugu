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

All four are panel settings (settings UI group "Minecraft network"). The
feature flag the frontend checks is `network` (`/api/config` → `features`).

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
`{ servers: [ids], groups: [names], match: { software, role, node, name } }`.
The union of `servers` and `groups`, filtered by `match` when given.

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

Per member, cached (invalidated by file size/mtime and on job completion):

1. Run command and jar name from the server definition (`-jar <file>`, the
   `fabric-server-launch.jar`, Forge `@libraries/...` args).
2. Marker files: `velocity.toml` (Velocity), `config.yml` + `BungeeCord.jar`
   or `waterfall.yml`, `config/paper-global.yml` (Paper), `purpur.yml`,
   `fabric-server-launcher.properties`, `settings.yml` + `NanoLimbo*.jar`,
   `libraries/net/minecraftforge`, `libraries/net/neoforged`.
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
`config.yml` `servers:`. Backend addresses are mapped to Fugu servers: a
`127.0.0.1`/`localhost` address means the proxy's node; otherwise the node
whose public or private host matches the IP; then the port. Unmatched entries
are shown as external servers.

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
  `install.properties`; ASP/Pufferfish/Leaf count as `paper`), the jar file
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

### Inventory API shapes

- `GET /` → `Overview` `{ enabled, proxies[], members[], groups[],
  externals[], warnings[], jobs[] }` (active jobs only).
- `GET /members/:id` (id, slug, proxy name or name) → `{ member, detection,
  proxyEntries: [{ proxyServerId, proxyName, entry, access }], proxy? }`.
- `PUT /members/:id` `{ role?, proxyName?, software?, notes?, groups? }`:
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
  folia, velocity, waterfall (fill v3), purpur, fabric, vanilla (Mojang),
  nanolimbo (GitHub); spigot, bungeecord, forge, neoforge → 400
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
  build ("" or latest) } | { artifact: sha256 }, restart, whenEmptyTimeoutMinutes }`.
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
- `restart`: `none` (default; the plan says the running server's files are
  replaced and the change applies on its next restart), `restart`, or
  `when-empty` (polls the query until 0 players, at most
  `whenEmptyTimeoutMinutes`, default 60, then restarts anyway; the log says
  which). Stopping waits up to 2 minutes, then kills.
- Undo moves the backups back, deletes new files, restores variables and
  restarts per policy (`when-empty` restarts without waiting).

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
6. **register on `<proxy>`** per proxy: the `velocity.toml` `[servers]` entry
   (plus `try` / `[forced-hosts]`) as a line-level edit that keeps comments and
   layout (the plan shows the diff), then
   `labsvelocity servers register <name> <host:port>` when the proxy runs
   BeaconLabsVelocity 1.9.0+ (`runtimeRegister`) and is running. Otherwise
   `restartProxies` decides: `none` notes "joinable after the proxy restarts",
   `restart` restarts the proxy (stop, wait, start, wait until it answers),
   `when-empty` waits until the proxy has no players (at most an hour) first.
   BungeeCord/Waterfall proxies get their `config.yml` entry.
7. **access** steps (see Access), when `access` is given.
8. **add to groups**.

Rolling back a spin-up job undoes the steps newest first: groups, access,
unregister (runtime and velocity.toml), and finally stop and delete the server.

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

A ticker in the panel (started with `fugu run` when `panel.network.enable` is
on, stopped on shutdown) checks every minute: a member with
`temporaryUntil` in the past, or a running member that has been empty for
`teardownWhenEmptyMinutes`, gets a `teardown` job with the summary
`automatic teardown: …` (created by user 0). It does not start a second job
while one for the server is pending. Empty time is counted in memory, so it
starts again after a panel restart.

## Access (BeaconLabs server guard + LuckPerms)

`GET /api/network/access` (`network.view`):

```jsonc
{
  "proxies": [ { "serverId": "a1b2", "name": "Proxy NA", "beaconlabs": true, "guardDefault": "BLOCK",
                 "guardFile": "plugins/beaconlabsvelocity/servers.yml", "luckperms": "yaml",
                 "luckpermsReadable": true, "notes": [], "error": "" } ],
  "entries": [ { "name": "survival", "serverId": "c3d4",
                 "rule": "permission",              // always-allowed | permission | default
                 "permission": "beaconlabs.server.survival",
                 "effective": "permission",         // what applies on the first proxy: allowed | permission | blocked
                 "groups": ["default"], "groupsKnown": true,   // LuckPerms groups granting it (false: storage not readable)
                 "proxies": ["a1b2"], "rules": { "e5f6": "default" } } ],  // rules: proxies that disagree
  "notes": ["LuckPerms groups are unknown: LuckPerms uses mysql storage; …"]
}
```

Action `access-apply` (`network.edit`):

```json
{ "entries": [ { "name": "survival", "mode": "permission", "permission": "beaconlabs.server.survival", "groups": ["default"] } ],
  "proxies": ["na"], "luckpermsProxy": "na" }
```

`mode` is `open` (in `always-allowed`), `permission` (a `permissions:`
entry, default permission `beaconlabs.server.<name>`) or `default` (no rule:
the guard's `default-action` applies). One step per BeaconLabsVelocity proxy (default:
all of them) patches `servers.yml` (comments kept; the plan shows the diff)
and sends `serverguard reload` when the proxy runs. One LuckPerms step on
`luckpermsProxy` (default: the first proxy with LuckPerms) runs
`lpv group <group> permission set <permission> true` per group and
`lpv networksync`; its undo runs `unset`. Undoing a guard step restores the
whole previous `servers.yml`.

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
| Fabric | `https://meta.fabricmc.net/v2/versions/loader/<mc>/<loader>/<installer>/server/jar` |
| Vanilla | Mojang piston meta with sha1 |
| NanoLimbo | GitHub releases `Nan1t/NanoLimbo` |
| Plugins | Modrinth API v2 (sha512), Hangar API v1 (sha256), GitHub releases (repo + asset pattern), direct URL |
| Any | Uploaded jar |

Downloads land in the panel artifact cache (`<data>/network-artifacts/<sha256>`),
verified, then are written to servers through the daemon file API. An uploaded
jar is inspected (plugin descriptor, or server software by manifest) so the UI
can say what it is.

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

Formats and how patches address keys:

| Format | Files | Key syntax |
| --- | --- | --- |
| properties | `server.properties` | `motd` |
| yaml | `*.yml`, `*.yaml` | `proxies.velocity.secret`, `list[0].name` |
| toml | `velocity.toml` | `servers.lobby`, `forced-hosts."a.b.c"` |
| json | `*.json` | `a.b[2]` |

Patch operations: `set`, `unset`, `append` (lists), `remove` (list value).
Edits keep comments and key order (properties and TOML edited line-wise,
YAML through yaml.v3 nodes, JSON reformatted with two-space indent).

Variables in templates and patch values: `{{ .Server.Name }}`,
`{{ .Server.ProxyName }}`, `{{ .Server.Port }}`, `{{ .Server.IP }}`,
`{{ .Server.Node }}`, `{{ .Server.Memory }}`, `{{ .Group.<var> }}`,
`{{ .Vars.<var> }}` (set, group, then server overrides; server wins), and
`{{ secret "<name>" }}` for values from the encrypted secret store (for
example the forwarding secret). Go text/template with `missingkey=error`.

Key file editors (structured forms with a raw fallback): `server.properties`,
`velocity.toml` (servers, try, forced hosts, motd, forwarding), BeaconLabs
`servers.yml`, `config/paper-global.yml` proxy section, `spigot.yml`
`settings.bungeecord`, `bukkit.yml` basics, `eula.txt`.

## Backups

The network's Backups item shows every member with its last backup (from the
existing backup jobs), and runs "back up now" for one, a group or all
(existing `POST /api/servers/:id/backups/jobs`, fanned out as a network job
with concurrency). Panel backups (existing) appear at the top.

## Restic

Settings → Backups → Restic (scope `backups.restic`). A profile:

| Field | Example |
| --- | --- |
| node | the node it runs on (each node runs its own restic) |
| repository | `rclone:hetzner_box:main-repo` |
| password | stored encrypted (panel backup secret key) |
| environment | extra env, encrypted (`B2_ACCOUNT_KEY`, ...) |
| rcloneConfig | contents of an rclone.conf, encrypted (optional) |
| paths | folders to back up; default the node's Fugu data folder |
| excludes, tags, host | |

"Import script" parses a bash backup script like the one in the issue
(`REMOTE`, `PASS_FILE`, `SERVER_NAME`, `BACKUP_FOLDERS=(...)`,
`restic ... backup ... --tag --host`) into a profile draft; the password file
path is shown so the user pastes the password (Fugu cannot read root's files).

Running: the panel sends the profile (password and env included) to the node's
daemon `POST /daemon/restic/runs` (node token only, feature `fugu-restic`).
The daemon runs `restic backup` as the fugu user with `RESTIC_PASSWORD` and
`RCLONE_CONFIG` pointing at a 0600 temp file removed afterwards, streams the
JSON progress into the run record, and keeps the last 20 runs in memory and in
`<data>/restic/runs/`. `GET /daemon/restic/runs/:id` returns status and log
(secrets never echoed). `restic` and `rclone` must be on the node's PATH; the
capabilities call says what is missing.

## Declarative configuration

`fugu-network.yaml`:

```yaml
apiVersion: fugu.network/v1
kind: Network
groups:
  survival: { servers: [survival, survival2, survival3] }
  paper: { match: { software: paper } }
servers:
  lobby:
    server: a1b75380          # Fugu server id (or slug)
    role: backend
    groups: [hub]
    access: always
  survival:
    server: 6cbbd27c
    access: { permission: beaconlabs.server.survival, groups: [default] }
proxies:
  na: { server: 86a4b2c8 }
  eu: { server: <id> }
blueprints:
  minigame-temp:
    software: { type: paper, version: "26.3" }
    memory: 2048
    java: 25
    plugins:
      - { source: modrinth, id: luckperms }
      - { source: url, url: https://..., sha256: ... }
      - { source: copy, from: lobby, plugin: BeaconLabsVelocityLink }
    files:
      - { path: server.properties, patch: { motd: "{{ .Server.Name }}" } }
      - { path: plugins/BeaconLabsCore/config.yml, copyFrom: lobby }
    proxy: { register: [na, eu] }
    access: { permission: true, groups: [staff] }
    groups: [minigames]
configSets:
  tab-bridge:
    targets: { groups: [paper] }
    files:
      - path: plugins/TAB-Bridge/config.yml
        patch: { set: { "server-name": "{{ .Server.ProxyName }}" } }
software:
  pins:
    - { targets: { groups: [paper] }, type: paper, version: "26.3" }
plugins:
  pins:
    - { targets: { groups: [paper] }, plugin: LuckPerms, source: modrinth, id: luckperms, version: latest }
restic:
  - { node: nc1, repository: "rclone:hetzner_box:main-repo", paths: [/var/lib/fugu] }
```

`GET /api/network/declarative` exports the current state (secrets never
exported, referenced by name). `POST /api/network/declarative/plan` returns
the plan; `POST /api/network/declarative/apply` applies a plan by its hash
(rejected if the state changed since the plan). Software and plugin pins are
reported as drift and applied only when `apply` includes `upgrades: true`.

Automations get the same treatment (`apiVersion: fugu.automations/v1`):
`GET /api/automations/export?ids=` and `POST /api/automations/import`
(`dryRun`), matched by name.

## API (all under `/api/network`, JSON)

Read (`network.view`):

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/` | `{ enabled, proxies[], members[], groups[], externals[], beaconlabs }` overview |
| GET | `/members/:serverId` | member detail with detection, plugins, proxy entries, access |
| POST | `/members/refresh` | `{ servers?: [] }` re-detect (job) |
| GET | `/groups` | groups with resolved members |
| GET | `/blueprints`, `/blueprints/:id` | |
| GET | `/configsets`, `/configsets/:id` | |
| GET | `/access` | per proxy server name: rule, permission, LP groups, proxies it is on (see Access) |
| GET | `/ports?node=&count=` | free ports on a node (see Free ports) |
| GET | `/plugins` | plugin matrix: plugin id → servers with version/file |
| GET | `/catalog/software/:type` | versions (newest first) |
| GET | `/catalog/software/:type/:version` | builds |
| GET | `/catalog/plugins/search?q=&source=&platform=&mc=` | |
| GET | `/catalog/plugins/:source/:id/versions?platform=&mc=` | |
| GET | `/jobs`, `/jobs/:id` | jobs with per-server steps and log |
| GET | `/files/:serverId?path=` | key file parsed: `{ format, raw, tree, editor }` |

Write (`network.edit`, plans first):

| Method | Path | Body |
| --- | --- | --- |
| PUT | `/members/:serverId` | `{ role, proxyName, software, groups, notes }` |
| POST/PUT/DELETE | `/groups[/:name]` | |
| POST/PUT/DELETE | `/blueprints[/:id]` | |
| POST | `/blueprints/:id/import` | `{ server, files: [paths], plugins: [ids] }` copy from a server |
| POST/PUT/DELETE | `/configsets[/:id]` | |
| POST | `/plan` | `{ action, ... }` → plan (diffs, commands, warnings) |
| POST | `/jobs` | `{ action, ..., planHash }` → job |
| POST | `/jobs/:id/cancel`, `/jobs/:id/rollback` | |
| PUT | `/files/:serverId?path=` | `{ raw }` or `{ patches }` |
| POST | `/artifacts` | multipart jar upload → `{ sha256, kind, descriptor }` |
| GET/POST | `/declarative`, `/declarative/plan`, `/declarative/apply` | |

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
While `panel.network.enable` is off every route except `/status` answers
`409 ErrNetworkDisabled`. `GET /declarative` answers YAML text;
`/declarative/plan` and `/declarative/apply` take `{ yaml, planHash? }`.

`action` is one of `software-upgrade`, `plugin-install`, `plugin-upgrade`,
`plugin-remove`, `config-apply`, `access-apply`, `backup`, `spinup`,
`teardown`, `power` (start/stop/restart many). Spin-up also has the shortcut
`POST /servers` (`network.servers.create` + `server.create`); the `spinup`
and `teardown` actions need those scopes through `/plan` and `/jobs` too
(`teardown`: `network.servers.create` + `server.delete`).

Restic (`backups.restic`): `GET/POST/PUT/DELETE /api/restic/profiles[/:id]`,
`POST /api/restic/profiles/:id/run`, `GET /api/restic/runs[/:id]`,
`POST /api/restic/import-script` (`{ script }` → profile draft + notes),
`GET /api/restic/capabilities/:nodeId`.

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
