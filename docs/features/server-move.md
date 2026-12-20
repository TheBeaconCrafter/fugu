# Moving servers between nodes (Fugu)

Panel admins can move a server to another node. The panel copies the server
(files, tasks, scheduler settings and its backups) to the new node, checks the
copy, switches the panel to it and keeps the old copy, stopped, on the old
node. The move can be rolled back to that copy, and the old copy can be
removed once it is no longer needed. Moving the server back later reuses the
node it came from: the old copy there is replaced with the current data.

Moves are for **panel admins only** (the global `admin` scope). Server owners
and users with `server.admin` on the server neither see the feature in the UI
nor can call its API (403).

## Web UI

- **Server → Admin tab** (`client/frontend/src/components/server/Move.vue`,
  shown only with the global `admin` scope): pick a node, *Check* shows what
  stops the move (problems) and what to know (warnings: the server is stopped,
  its IP changes, an old copy on the target is replaced, …), *Move* starts it
  after a confirmation. While a move runs the card shows its step, the share
  of the archive sent and the backups copied. Below, the server's moves with
  their log, *Move back* (rollback; offers *Move back anyway* when the new node
  does not answer) and *Remove the old copy*.
- **Minecraft network screen**: the server menu (proxy card, inventory row)
  and the server sheet get *Move to another node…* for panel admins with
  `network.edit`. It plans the network action `move` (below): the move plus
  re-addressing the proxies, reviewed like every other network change.
  Rolling the job back re-addresses the proxies and moves the server back.

## How a move works

`servermove/` (runner, steps, recovery) on the panel; the nodes only need the
Fugu backup endpoints and the scheduler endpoints added for moves (node
feature `fugu-move`, `GET/PUT /daemon/server/:id/scheduler`). Both nodes must
report the `fugu-backups` and `fugu-move` features; a node running upstream
PufferPanel or an older Fugu cannot take part.

1. **Check**: server and nodes known, target is another node, both nodes
   answer and support moves, the server exists on the source, no other server
   on the target uses the same port and address, and the target has no server
   with this id unless it is an old copy an earlier move left there (moving
   back), which must be stopped.
2. **Park the source**: auto start, auto restart and auto recover are turned
   off and its tasks are removed (the scheduler settings are kept and the
   tasks are stored in the move record), so nothing starts it again.
3. **Stop** it when it runs (`stop`, then `kill` after 3 minutes).
4. **Archive** it on the source with the node's backup engine. The archive's
   SHA-256 and size are required.
5. **Clear the target** when it has an old copy from an earlier move.
6. **Create the copy** on the target from the source's definition, parked as
   well. An IP that is the source node's host becomes the target node's host;
   `0.0.0.0`, loopback and other addresses are kept.
7. **Send** the archive as `fugu-move-<id>.<ext>`. Source, transfer and target
   SHA-256 and sizes must match, else the move fails.
8. **Restore** it on the target, then delete the transport archive there.
9. **Copy the backups** (`backups` rows of the server) the target does not
   have yet, each checked the same way. A backup file missing on the source is
   skipped with a warning.
10. **Unpark the target**: flags and tasks as they were on the source.
11. **Switch** the panel (`servers.node_id`, IP) in one transaction, only if
    the server is still on the source node.
12. **Proxies**: with the network screen enabled, every proxy whose server
    list has the server gets the address for the new node in its config files
    and, when it runs BeaconLabsVelocity 1.9.0+, at runtime
    (`labsvelocity servers unregister/register`), so players reach it without
    a proxy restart. Others pick the new address up at their next restart.
    When the moved server is a proxy, its own server list is re-addressed from
    the new node. A failure here is a warning.
13. **Start** it on the target when asked, by default when it was running.

While a move runs, the panel refuses everything that changes the server
(`409 ErrServerMoving` on non-GET `/api/servers/:id/...` requests, automation
and network steps, SFTP logins), scheduled backups skip it, and a second move
is refused. A server the network screen is tearing down is not moved, and a
temporary server (spun up with a teardown time or "tear down when empty") is
not torn down while it moves: the teardown waits and runs on the new node
afterwards.

**Failure before the switch** undoes everything: the copy and files on the
target are deleted (or re-parked when it was an old copy), the archive on the
source is deleted, the source gets its flags and tasks back and is started
again if it was running. **After the switch** a failure only adds a warning:
the server lives on the target.

The move record (`fugu_server_moves`) stores each step's progress. When the
panel stops during a move, the move is undone on the next start (after the
nodes answer, up to 30 minutes); a move that had already switched is marked
done with a warning.

## Rolling back

`POST /api/moves/:id/rollback` switches the server back to the old copy of the
newest move that switched it, without copying anything: changes made on the
new node since the move are **not** carried back. It parks the server on the
new node (it becomes the old copy of the rollback, which can itself be removed
or replaced by a later move), unparks the old copy, points the proxies back at
it (as in step 12) and starts it when the server was running. With `force` the rollback works while the new node is
down; its copy there is marked `stale` and parked as soon as the node answers
again (checked every 5 minutes).

## Removing the old copy

`POST /api/moves/:id/cleanup` deletes the old copy, the move's archive and the
backups copied away from that node. It is refused while the server runs from
that node. Deleting a server also deletes the old copies its moves left.

## API

All routes need the global `admin` scope.

| Route | |
| --- | --- |
| `GET /api/moves?serverId=&limit=` | Moves, newest first (`FuguServerMove`). |
| `POST /api/moves/check` | `{serverId, nodeId}` → `FuguServerMoveCheck` (`ready`, `problems`, `warnings`, `running`, `backups`, `ip`, `newIp`, `replacesMoveId`). |
| `POST /api/moves` | `{serverId, nodeId, start?}` → 202 with the move. `start` omitted: start it when it was running. |
| `GET /api/moves/:id` | One move with its log. |
| `POST /api/moves/:id/rollback` | `{start?, force?}` → 202 with the rollback (a move of kind `rollback`). |
| `POST /api/moves/:id/cleanup` | Removes the old copy → the move. |

Errors: `ErrMoveSameNode` (400), `ErrMoveNotPossible`, `ErrMoveRunning`,
`ErrMoveNotReversible`, `ErrMoveCleanupRefused` (409),
`ErrMoveNodeUnreachable`, `ErrMoveNodeUnsupported` (502), `ErrServerMoving`
(409 on other routes while a server moves). Audit actions: `server.move`,
`server.move.rollback`, `server.move.cleanup`.

### Network action `move`

`POST /api/network/plan` with `{"action": "move", "request": {...}}`, needs
`network.edit` and the global `admin` scope:

```json
{ "server": "lobby", "nodeId": 3, "start": true, "keepAddresses": false, "restartProxies": "none" }
```

The plan has the move step, then one step per proxy whose server list has the
server, with the address that proxy should use for the new node (as for
spin-ups: loopback on the same node, else the addresses known for the node).
A proxy with BeaconLabsVelocity 1.9.0+ re-registers the server at runtime;
others use the new address after a restart (`restartProxies`: `none`,
`restart`, `when-empty`). When the moved server is a proxy, its own server
list is re-addressed from its new node before it starts.

## Tests

- `servermove/*_test.go`: in-memory daemons; every step failing, undo, crash
  recovery, rollback (also forced), move back, cleanup, kill after the stop
  timeout, IP mapping.
- `network/action_move_test.go`: plan, job, rollback, failed move, moving a
  proxy, proxy configs and runtime after a move from the Admin tab, temporary
  servers.
- `web/tests/servermove_test.go`: admin-only routes (also on the network
  screen), errors, the 409 guard.
- `make test-server-move` (`scripts/test/server-move-e2e.sh`,
  `tools/movecheck`): a panel and a second node as real processes; moves a
  running server with files, a task and a backup, checks both data folders,
  rolls back, moves again onto the old copy, removes the old copy, deletes
  the server.
