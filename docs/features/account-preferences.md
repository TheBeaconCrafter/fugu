# Account preferences and the contextual sidebar

Fugu addition, frontend only. No new endpoint, table, migration or config
key: everything is stored in the upstream per-user key/value store
(`GET /api/userSettings`, `PUT /api/userSettings/{key}` with
`{"value": "<string>"}`, scope `login`, values up to 4000 characters).
Upstream panels and clients ignore the extra keys.

- Code: `client/frontend/src/utils/preferences.js` (keys, defaults,
  validation, date formatting), `plugins/preferences.js` (reactive store,
  `inject('preferences')`), `utils/contextNav.js` (sidebar contexts and the
  server / account section lists), `utils/avatar.js` (initials, crop
  geometry, encoding), `components/ui/Sidebar.vue`, `components/ui/Avatar.vue`,
  `components/user/AvatarCropper.vue`, `views/self/*`.
- Tests: `utils/preferences.test.js`, `utils/contextNav.test.js`,
  `utils/avatar.test.js`, `utils/format.test.js`.

## Keys

| Key | Value | Kept in localStorage too |
| --- | --- | --- |
| `fugu.sidebarMode` | `contextual` (default) or `classic` | yes |
| `fugu.locale` | locale id such as `de_DE`, empty = browser | yes |
| `fugu.timezone` | IANA zone such as `Europe/Berlin`, empty = browser | yes |
| `fugu.dateFormat` | `auto` (language), `iso`, `dmy`, `mdy` | yes |
| `fugu.timeFormat` | `auto`, `24h`, `12h` | yes |
| `fugu.console` | JSON `{"fontSize":"sm\|md\|lg","wrap":bool,"scrollback":1000\|2000\|5000\|10000}` | yes |
| `fugu.notifications` | JSON `{"serverStopped":bool,"installFinished":bool}` | no |
| `fugu.displayName` | up to 64 printable characters | no |
| `fugu.avatar` | `data:image/(webp\|jpeg\|png);base64,...`, at most 4000 characters | no |
| `fugu.avatarSource` | `auto` (Gravatar, initials when there is none), `initials`, `upload` | no |

Reading: the backend value wins; when a key is absent there (never saved,
request failed, logged out) the localStorage copy under `fugu.pref.<name>`
is used for the device level keys, then the default. Invalid values are
normalized to the default, so a hand-edited key can't break the UI.
Personal keys are never read from localStorage, so the next person on the
same browser doesn't inherit them.

The profile picture is cropped to a square in the browser and encoded as
WebP (JPEG where WebP encoding isn't available), stepping down from 128px
and quality 0.85 until it fits the 4000 character limit. It is only shown
to its owner (top bar, sidebar, account page); other users still see the
Gravatar or initials in the users list.

## Contextual sidebar

`sidebarContextFor(route, mode)` returns `server` on `ServerView`, `account`
on `Self` and `main` everywhere else (always `main` in classic mode).
`App.vue` puts `shell-ctx-<context>` on `#root` and passes the context to
the sidebar. Server sections are filtered with the server's own scope check
(`server.hasScope`), account sections with the session scopes, using the
same rules as the tab bars. Sections are `#hash` links: `Tabs.vue` with
`anchors` now follows `route.hash` and writes it with `router.replace`, so
the sidebar and the tab bar always agree, and hash only navigations keep
the scroll position.

In contextual mode the pages hide their own tab bar on every screen size
(`components/sidebar.scss`): on phones and tablets the sidebar is the
navigation drawer behind the menu button and lists the same sections, so
the tab bar would only repeat it. Classic mode keeps the tab bars.

## When a profile backend lands

If a dedicated profile API (for example an avatar upload endpoint) is
added later, only `plugins/preferences.js` (and the picture upload in
`views/self/Profile.vue`) need to change; components read preferences
through the store.
