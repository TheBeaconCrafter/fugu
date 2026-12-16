# Identity: node nicknames, server slugs, banners and icons

Fugu addition. Everything here is additive: upstream PufferPanel clients keep
working and simply ignore the new fields. Only the panel is involved; no daemon
or websocket protocol changes, so remote upstream daemons are unaffected.

- Code: `identity/` (slug rules, image checks, storage), `services/identity.go`,
  `web/api/identity.go`, `models/identityview.go`, view fields in
  `models/nodeview.go` and `models/serverview.go`.
- Database: migration `fugu-identity-20261215-nickname-slug-images` adds
  `nodes.nickname`, `servers.slug`, `servers.banner_image`, `servers.icon_image`
  and the unique index `idx_servers_slug` (filtered on SQL Server so several
  servers can have no slug).
- Config: optional `panel.data.images` (default `images`, relative to
  `daemon.data.root`), where uploaded images are stored.
- Scope: new server scope `server.identity.edit`. The edit endpoints accept it
  **or** `server.name.edit`, so people who can rename a server can also manage
  its identity without new grants. New servers grant `server.identity.edit` to
  their users next to the other default scopes.
- JS client: `client/api/src/servers.js` and `client/api/src/nodes.js` (methods
  listed below).

## Node nicknames

An optional display name for a node, so the UI doesn't have to show a hostname.

Fields on every node view (`GET /api/nodes`, `GET /api/nodes/{id}`, the
`node` object inside server views, and now also the `POST /api/nodes`
response):

| Field | Type | Notes |
| --- | --- | --- |
| `nickname` | string | Always present, `""` when unset. |
| `displayName` | string | Read-only: `nickname`, else `name`, else `publicHost`. Use this as the label. |

Setting it: `PUT /api/nodes/{id}` (scope `nodes.edit`) or `POST /api/nodes`
(scope `nodes.create`) with `"nickname"` in the body.

- Leave `nickname` out to keep the current value; send `""` to clear it.
- Surrounding whitespace is trimmed. At most 100 characters, printable only
  (any language and emoji are fine; control characters and newlines are not).
  Errors: 400 with `ErrFieldMustBePrintable` or `ErrFieldLength`
  (`metadata.field = "nickname"`).
- The local node (id 0) accepts only `nickname`: it is saved to the config key
  `panel.localNode.nickname` (the node isn't stored in the database). Its other
  fields come from the panel settings (master URL, SFTP host) and are ignored.

JS: `api.node.setNickname(id, nickname)`, `api.node.getDisplayName(node)`;
`api.node.update(id, node)` passes `nickname` through as well.

UX notes: show `displayName` everywhere a node is named (server cards, node
list, server creation). In the node edit form, put "Nickname" above the
technical name with the hostname as placeholder. Regular users see
`displayName` of their servers' node too (the node id and private host stay
scrubbed).

## Server slugs

An optional, unique, human-friendly, URL-safe secondary identifier per server,
e.g. `survival-smp`.

Rules (enforced by the API, after trimming and lowercasing the input):

- 3 to 48 characters, `a-z`, `0-9` and single hyphens; must start and end with
  a letter or digit (`^[a-z0-9]+(-[a-z0-9]+)*$`).
- Not a reserved word (`admin`, `new`, `settings`, `servers`, `by-slug`,
  `api`, `files`, `console`, ...; full list in `identity/slug.go`).
- Not 8 hex characters (that is what server IDs look like), and not equal to
  any existing server's identifier.
- Unique across all servers (case-insensitive since slugs are lowercase).

Why a separate route instead of accepting slugs in `/api/servers/{id}`:
server identifiers are not guaranteed to be 8-character hex. Upstream's
`PUT /api/servers/{id}` accepts any identifier and old installs have
uppercase ones, so a slug could match a real identifier and an `{id}` route
could resolve to the wrong server, which is a permission risk. Lookups by
slug therefore have their own route, and every existing `{id}` route keeps
taking identifiers only.

Endpoints:

| Method and path | Scope | Request | Response |
| --- | --- | --- | --- |
| `GET /api/servers/by-slug/{slug}[?perms]` | `server.view` on that server | | 200: same as `GET /api/servers/{id}` (`{server, permissions}`) |
| `PUT /api/servers/{id}/slug` | `server.identity.edit` or `server.name.edit` | `{"slug": "survival-smp"}` (`""` removes it) | 200: identity |
| `DELETE /api/servers/{id}/slug` | `server.identity.edit` or `server.name.edit` | | 200: identity |

- The by-slug lookup is case-insensitive and answers **404 both for unknown
  slugs and for servers you can't view**, so it doesn't reveal which slugs
  exist.
- Errors from `PUT`: 400 `ErrSlugInvalid`, 400 `ErrSlugReserved`, 409
  `ErrSlugTaken`.
- `slug` is included in server views (`GET /api/servers`,
  `GET /api/servers/{id}`) when set and left out otherwise.

JS: `api.server.getBySlug(slug, withSocket = true)`,
`api.server.setSlug(id, slug)`, `api.server.removeSlug(id)`; on a `Server`
instance: `server.slug`, `server.setSlug(slug)`, `server.removeSlug()`.

UX notes: in the router, accept `/server/<slug>` next to `/server/<id>`.
Try `getBySlug` only when the segment is not an existing identifier, or
better, link with the slug only when the server view has one. Validate in the
form with the regex above for instant feedback, show the API error on save
(409 means "already taken"), and show a preview like `…/server/survival-smp`.

## Custom banners and icons

Per-server custom pictures. Without one, the UI keeps the current look: the
bundled hero `/img/heros/<icon>.jpg` of the template icon as banner (given as
`defaultBannerUrl`) and the template icon.

Fields on server views (`GET /api/servers`, `GET /api/servers/{id}`,
by-slug), all left out when unset:

| Field | Notes |
| --- | --- |
| `bannerUrl` | Custom banner, e.g. `/api/servers/ab12cd34/banner?v=0123456789abcdef`. |
| `iconUrl` | Custom icon, same form. |
| `defaultBannerUrl` | `/img/heros/<icon>.jpg` when the server has a template icon. Not every icon has a bundled hero, so handle `onerror`. |

Endpoints (`{kind}` is `banner` or `icon`):

| Method and path | Scope | Request | Response |
| --- | --- | --- | --- |
| `GET /api/servers/{id}/{kind}` | `server.view` | | 200 image, 404 when there is no custom image |
| `POST /api/servers/{id}/{kind}` | `server.identity.edit` or `server.name.edit` | `multipart/form-data`, image in field `file` | 200: identity |
| `DELETE /api/servers/{id}/{kind}` | `server.identity.edit` or `server.name.edit` | | 200: identity (back to the default) |

The identity response of the slug and image endpoints is
`{ "slug"?, "bannerUrl"?, "iconUrl"?, "defaultBannerUrl"? }`.

Upload rules:

| | Banner | Icon |
| --- | --- | --- |
| Max file size | 5 MiB | 1 MiB |
| Max dimensions | 4096 × 4096 | 1024 × 1024 |

- Accepted: PNG, JPEG, GIF (also animated), WebP (also animated). The type
  is detected from the file content. File names and client content types are
  ignored. SVG and anything else are refused (415 `ErrImageType`).
- PNG and JPEG are decoded and re-encoded, which removes all metadata (EXIF,
  GPS, text chunks) and anything appended to the file. JPEG EXIF orientation
  is not applied, so rotate pictures before uploading. Animated PNGs become
  still images.
- GIF and WebP are parsed block by block and rebuilt from the image data
  only, so comments, EXIF, XMP and ICC profiles are removed. GIFs are fully
  decoded to check them. WebP bitstreams are passed through, since Go has no
  WebP decoder.
- Errors: 413 `ErrImageTooLarge`, 415 `ErrImageType`, 400 `ErrImageInvalid`
  (corrupt), 400 `ErrImageDimensions`, 400 `ErrImageMissingField`.
- A failed upload leaves the current image in place. Replacing an image
  deletes the old file. Deleting a server deletes its images.

Serving:

- Auth works with the bearer token **or** the `puffer_auth` cookie, so the
  URLs can go straight into `<img src>` in the panel.
- Headers: correct `Content-Type`, `X-Content-Type-Options: nosniff`,
  `Content-Security-Policy: default-src 'none'; sandbox`, an `ETag` (the
  content hash), `If-None-Match` → 304.
- When the `v` query parameter matches the current image,
  `Cache-Control: private, max-age=31536000, immutable`; otherwise
  `private, no-cache`. Always use the URL from the view, because a new upload
  changes `v`.
- Stored at `<panel.data.images>/servers/<server id>/<kind>-<hash>.<ext>`.
  File access goes through `os.Root`, and only names the panel generated are
  accepted.

JS: `api.server.uploadImage(id, kind, file, onUploadProgress)`,
`api.server.resetImage(id, kind)`, the shortcuts
`uploadBanner/resetBanner/uploadIcon/resetIcon(id, …)`, and
`api.server.getBannerUrl(serverView)` (custom, else default). On a `Server`
instance: `server.bannerUrl`, `server.iconUrl`, `server.defaultBannerUrl`,
`server.uploadImage(kind, file)`, `server.resetImage(kind)`,
`server.getBannerUrl()`. These update the instance fields from the response.

UX notes:

- Banner: wide, 3:1 or 16:5 works well with the current server card crop;
  suggest ≥1200 px wide. Icon: square, suggest 256 × 256.
- Offer "Upload", "Reset to default" (only when `bannerUrl`/`iconUrl` is
  set), drag and drop, and a client-side preview (`URL.createObjectURL`)
  before upload. Check size and type client-side for fast feedback, but rely
  on the API errors.
- Show the edit controls only when
  `server.hasScope('server.identity.edit') || server.hasScope('server.name.edit')`.
- The permission editor (`components/server/Users.vue`) doesn't list
  `server.identity.edit` yet; add it next to `server.name.edit` (the i18n key
  `scopes.server-identity-edit` already exists in `en_US`).
- Node images aren't implemented. Node ids are hidden from regular users, so
  serving them would need a different design.
