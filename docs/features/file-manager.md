# File manager (Fugu)

The server file manager (`#files` tab on a server page) keeps the upstream
features (browse, edit, upload, archive, extract, download, delete) and adds
drag and drop and a move/rename action. Everything that changes files needs
`server.files.edit`.

## Web UI

- **Upload by drag and drop**: drop files or whole folders from the OS onto
  the file list to upload them into the current folder. Folders are walked
  recursively (including empty sub folders, which are created). A dashed
  overlay shows the target path while files are dragged over the card.
- **Existing files are never replaced silently**: before an upload (upload
  file or folder button, or drag and drop) the target folder is read again
  and compared with what is being uploaded. If names already exist, one
  dialog lists them: *Overwrite all* (or *Overwrite N files* after
  unchecking some), *Skip existing* (upload only the new files) or *Cancel*.
  A single conflict shows just *Overwrite*, *Skip existing*, *Cancel*.
  Dropped or uploaded folders are checked recursively: a sub folder is only
  read when its parent listing says it exists, at most 25 folders per
  upload (deeper ones upload as before). A file where a folder exists, or a
  folder where a file exists, can't be replaced and is listed as skipped.
- **Move by drag and drop**: drag a row onto a folder row, onto the `..` row
  (parent folder) or onto a breadcrumb (including the root icon). When the
  dragged row is selected, the whole selection moves. The target gets the
  accent tint and a 1px ring; dropping onto the item itself, into its own
  sub folder or onto the folder it is already in is not allowed (no
  highlight, "no drop" cursor). Row drags carry the
  `application/x-fugu-files` data type, so they never trigger the upload
  overlay.
- **Move or rename (keyboard)**: the row menu (`⋯`, right click, hotkey `m`
  inside the menu) has *Move or rename*: edit the full path, absolute from
  the server root (`/plugins/a.jar`) or relative to the current folder
  (`../a.jar`, `new-name.txt`). With a selection, the toolbar has *Move N
  files* (`f s m`), which asks for a target folder. An existing target is
  never replaced silently: the single-item dialog asks before replacing,
  drag and drop reports the conflict.
- **Upstream nodes**: a node that runs an upstream PufferPanel daemon answers
  the move request with `501`; the UI then says that the node doesn't support
  moving files. Uploads work everywhere.

Code: `client/frontend/src/components/server/Files.vue`,
`components/server/files/Upload.vue`, helpers in `utils/files.js` (tests in
`utils/files.test.js`; upload conflicts: `collectListings`,
`findUploadConflicts`, `resolveUploadConflicts`), row menu placement in `components/ui/ContextMenu.vue`
and `utils/contextMenu.js`.

## API

`POST /api/servers/{id}/file/{path}` (scope `server.files.edit`), proxied to
`POST /daemon/server/{id}/file/{path}`. Upstream daemons return
`501 Not Implemented` for this route; Fugu daemons list `fugu-file-move` in
`GET /daemon/features`.

```json
{ "action": "move", "to": "plugins/old/a.jar", "overwrite": false }
```

- `to` is relative to the server root (a leading `/` is allowed). Paths that
  contain a `..` segment are rejected, as are the root itself and the
  source path.
- Missing parent folders of the target are created.
- `overwrite` (optional, default `false`) replaces an existing target.

| Status | Meaning |
| --- | --- |
| `204` | moved |
| `400` | bad body, unknown `action`, empty or invalid `to`, traversal, folder into itself |
| `404` | source does not exist |
| `409` | target exists (without `overwrite`), or a parent of the target is a file |
| `501` | upstream daemon |

The move runs through the server's sandboxed file system
(`files.FileServer.Rename`, `openat2` with `RESOLVE_BENEATH` on Linux), so it
cannot leave the server folder even through symlinks. Handler:
`web/daemon/files_move.go`; JS client: `server.moveFile(id, from, to,
overwrite)` and `Server.moveFile(from, to, overwrite)` in
`client/api/src/servers.js`.
