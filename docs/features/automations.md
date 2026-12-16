# Automations

Automations are a Fugu addition. An automation is a global, multi-step
workflow that runs against a set of servers. Examples are "warn the players,
stop the server, wait until it is offline and start it again", or "back up
every server on node X at 04:00".

- Engine: `automations/` (panel side).
- API: `web/api/automations.go`, under `/api/automations`.
- Models: `models/automation.go` and `models/automationview.go`.
- Migration: `fugu-automations-20261215-tables`.
- JS client: `client/api/src/automations.js`, available as `api.automation`.

This document is for UI agents and API users. It covers the data model, the
endpoints, the scopes and notes on what the UI needs.

## Compatibility

- All changes are additive: three new tables, new endpoints, new scopes and
  new optional config keys. No upstream route, field or migration changed.
- The engine runs on the panel. It only uses daemon endpoints that upstream
  PufferPanel v3 daemons already have:
  `POST /daemon/server/:id/console`, `/start`, `/stop`, `/restart`, `/kill`,
  `GET /status`, `GET /query`, `POST /backup/create`. Remote upstream nodes
  need no changes. If a node has no query support (404/204), the player count
  counts as "unknown" (see the condition step).
- The per-server schedules of the daemon (`servers/scheduler.go`, the
  `/api/servers/:id/tasks` endpoints) are unchanged and keep working.
  Automations are a separate, panel-wide engine. Both use the same cron
  library (gocron).

## Configuration (`config.json`, all optional)

| Key | Default | Meaning |
| --- | --- | --- |
| `panel.automations.enable` | `true` | Start the engine. When it is off, CRUD still works but runs return 503. |
| `panel.automations.maxConcurrentRuns` | `4` | Number of runs that execute at the same time. Further runs wait as `queued`. |
| `panel.automations.runRetention` | `50` | Number of top-level runs kept per automation. Older ones are deleted. `0` keeps all runs. |
| `panel.automations.statusPollSeconds` | `30` | How often server states are polled for `server.started` and `server.stopped` events. The minimum is 5. `0` turns the events off. |

The `PUFFER_PANEL_AUTOMATIONS_*` and `FUGU_PANEL_AUTOMATIONS_*` environment
variables also work, for example `FUGU_PANEL_AUTOMATIONS_ENABLE=false`.

## Scopes and visibility

| Scope | Allows |
| --- | --- |
| `automations.view` | Listing automations, the schema, the templates and runs |
| `automations.edit` | Creating, updating and deleting automations |
| `automations.run` | Running automations manually and cancelling runs |

All three are global (non-server) scopes. `admin` includes them. Only admins
have them by default. Grant them to other users on purpose.

- **Visibility.** Users with the global `admin` scope see every automation.
  Other users see only the automations they **own**. The owner is the user
  who last saved the automation. Other users' automations return `404`, so
  their IDs cannot be probed. Runs are visible when their automation is
  visible.
- **Owner permissions.** Cron and event runs act with the owner's server
  permissions. Manual runs check both the owner and the calling user.
- **Per-server checks when a run starts.** For every target server, each user
  needs `server.view`. Servers a user cannot view are left out of the run
  without a trace, so their names never appear. Each user also needs the
  scopes the steps require (see `scopes` per step type in the schema). If a
  scope is missing, that server's steps are `skipped` with the error
  `permission denied: missing <scope>`. If every server is denied, the run
  fails.
- **Checks when saving.** Every server listed explicitly in `targets.servers`
  must exist and be visible to the user saving it. Otherwise the API returns
  `400 ErrAutomationInvalid` (unknown and invisible servers get the same
  answer). The user also needs every scope the steps require on those
  servers, or the API returns `403 ErrAutomationTargetPermission` with
  `metadata.server` and `metadata.scope`. Explicit nodes must exist. A
  `runAutomation` step must point at an automation the user can see.
- **Selector targets.** `all`, `nodes` and `types` resolve when the run
  starts, then go through the same per-server checks. `all` therefore means
  "all servers the owner (and caller) can access".

## Data model

### Automation (response, `models.AutomationView`)

```json
{
  "id": 3,
  "name": "Nightly restart",
  "description": "",
  "enabled": true,
  "triggers": [{ "type": "cron", "cron": "0 4 * * *", "timezone": "Europe/Berlin" }],
  "targets": { "servers": ["a1b2c3d4"], "nodes": [0], "types": ["minecraft-java"], "all": false },
  "steps": [
    { "id": "s1", "type": "broadcast", "name": "Warn", "timeout": "30s", "onError": "continue",
      "params": { "message": "Restart in {{minutes}} minutes" } }
  ],
  "options": { "targetMode": "parallel", "maxParallel": 2, "allowOverlap": false },
  "variables": { "minutes": "5" },
  "ownerId": 1,
  "createdAt": "2026-12-15T12:00:00Z",
  "updatedAt": "2026-12-15T12:00:00Z",
  "nextRunAt": "2026-12-16T03:00:00Z",
  "running": false
}
```

- `nextRunAt` is the next cron fire time. It is `null` when the automation is
  disabled or has no cron trigger.
- `running` is true while a run of this automation is queued or running.
- Fields that are empty may be left out of `targets` and of a step (`id`,
  `name`, `timeout`, `onError` and `params` are optional).

### Input (`POST` / `PUT` body, `models.AutomationInput`)

The input has the same fields as the response without `id`, `ownerId`,
timestamps, `nextRunAt` and `running`. `PUT` replaces the whole automation.
Runs already in progress keep the old definition.

Validation (`400 ErrAutomationInvalid`, `metadata.field` names the field, for
example `steps[2].params.duration`):

- `name` is required, at most 100 characters, and has no control characters.
  `description` is at most 1000 characters.
- At most 20 triggers and at most 50 steps, and there must be at least one
  step. Each selector holds at most 500 entries.
- `triggers[].type` is `cron` (with `cron`, an optional `timezone` as an IANA
  name, and 5 fields or a descriptor like `@daily`; no `TZ=` prefix) or
  `event` (with `event`).
- `targets.servers[]` are server IDs (`[A-Za-z0-9_-]{1,20}`). `targets.nodes[]`
  are node IDs, where `0` is the panel's local node. `targets.types[]` are
  server types, such as `minecraft-java`. The selectors are combined as a
  union. With `all: true`, every server is a candidate.
- `steps[].timeout` is a Go duration from `1s` to `24h`. When it is empty,
  the step type's `defaultTimeout` applies.
- `steps[].onError` is one of:
  - `abort` (default): skip this server's remaining steps. The server fails.
  - `continue`: go on with the next step. The step shows
    `continuedOnError: true`.
  - `abortRun`: cancel every server of the run. The run fails.
- `steps[].params` are checked strictly against the step type's schema.
  Unknown keys are rejected, which catches typos.
- `options.targetMode` is `sequential` (default, one server after another) or
  `parallel`. `options.maxParallel` is from 0 to 100, where 0 means no limit.
  `options.allowOverlap` allows a new run while one is still active.
  Otherwise the new run gets `409 ErrAutomationRunning`.
- `variables` holds at most 50 entries. Names match
  `[A-Za-z_][A-Za-z0-9_]{0,63}` (no dots; built-in names are reserved).
  Values are at most 500 characters with no line breaks.

### Triggers and events

- Manual runs through the API are always possible, also for disabled
  automations. They need no trigger.
- `cron` triggers fire only while the automation is enabled.
- `event` triggers (see `events` in the schema):
  - `panel.startup`: runs once after the panel starts (after a 15 s delay so
    nodes are reachable), against every target.
  - `server.started` / `server.stopped`: a target server changed state. The
    run covers **only that server**. This is detected by polling `/status`.
    `server.stopped` also covers crashes. The first poll after a start only
    records the state.

### Templating

Step texts support `{{name}}` placeholders: command lines, broadcast
messages and formats, and backup names. Unknown placeholders stay as they
are. Substituted values never contain control characters, so a server name
cannot inject a second console command.

- Built-ins (`variables` in the schema): `server.id`, `server.name`,
  `server.type`, `server.node`, `automation.id`, `automation.name`, `run.id`,
  `run.trigger`, `date`, `time`, `datetime` and `timestamp`.
- User variables have three sources, and later ones override earlier ones:
  the automation's `variables`, the `variables` of a manual run, and the
  `params.vars` of a command or broadcast step. A step's `vars` may
  reference other variables. For example, `{{minutes}}` works with
  `"vars": {"minutes": "5"}`.

### Step types

`GET /api/automations/schema` returns every step type with a JSON schema
(draft-07 style, `additionalProperties: false`) for its `params`. Build the
form from it. Each entry has `type` (the key), `name`, `description`,
`category` (`console`, `flow`, `power` or `data`), `defaultTimeout`, `schema`
and `scopes`. Durations use `format: "duration"` with a pattern.

| Type | Params | Notes |
| --- | --- | --- |
| `command` | `commands[]` (1-20, no line breaks), `interval?`, `vars?` | Sends console commands. Needs `server.console.send`. |
| `broadcast` | `message`, `format?` (must contain `{{message}}`), `vars?` | Without `format`, the command comes from the server type: `broadcastFormats` (matched as a prefix of the type), with the fallback `defaultBroadcastFormat` = `say {{message}}`. |
| `wait` | `duration` | Waits. A step timeout shorter than `duration` makes the step fail. |
| `waitUntil` | `state` (`online`/`offline`), `timeout?` (5m), `pollInterval?` (5s) | Polls `/status` until the state is reached. Fails after the timeout. |
| `power` | `action` (`start`, `stop`, `restart`, `kill`) | `stop` returns once the stop was requested. Follow it with `waitUntil offline`. |
| `backup` | `name?` (default `{{automation.name}} {{datetime}}`) | Creates a daemon backup and records it like `POST /api/servers/:id/backup/create`. The daemon refuses backups of running servers. Goes through the `automations.BackupProvider` interface, so a richer backups feature can replace it. |
| `condition` | `check` (`online`, `offline`, `players`), `operator?`, `value?`, `onFalse?` (`skipRemaining`, `skipNext`, `fail`), `skipCount?`, `whenUnknown?` | `players` uses the game query, where `whenUnknown` decides the result when there is no query. `skipRemaining` ends this server's pipeline as successful, with the remaining steps `skipped`. |
| `runAutomation` | `automationId`, `target?` (`current`, `own`) | Runs another automation inline and waits for it. `current` runs it on the current server, `own` on its own targets. The limit is 5 levels; cycles are rejected. The nested run has its own run record with `parentRunId`. |

### Built-in templates

`GET /api/automations/templates` returns starting points. Each has `key`,
`name`, `description` and `automation` (an `AutomationInput` with empty
targets). The UI should let the user pick targets and then `POST` it.

- `restart-with-warning`: condition online → broadcast "Server restarting in
  5 minutes" → wait 4m → broadcast "Server restarting in 1 minute" → wait 1m →
  stop → wait until offline → start.
- `backup-with-downtime`: a daily cron at 04:00 that stops the server, backs
  it up and starts it again.
- `restart-when-empty`: restarts only when the player count is 0.

## Runs

Runs are durable records in `automation_runs` and `automation_run_steps`. Each
run has one step record per step and per target server.

- **Run statuses:** `queued` (waiting for a concurrency slot), `running`,
  `succeeded`, `failed`, `cancelled` and `interrupted`.
- **Step statuses:** `pending`, `running`, `succeeded`, `failed`, `skipped`,
  `cancelled` and `interrupted`.
- **Target status** (computed): `running`, `pending`, `succeeded`, `failed`,
  `skipped`, `cancelled` or `interrupted`.
- **Restarts.** Runs still active when the panel stops become `interrupted`.
  Runs left `queued` or `running` by a crashed panel are marked `interrupted`
  ("interrupted by panel restart") on the next start. They are not resumed.
- **Logs.** Each step keeps up to 32 KiB of timestamped log lines, such as
  `> say Server restarting in 5 minutes` or `server is offline`.
- **Failures.** When a run fails, `error` names the first failing server and
  step.

### Run (`models.AutomationRunView`)

```json
{
  "id": "0b7c1f5e-1a2b-4c3d-8e9f-0123456789ab",
  "automationId": 3, "automationName": "Nightly restart",
  "trigger": "manual", "triggeredBy": 1, "parentRunId": null,
  "status": "running", "error": "",
  "createdAt": "...", "startedAt": "...", "finishedAt": null
}
```

`trigger` is `manual`, `cron`, `event:<name>` or `automation` (a nested run).

### Run detail (`models.AutomationRunDetailView`)

The detail is a run plus `targets`:

```json
{
  "...run fields": "...",
  "targets": [
    { "serverId": "a1b2c3d4", "serverName": "Survival", "status": "running",
      "steps": [
        { "index": 0, "type": "broadcast", "name": "Warn", "status": "succeeded", "error": "",
          "logs": ["12:00:00 > say Restart in 5 minutes"], "startedAt": "...", "finishedAt": "...",
          "continuedOnError": false }
      ] }
  ]
}
```

## Endpoints

Every endpoint requires a bearer token or session. Errors use the standard
envelope `{"error": {"msg", "code", "metadata"}}`.

| Method | Path | Scope | Body | Response |
| --- | --- | --- | --- | --- |
| GET | `/api/automations` | `automations.view` | none | `200 Automation[]`, sorted by name |
| POST | `/api/automations` | `automations.edit` | `AutomationInput` | `200 Automation` (the caller becomes the owner) |
| GET | `/api/automations/schema` | `automations.view` | none | `200 AutomationSchema` |
| GET | `/api/automations/templates` | `automations.view` | none | `200 AutomationTemplate[]` |
| GET | `/api/automations/export?ids&download` | `automations.view` | none | `200` YAML `AutomationList` (`application/yaml`); `404` for an unknown or invisible id |
| POST | `/api/automations/import` | `automations.edit` | `{yaml, dryRun?}` | `200 {dryRun, items: [{name, action, id?, notes?}]}`; `400 ErrAutomationInvalid` |
| GET | `/api/automations/runs?page&limit&status` | `automations.view` | none | `200 {runs, paging}` (all visible automations) |
| GET | `/api/automations/runs/:runId` | `automations.view` | none | `200 AutomationRunDetail` |
| POST | `/api/automations/runs/:runId/cancel` | `automations.run` | none | `204`; `409 ErrRunNotActive` if the run is not active |
| GET | `/api/automations/:id` | `automations.view` | none | `200 Automation` |
| PUT | `/api/automations/:id` | `automations.edit` | `AutomationInput` | `200 Automation` (the caller becomes the owner) |
| DELETE | `/api/automations/:id` | `automations.edit` | none | `204` (cancels active runs and deletes the run history) |
| POST | `/api/automations/:id/run` | `automations.run` | optional `{servers?: string[], variables?: {}}` | `202 AutomationRun`; `409 ErrAutomationRunning`; `503 ErrAutomationEngineUnavailable` |
| GET | `/api/automations/:id/runs?page&limit&status` | `automations.view` | none | `200 {runs, paging: {page, size, total}}` |

- Paging: `page` starts at 1. `limit` defaults to 20, with a maximum of 100.
  `status` filters by run status, and an unknown status returns 400.
- `servers` in a manual run limits the run to some of the automation's
  targets. It cannot add servers.

JS client (`api.automation`): `list()`, `get(id)`, `create(input)`,
`update(id, input)`, `delete(id)`, `getSchema()`, `getTemplates()`,
`run(id, {servers, variables})`, `listRuns(id, page, limit, status)`,
`listAllRuns(page, limit, status)`, `getRun(runId)`, `cancelRun(runId)`,
`exportYaml(ids?)` (text) and `importYaml(yaml, dryRun)`. `importYaml` throws
400 answers as the raw axios error, without the global error toast.

## Export and import

`GET /api/automations/export?ids=1,2` writes the automations as YAML. All
visible automations are written when `ids` is empty, and `?download` adds a
`Content-Disposition`. The format is Fugu's own, not part of the
PufferPanel API:

```yaml
apiVersion: fugu.automations/v1
kind: AutomationList
items:
  - name: Nightly restart
    description: restarts at 4
    enabled: true
    triggers:
      - { type: cron, cron: 0 4 * * *, timezone: Europe/Berlin }
    targets:
      servers:
        - { id: a1b75380, name: Lobby }   # id plus name
      nodes: [0]
      types: [minecraft-java]
    steps:
      - type: runAutomation
        automation: Warn players          # nested automation by name, not automationId
        params: { target: current }
      - { type: wait, params: { duration: 30s } }
    options: { targetMode: parallel, maxParallel: 3 }
    variables: { minutes: "5" }
```

A `runAutomation` step that points to an automation the user cannot see
keeps its bare `params.automationId`. A server the user cannot see is
exported without its name.

`POST /api/automations/import` takes `{ "yaml": "...", "dryRun": true }`:

- Parsing is strict: the `apiVersion` and `kind` above, no unknown fields,
  one document, at most 200 items and 2 MB, and unique names.
- Each item is matched by name among the automations the caller can see.
  One match is updated (`update`, or `unchanged` when nothing differs) and
  the caller becomes its owner. No match is created (`create`). Two
  visible automations with that name are an error.
- Target servers are matched by `id`. If the caller cannot see that id,
  the server is matched by `name`, which must name exactly one server the
  caller can see. The item then gets a note.
- `automation:` in a `runAutomation` step names an automation from the same
  file or an existing visible one. Items are imported in dependency order,
  and a cycle within the file is an error.
- Every item goes through the same validation and permission checks as
  `POST /api/automations`. Error fields are prefixed with the item
  (`items[1].triggers[0].cron`).
- The import runs in one transaction: one bad item saves nothing. A dry run
  goes through every step and then rolls back, so it reports exactly what a
  real import would do. Created items have no `id` in a dry run.

In the UI, the automations list has **Export**, which downloads the list
(only the search matches while searching), and **Import** (with
`automations.edit`). Import opens a dialog: paste or choose a file, then
**Check** runs the dry run and shows each automation as New, Update or
Unchanged with its notes. **Import** then applies it. Errors appear in the
dialog with the field the server named.

## UX notes for the UI

- **List page.** Show name, enabled toggle, triggers (a readable cron string
  plus `nextRunAt`), a target summary, a `running` badge, and "Run now" /
  "Edit". Show "Run now" only with `automations.run` and edit actions only
  with `automations.edit`. Check `/api/self` scopes or handle 403.
- **Editor.** Build the step list with drag and drop. Use the optional step
  `id` as a stable key. The form for each step comes from
  `schema.stepTypes[].schema`, and the common fields (`name`, `timeout`,
  `onError`) from `schema.commonStepSchema`. Show the step's `scopes` as a
  hint. Offer the built-in variables (`schema.variables`) as insertable
  chips in text fields.
- **Targets.** Use pickers for servers (`/api/servers`), nodes
  (`/api/nodes`) and types (the distinct `type` of servers), plus an
  "All servers I can access" toggle. Explain that the selectors are combined.
- **Starting point.** Offer "New from template" from `/templates`. The
  template's `automation` is a complete input. Ask for targets, then save.
- **Errors.** Map `ErrAutomationInvalid` `metadata.field` (for example
  `steps[3].params.duration`) to the form field. Show
  `ErrAutomationTargetPermission` as "You are missing `<scope>` on server
  `<server>`".
- **Run view.** Poll `GET /runs/:runId` every 1-2 s while `status` is
  `queued` or `running`. Render a grid of targets × steps with status icons
  and expandable logs, and add a "Cancel" button while the run is active.
  `skipped` steps with an error explain why (condition, abort, permission).
  `continuedOnError` steps should look like warnings, not failures.
- **History.** Use `/api/automations/:id/runs` per automation and
  `/api/automations/runs` for a global activity feed. Nested runs carry
  `parentRunId`, so link them to their parent.
- **Manual run dialog.** Optionally offer a subset of servers and variable
  overrides (prefilled from the automation's `variables`).

## Web UI

The frontend implements the notes above:

| Route | View | What it does |
| --- | --- | --- |
| `/automations` | `views/AutomationList.vue` | Automations table (on/off switch with `automations.edit`, run now with `automations.run`), "Run history" tab with the global feed, "New automation" with the templates, Export and Import (`components/automation/ImportDialog.vue`). |
| `/automations/new?template=<key>` | `views/AutomationEdit.vue` | Editor, optionally prefilled from a template. |
| `/automations/view/:id` | `views/AutomationView.vue` | Overview, step outline and the automation's run history. |
| `/automations/edit/:id` | `views/AutomationEdit.vue` | Editor with delete. |
| `/automations/runs/:runId` | `views/AutomationRun.vue` | Live run: one tile per target server with step status, durations and logs; polls every 1.5 s while active; cancel. |

Pure logic lives in `utils/automations.js` (editor state <-> input, schema
forms, targets, run status) and `utils/cron.js` (validation, description,
next fire times) and `utils/automationTransfer.js` (export file names,
import summary and errors), all covered by vitest.

