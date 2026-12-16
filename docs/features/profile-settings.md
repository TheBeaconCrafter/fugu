# Personal profile and panel settings

Fugu adds a personal profile (profile picture and preferences) and more panel
settings, grouped so the settings page can show them as tabs. Everything here
is additive: upstream routes, JSON fields, config keys and tables are
unchanged, and the defaults keep upstream behaviour.

This page is the API reference for the UI. All routes live under `/api` and
take the usual session cookie or `Authorization: Bearer` token. Errors use the
standard envelope `{"error": {"msg", "code", "metadata"}}`.

## Profile

### Storage

The preferences are rows in the existing `user_settings` table (one key per
field, string values), so `GET /api/userSettings` also lists them. Keys:

| Profile field | User setting key | Values | Default |
| --- | --- | --- | --- |
| `displayName` | `fugu.displayName` | up to 64 characters, no control characters | `""` (use the username) |
| `timezone` | `fugu.timezone` | IANA name like `Europe/Berlin` | `""` (browser timezone) |
| `locale` | `fugu.locale` | UI locale like `en_US`, `es_419` | `""` (panel default, then browser) |
| `dateFormat` | `fugu.dateFormat` | `auto`, `YYYY-MM-DD`, `DD.MM.YYYY`, `DD/MM/YYYY`, `MM/DD/YYYY` | `auto` |
| `timeFormat` | `fugu.timeFormat` | `auto`, `24h`, `12h` | `auto` |
| `theme` | `theme` (the key the upstream UI already uses) | theme name, up to 100 characters | `""` (panel default theme) |
| `sidebarMode` | `fugu.sidebarMode` | `contextual`, `classic` | `contextual` |
| `console.fontSize` | `fugu.console.fontSize` | 8 to 32 | `14` |
| `console.timestamps` | `fugu.console.timestamps` | boolean | `false` |
| `notifications.loginNewIp` | `fugu.notify.loginNewIp` | boolean | `false` |
| `notifications.serverCrash` | `fugu.notify.serverCrash` | boolean | `false` |
| `notifications.backupFailure` | `fugu.notify.backupFailure` | boolean | `false` |

`PUT /api/userSettings/{key}` validates these keys the same way (400
`ErrFieldInvalid` for a bad value) and refuses keys starting with
`fugu.internal.` (panel-owned, e.g. `fugu.internal.knownLoginIps`). Any other
key is stored as is, as upstream does. Stored values that are invalid (for
example written by an older client) read back as the default.

Notifications:

- `loginNewIp` is delivered: after a password, OTP, passkey or registration
  login from an IP that is not among the user's last 20 login IPs, the panel
  sends the `loginNewIp` email (template `assets/email/login-new-ip.html`).
  The very first recorded login is never reported, and IPs are recorded even
  while the option is off. Session renewal (`/auth/reauth`) does not count.
  Needs a configured email provider.
- `serverCrash` and `backupFailure` are **stored only**. Crashes and scheduled
  backups happen on the daemon, which has no channel to tell the panel yet.
  The UI should hide or mark these two until delivery exists.

### Profile picture

- Upload: `POST /api/self/avatar`, `multipart/form-data`, file in the field
  `avatar`. PNG, JPEG, GIF or WebP, at most 2 MB. The format is decided by
  the magic bytes only (file name and part content type are ignored); SVG and
  anything else is rejected. The picture is cropped to a centered square,
  scaled down to at most 256x256 (never up), and re-encoded as JPEG (opaque)
  or PNG (with transparency). Re-encoding drops all metadata, including EXIF
  location. Animated GIFs keep their first frame. EXIF orientation is not
  applied.
- Remove: `DELETE /api/self/avatar`. The profile falls back to Gravatar.
- Serve: `GET /api/users/{id}/avatar`, any logged-in user (`login` scope), so
  user lists can show pictures. Returns the image with
  `Cache-Control: private, max-age=86400`, an `ETag` (honours
  `If-None-Match` with 304), `X-Content-Type-Options: nosniff` and a
  sandboxing CSP. 404 when the user has no picture or pictures are disabled.
  The `url` in the avatar info carries `?v=<hash>`, so it changes with the
  picture and can be cached.
- Pictures are stored in the `fugu_user_avatars` table (migration
  `fugu-profile-avatars-20261215`) and deleted with the user.
- When `panel.appearance.allowUserAvatars` is off, uploads fail with 403
  `ErrAvatarsDisabled`, serving returns 404 and every profile reports Gravatar.

- Admin change: `POST` or `PUT /api/users/{id}/avatar` (same multipart
  field, validation and processing as the own upload) replaces the stored
  picture and clears a picture or choice set in the web UI
  (`fugu.avatar`, `fugu.avatarSource`), so the new one shows everywhere.
  `DELETE /api/users/{id}/avatar` removes the stored and the web UI picture
  (the user falls back to Gravatar; an `initials` choice is kept). Both need
  `users.info.edit`, answer `AvatarInfo`
  (`{ "source": "upload", "url": "/api/users/3/avatar?v=…", "gravatarUrl": "…" }`),
  404 for an unknown user, 403 `ErrAvatarsDisabled` when pictures are off and
  403 when a non-admin targets an admin, and are written to the audit log
  (`user.avatar.change`, `user.avatar.remove`). The admin user editor's
  Profile tab has Change (with the cropper) and Remove buttons.

Fallback order for the UI: `avatar.url` (upload or Gravatar), then
`avatar.gravatarUrl` if the image fails, then `initials` on a coloured circle.

### Avatar in lists

The web UI keeps the picture a user crops on their profile page in the user
settings (`fugu.avatar`, a PNG/JPEG/WebP data URL of at most 4000 characters)
and their choice in `fugu.avatarSource` (`auto` = Gravatar, `initials`,
`upload`). Lists of other users get an optional `AvatarRef` per user,
computed with two queries per page:

```json
{"source": "upload" | "gravatar" | "initials", "url": "..."}
```

1. `fugu.avatarSource` = `initials`: `{"source": "initials"}`.
2. `upload` with a valid picture: `url` is
   `/api/users/{id}/avatar?v=<hash of the picture>`.
3. otherwise a picture uploaded with `POST /api/self/avatar`, if any.
4. otherwise Gravatar, with `d=404` so the UI falls back to initials.

With `panel.appearance.allowUserAvatars` off, steps 2 and 3 are skipped.
`GET /api/users/{id}/avatar` serves the picture from step 2 (decoded, checked
by its magic bytes and re-encoded like an upload) or step 3. It is on
`GET /api/users/details`, `GET /api/users/{id}/details` (`avatar`),
`GET /api/servers/{id}/user` (`avatar`) and `GET /api/audit` (`actorAvatar`).

### Endpoints

| Method and path | Scope | Description |
| --- | --- | --- |
| `GET /api/self/profile` | `login` | Own profile |
| `PUT /api/self/profile` | `self.edit` | Partial update, returns the new profile |
| `POST /api/self/avatar` | `self.edit` | Upload a picture, returns `AvatarInfo` |
| `DELETE /api/self/avatar` | `self.edit` | Remove the picture, returns `AvatarInfo` |
| `GET /api/users/{id}/profile` | `users.info.view` | Admin read of another user's profile |
| `GET /api/users/{id}/avatar` | `login` | The uploaded picture (binary) |
| `POST`/`PUT /api/users/{id}/avatar` | `users.info.edit` | Admin: replace the user's picture, returns `AvatarInfo` |
| `DELETE /api/users/{id}/avatar` | `users.info.edit` | Admin: remove the user's picture, returns `AvatarInfo` |

`UserProfile` (response of the profile routes):

```json
{
  "displayName": "Jane Doe",
  "timezone": "Europe/Berlin",
  "locale": "de_DE",
  "dateFormat": "auto",
  "timeFormat": "24h",
  "theme": "",
  "sidebarMode": "contextual",
  "console": { "fontSize": 14, "timestamps": false },
  "notifications": { "loginNewIp": true, "serverCrash": false, "backupFailure": false },
  "avatar": {
    "source": "upload",
    "url": "/api/users/3/avatar?v=1f2e3d4c5b6a7980",
    "gravatarUrl": "https://www.gravatar.com/avatar/<md5>?d=mp"
  },
  "initials": "JD",
  "effective": { "locale": "de_DE", "theme": "PufferPanel" },
  "twoFactor": { "enabled": false, "required": true }
}
```

- `avatar.source` is `upload` or `gravatar`.
- `initials`: up to two letters from the display name, or the username.
- `effective`: `locale` and `theme` after falling back to the panel defaults
  (`panel.settings.defaultLocale`, `panel.settings.defaultTheme`). An empty
  effective locale means "use the browser language".
- `twoFactor.enabled`: OTP or at least one passkey. `twoFactor.required`:
  the user is an admin and `panel.security.enforceAdminTwoFactor` is on. When
  `required && !enabled`, show an "enable two-factor" prompt: every route but
  the user's own account settings answers 403 `ErrTwoFactorRequired`.

`PUT /api/self/profile` body (`UserProfileUpdate`): the same fields, all
optional; `console` and `notifications` may be partial. A field that is left
out or `null` keeps its value, an empty string resets a text field to its
default. All fields are validated before anything is stored; a bad field gives
400 `ErrFieldInvalid` with `metadata.field` (e.g. `sidebarMode`,
`console.fontSize`) and `metadata.reason`.

```json
{ "sidebarMode": "classic", "console": { "fontSize": 16 } }
```

## Panel settings

Settings are config keys (`config.json`, `PUFFER_*`/`FUGU_*` env vars), as in
upstream. The schema lives in `config/settings.go`; every setting listed there
is enforced by backend code.

### Endpoints

| Method and path | Scope | Description |
| --- | --- | --- |
| `GET /api/settings` | `settings.edit` | **New.** Groups and every setting with metadata and value |
| `POST /api/settings` | `settings.edit` | Upstream. Set several keys: `{"key": value, ...}` |
| `GET /api/settings/{key}` | `settings.edit` | Upstream. `{"value": ...}`, 204 for unknown keys |
| `PUT /api/settings/{key}` | `settings.edit` | Upstream. `{"value": ...}` |
| `GET /api/config` | none | Upstream public config, plus `defaultLocale`, `allowUserAvatars` and `passwordPolicy` |

Writes validate every value first and store nothing if one is invalid (400
`ErrSettingInvalid`, `metadata.setting` and `metadata.reason`). Unknown keys
are ignored, as upstream does. The settings upstream already had keep their
permissive upstream casting, so existing clients see no new errors.

`GET /api/settings` response (`SettingsSchema`):

```json
{
  "groups": [
    { "key": "general", "description": "Panel name, address, theme, registration and default language" }
  ],
  "settings": [
    {
      "key": "panel.security.passwordMinLength",
      "group": "security",
      "type": "int",
      "description": "Minimum password length for registration, password changes and the CLI",
      "default": 8,
      "value": 12,
      "secret": false,
      "hasValue": true,
      "min": 8,
      "max": 72
    },
    {
      "key": "panel.email.password",
      "group": "email",
      "type": "string",
      "description": "SMTP password",
      "default": null,
      "value": null,
      "secret": true,
      "hasValue": true
    }
  ]
}
```

- `type`: `string`, `bool`, `int` or `stringArray`. `options` (enum values)
  appears on choice settings, `min`/`max` on bounded ints.
- Secrets are write-only here: `value` and `default` are always `null`,
  `hasValue` says whether one is set. To keep a secret, leave its key out of
  the `POST`. (The upstream `GET /api/settings/{key}` still returns the email
  secrets, for compatibility.)
- Groups come in tab order: `general`, `security`, `email`, `servers`,
  `backups`, `appearance`.

### Settings

| Key | Group | Type | Default | Enforced in |
| --- | --- | --- | --- | --- |
| `panel.settings.companyName` | general | string | `Fugu` | upstream |
| `panel.settings.masterUrl` | general | string | `http://localhost:8080` | upstream |
| `panel.settings.defaultTheme` | general | string | `PufferPanel` | upstream |
| `panel.settings.themeSettings` | general | string (JSON) | `{}` | upstream |
| `panel.registrationEnabled` | general | bool | `true` | upstream |
| `panel.settings.defaultLocale` | general | string, locale or `""` | `""` | `/api/config`, profile `effective.locale` |
| `panel.security.passwordMinLength` | security | int 8 to 72 | `8` | registration, `PUT /api/self` password change, `fugu user add/edit` |
| `panel.security.passwordComplexity` | security | `none`, `mixed`, `strong` | `none` | same as above; `mixed` = upper, lower and digit, `strong` = mixed plus a symbol |
| `panel.security.sessionLifetime` | security | int minutes, 15 to 43200 | `60` | browser sessions and their cookies (OAuth2 client tokens are unchanged) |
| `panel.security.enforceAdminTwoFactor` | security | bool | `false` | every scope check: global admins without OTP or passkey get 403 `ErrTwoFactorRequired`, except for `login` and `self.edit` routes (own account, OTP and passkey enrollment). Also applies to the admin's personal OAuth2 clients |
| `panel.security.loginRateLimit` | security | int 0 to 1000 | `0` (off) | `POST /auth/login`, `/auth/otp`, `/auth/passkey`, `PUT /auth/passkey`, `POST /auth/register`: attempts per client IP per minute, then 429 `ErrTooManyRequests` with `Retry-After`. In memory, per panel process. Behind a proxy, set `security.trustedProxies` so the client IP is right |
| `panel.email.*` (provider, from, domain, host, username, password, key) | email | string | `""` | upstream; `password` and `key` are secret |
| `panel.servers.allowedTypes` | servers | string array | `[]` (all) | server creation (`PUT /api/servers/{id}`): the definition's `type` (the template type, like `minecraft-java`) must be listed, else 400 `ErrServerTypeNotAllowed` |
| `panel.backups.maxPerServer` | backups | int 0 to 1000 | `0` (unlimited) | `POST /api/servers/{id}/backup/create`: refused with 400 `ErrBackupLimitReached` once the server has that many backups |
| `panel.appearance.allowUserAvatars` | appearance | bool | `true` | avatar upload and serving, profile avatar info |

### Panel appearance: theme defaults, palette and panel icon

`panel.settings.defaultTheme` and `panel.settings.themeSettings` are the
admin defaults for everyone's appearance. `themeSettings` stays a JSON string
of `{ setting: value }` for the default theme's settings (upstream format) and
may also hold:

- `panelIcon`: the panel icon, a `data:image/png;base64,...` URL of at most
  64 KiB. The admin page scales uploads (PNG, JPEG, WebP up to 2 MiB) to
  96x96. The UI only uses a value that is such a PNG data URL; anything else
  falls back to the Fugu mark. Resetting the icon removes the key. Being part
  of `themes.settings` in `GET /api/config`, it is public, like the favicon it
  replaces. It never goes into a user's personal settings.
- `palette`: a class setting of the built-in theme (`palette-fugu`,
  `palette-harbor`, `palette-woodland`, `palette-ember`, `palette-crimson` with accent `#880000`). Picking a palette
  also sets `color` to the palette's accent; the colour can be changed after.

A user's personal `theme` / `themeSettings` user settings hold overrides only:
the Appearance page saves the keys that differ from the panel defaults, and the
UI applies the personal values on top of the admin defaults while the user
stays on the default theme (on another theme, only the personal values and that
theme's own defaults apply). Keys a user never changed follow later admin
changes. Settings saved by older versions, which hold every key, keep working
as full overrides.

When a user has a personal theme or overrides, the Appearance page shows
**Use panel theme**. It stores an empty `theme` and `{}` as `themeSettings`,
so the user follows the panel theme again, including later admin changes.

The registration and password-change forms can read the password policy from
the public `GET /api/config`:

```json
{
  "themes": { "active": "PufferPanel", "settings": "{}", "available": [] },
  "branding": { "name": "Fugu" },
  "registrationEnabled": true,
  "defaultLocale": "",
  "allowUserAvatars": true,
  "passwordPolicy": { "minLength": 8, "complexity": "none" }
}
```

### Not added (yet)

These were considered but left out because nothing in the backend could
enforce them yet (no dead toggles):

- **Integrations / BeaconLabs**: no BeaconLabs feature exists on `v3` yet.
  When it lands it should register its enable flag in `config/settings.go`
  with a new `integrations` group.
- **Audit retention**: there is no audit log yet.
- **Default resource limits, default backup schedule, allowed templates by
  name**: the panel does not see template names on server creation (only the
  definition), and resource limits live in each template's environment. The
  type allow list and the backup limit are what can be enforced today.
- **Default banner behaviour**: no banner feature on `v3` yet.

To add a setting: add the entry to `config/entries.go`, register it in
`settingDefinitions` in `config/settings.go` with its group, description and
validation, enforce it, and add tests (`config/settings_test.go` checks every
setting has a group, a description and a valid default).
