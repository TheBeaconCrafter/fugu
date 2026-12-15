# Fugu design system

This folder holds the built-in theme of the Fugu web UI. It is plain SCSS
compiled into one stylesheet (`default/theme.scss`) that `plugins/theme.js`
injects at runtime. Everything visual is expressed through CSS custom
properties ("tokens"), so pages, components and third party themes stay
consistent in light, dark and high contrast mode.

**The visual direction and the rules every page follows (including the
"don't" list) are in [`DESIGN.md`](./DESIGN.md). Read it first.** In short:
a quiet, dense ops console on true neutral greys, one accent, flat bordered
cards without shadows, 14px body text, and the per-game banner art as the
only imagery. No code, assets or logos were taken from other projects.

## Files

| File | Purpose |
| --- | --- |
| `default/theme.scss` | Entry point, global element styles (headings, links, code, tooltips, reduced motion), and the older page specific styles |
| `default/_tokens.scss` | **All design tokens.** Mode independent tokens on `#app`; colour mixins `tokens-dark`, `tokens-light`, `tokens-dark-highcontrast` |
| `default/settings/mode.scss` | Applies the colour mixins to `.mode-auto/-light/-dark/-dark-highcontrast` on `#root` and maps the legacy variables |
| `default/_utilities.scss` | Reusable classes for pages: cards, page header, badges, meters, stack/cluster, skeleton, ... |
| `default/_pages.scss` | Shared page scaffolding (toolbar, tables, forms) and the older page styles; `@use`s the per page files in `default/pages/` |
| `default/pages/*.scss` | Styles of one page each (`server-list`, `nodes`, ...) |
| `default/_mixins.scss` | Sass helpers: breakpoints, grid, `card`, `focus-ring`, `interactive-transition`, `sr-only`, `high-contrast-mode` |
| `default/_fonts.scss` | Font stacks (`--standard-font`, `--headline-font`, `--monospace-font`) |
| `default/components/*.scss` | Styles of the components in `src/components/ui` (button, text field, switch, tabs, overlay, sidebar, topbar, ...) |
| `default/manifest.json` | Theme settings shown to users (mode, accent colour, list type, font size, font face) |
| `default/tokens.test.js` | Vitest: checks APCA contrast of the colour tokens (`yarn workspace frontend test`) |

## Theme ids and compatibility

* The built-in theme keeps the id **`PufferPanel`**. It is stored in user
  settings (`theme`) and in the panel default theme setting, so it must not be
  renamed. Theme pickers use `$theme.getThemeOptions()` which labels it
  "Fugu" (`utils/branding.js`).
* Third party themes (`.tar` files served from `/theme/<name>.tar`) still work.
  With `"keepDefaultCss": true` they are layered on top of this stylesheet and
  inherit all tokens; the default theme settings they do not override are
  applied as well.
* The legacy variables (`--primary`, `--text-primary`, `--primary-hover`,
  `--backdrop`, `--background`, `--code-background`, `--text`,
  `--text-disabled`, `--success/-bg`, `--error/-bg`, `--warning/-bg`,
  `--info/-bg`, `--border-radius`) are still defined and now alias the tokens.
  Old CSS keeps working, **new code should use the tokens below**.

## Modes

`#root` gets one of these classes from the "mode" theme setting:

* `mode-auto` (default): light, dark via `prefers-color-scheme: dark`, high
  contrast via `prefers-contrast: more`
* `mode-light`, `mode-dark`, `mode-dark-highcontrast`

Write mode specific CSS only when tokens are not enough. For high contrast use
the mixin:

```scss
@include high-contrast-mode {
  .my-thing { border: 2px solid var(--fg); }
}
```

Note: the mixin emits `.mode-dark-highcontrast .my-thing`, a *descendant*
selector. Classes that live on `#root` itself (e.g. `.shell-has-sidebar`)
can not be used inside it.

## Tokens

### Colour (per mode)

| Token | Use |
| --- | --- |
| `--bg` | Page background (behind cards) |
| `--surface` | Cards, sidebar, inputs |
| `--surface-raised` | Popovers, dialogs, toasts, menus |
| `--surface-hover` | Hover background of rows, nav items and ghost buttons |
| `--surface-inset` | Wells: code, meters, disabled inputs, kbd |
| `--border` | Default 1px hairline borders and dividers |
| `--border-strong` | Input borders, borders of floating elements |
| `--fg` | Primary text (APCA Lc >= 90 on `--surface`) |
| `--fg-muted` | Secondary text, descriptions (Lc >= 60) |
| `--fg-subtle` | Hints, placeholders, icons, section labels (Lc >= 40) |
| `--fg-on-inverse` | Text on a `--fg` coloured background (tooltips) |
| `--scrim` | Backdrop behind dialogs and the mobile drawer |
| `--accent` | The accent colour (user configurable, default `#0f9a8e`) |
| `--accent-fg` | Text/icons on `--accent` (chosen by APCA contrast) |
| `--accent-hover` | Hover state of accent filled elements |
| `--accent-soft`, `--accent-soft-strong` | Tinted backgrounds: active nav item, selection, focus glow |
| `--accent-text` | Accent coloured text/icons that stay legible on `--surface` (links, active icons) |
| `--ring` | Focus ring colour |
| `--success`, `--warning`, `--error`, `--info` | Status colours, legible as text on `--surface` |
| `--success-soft`, ... | Matching tinted backgrounds for pills/alerts |
| `--shadow-xs`, `--shadow-sm`, `--shadow-md`, `--shadow-lg` | Elevation of floating things only (menus, popovers, dialogs lg). Cards have no shadow |
| `--nav-active` | Neutral fill of the active sidebar item, also the meter track |
| `--banner-fallback`, `--banner-fallback-fg`, `--banner-fallback-fg-muted`, `--banner-mark` | Game banner without artwork: tinted field, its text colours and the Fugu mark |

### Accent colour

Default accent: **`#0f9a8e`**, a deep sea teal. It nods to the pufferfish
(sea, not the blue of upstream PufferPanel), reads well on both the zinc dark
palette and white, is distinct from every status colour (green success, amber
warning, red error, blue info) so "accent" is never confused with "state", and
white text on it reaches APCA Lc 67. Users can change it in their preferences
(the "Base Color" setting writes `--primary`); all accent tokens derive from
it via `color-mix()`, so any colour works.

### Shape, space, type, motion, layout (all modes)

| Group | Tokens |
| --- | --- |
| Radius | `--radius-xs` 4px (thumbnails, segments), `--radius-sm` 6px (buttons, inputs, nav items), `--radius-md` / `--radius-lg` 8px (cards, panels), `--radius-xl` 12px (dialogs, popovers), `--radius-full` (pills) |
| Space (4px grid) | `--space-0` `--space-1` (4px) `--space-2` (8) `--space-3` (12) `--space-4` (16) `--space-5` (20) `--space-6` (24) `--space-8` (32) `--space-10` (40) `--space-12` (48) |
| Font | `--font-sans`, `--font-headline`, `--font-mono` (alias the legacy `--standard-font` etc., which the "Font Face" setting overrides) |
| Size | `--text-xs` 12px (meta, table headers), `--text-sm` 13px (secondary), `--text-base` 14px (body, cells), `--text-md` / `--text-lg` 16px, `--text-xl` / `--text-2xl` 20px (page title) |
| Weight | `--weight-regular` 400, `--weight-medium` 500, `--weight-semibold` 600, `--weight-bold` 700 |
| Leading / tracking | `--leading-tight` 1.25, `--leading-normal` 1.5, `--tracking-tight` |
| Motion | `--duration-fast` 120ms, `--duration-normal` 180ms, `--duration-slow` 280ms, `--ease-standard`, `--ease-out` |
| Layout | `--sidebar-width` 15rem, `--sidebar-width-mini` 4rem, `--topbar-height` 3.25rem, `--content-padding` 24px (16px on phones), `--content-max-width` 88rem |
| Controls | `--control-height` 36px (buttons, inputs, toolbars), `--control-height-sm` 28px (icon buttons in rows/tiles), `--text-field-base-size` 14px (floating label fields scale from it) |
| Banner | `--banner-height` 100px, `--banner-fg`, `--banner-fg-muted`, `--banner-scrim` (the only gradient in the UI) |
| Stacking | `--z-topbar` 15, `--z-scrim` 19, `--z-sidebar` 20, `--z-popover` 40, `--z-overlay` 50, `--z-toast` 60 |

Breakpoints (Sass, `_mixins.scss`): `xs` < 768px, `md` 768 - 1199px,
`lg` >= 1200px. Use `@include breakpoint(md) { ... }` (min-width) and
`@include breakpoint-down(md) { ... }` (max-width).

## Accessibility rules

* Colour pairs are checked with APCA (`apca-w3`, same lib the accent
  derivation uses) in `default/tokens.test.js`. Add a case there when you
  introduce a new text/background token pair.
* Focus: every interactive element must show a visible focus ring on
  `:focus-visible`. Use `@include focus-ring;` (2px `--ring`, offset 2px) or
  `@include focus-ring(true);` inside containers that clip overflow.
* Motion: `prefers-reduced-motion: reduce` collapses all transitions and
  animations globally (loading spinners keep spinning). Keep transitions short
  and use `@include interactive-transition(background-color, color);` rather
  than `transition: all`.
* Don't convey state by colour only: pair status colours with text or an icon
  (badges have a label, `status-dot` should sit next to text).
* Icon-only buttons need an `aria-label` (or `title`).

## Component classes

### Shell (App.vue, `components/ui/Sidebar.vue`, `Topbar.vue`)

DOM: `#root > header.topbar + nav.sidebar + .sidebar-scrim + main.main`.

* State classes on `#root`: `shell-has-sidebar` / `shell-no-sidebar`,
  `shell-sidebar-mini` (collapsed to icons, persisted in
  `localStorage['sidebar.mini']`), `shell-sidebar-open` (drawer open below lg).
* Sidebar: `.sidebar-header` (brand and desktop collapse button, which
  replaces the mark on hover or focus in the collapsed rail), `.sidebar-group` with a sentence-case
  `.sidebar-group-title` and a `.list` (32px rows, active item = neutral
  `--nav-active` pill, no accent, no edge bar). Nav entries come from routes with `meta.icon` + `meta.permission`
  (same rules as upstream); they are grouped by `utils/shell.js`:
  `meta.group: 'main' | 'operations' | 'admin'`, default `main` for `permission: true`,
  otherwise `admin`. Active state also matches sub pages
  (`/servers/view/1` highlights Servers).
* Topbar: `.sidebar-toggle` (below lg), `.topbar-brand` (when there is no
  desktop sidebar), `.breadcrumbs` (nested pages), `.global-search` (`/` hotkey), `.user-menu`
  (account, keyboard shortcuts, logout; `g a` still opens the account page).
* **Breadcrumb title:** a view can name the current page in the breadcrumb and
  browser tab title:

  ```js
  const pageTitle = inject('pageTitle')
  pageTitle.value = server.name   // resets automatically on navigation
  ```

* Brand: `<brand-mark />` (`components/ui/BrandMark.vue`) renders the mark in
  `--accent` plus the wordmark, or the admin's custom panel name.
  `config.branding.name` is already normalised: the stock "PufferPanel"
  company name is shown as "Fugu" (`utils/branding.js`); the stored config
  value is untouched (`config.branding.configuredName`).
* `.main` is a 12 column grid (`@include row`), use `@include cols(n, bp)` for
  children.

### Page structure (`_utilities.scss`)

```html
<div class="page-header">
  <div class="page-heading">
    <h1 class="page-title">Servers</h1>
    <p class="page-description">All servers you have access to</p>
  </div>
  <div class="page-actions"><btn color="primary">...</btn></div>
</div>

<div class="card">
  <div class="card-header">
    <h2 class="card-title">Resources</h2>
  </div>
  ...
</div>
```

* `.card` - surface with 1px border, 8px radius, 16px padding, no shadow;
  `.card-interactive` strengthens the border on hover;
  `.card-header > .card-title / .card-subtitle` (14px/600 title).
* `.section-title` - 13px sentence-case label above a group of content.
* `.data-table` in a `.card.table-card` - 36px header row with 12px grey
  sentence-case labels, 52px rows with hairline rules, `.num` for right
  aligned tabular numbers, `.hide-sm` / `.hide-md` to drop columns.
* `.stack` (vertical flex, gap `--stack-gap`), `.cluster` (wrapping row, gap
  `--cluster-gap`), `.divider`, `.empty-state` (icon + text, centered).
* Text: `.text-muted`, `.text-subtle`, `.text-mono`, `.text-accent`, `.kbd`,
  `.sr-only`.

### Status

* Badges / pills: `<span class="badge badge-success badge-dot">Online</span>`;
  variants `badge-success|warning|error|info|accent`, neutral without one.
  20px tall, never shrink or wrap; keep the text to one or two words.
* Game banner: `<game-banner :server="server" size="card|header|thumb">`
  (`components/server/GameBanner.vue`), slot content sits on the scrim.
  See DESIGN.md.
* Status dot: `<span class="status-dot is-online" />`, also `is-installing`
  (pulses), `is-error`; neutral grey by default.
* Resource bar:

  ```html
  <div class="meter-label"><span>Memory</span><span class="value">2.1 / 4 GB</span></div>
  <div class="meter meter-warning" role="meter" aria-valuenow="52" aria-valuemin="0" aria-valuemax="100" style="--value: 52%">
    <div class="meter-fill" />
  </div>
  ```

  `meter-warning` / `meter-error` switch the colour.
* `.skeleton` - flat placeholder block that gently pulses while data loads.

### Controls (components in `src/components/ui`)

| Component | Classes / notes |
| --- | --- |
| `Btn.vue` | `.button` + `primary` (accent filled), `neutral` (outlined surface), `error` (soft red, solid on hover), `text` (ghost), `icon` (square ghost, `--control-height`), `disabled`. Height `--control-height`, `--radius-sm`, 14px/500 |
| `TextField.vue` | `.input-field-wrapper > .input-field` with floating label, accent focus border + soft glow, `.error`, `.hint` |
| `Toggle.vue` | `.switch` pill, accent when on, focus ring on keyboard focus |
| `Tabs.vue` | `.tab-button` with 2px underline, active = accent underline + `--fg` text |
| `Overlay.vue` | `.overlay-backdrop` (blurred `--scrim`) + `.overlay` dialog on `--surface-raised`, `--radius-xl`, `--shadow-lg`, pop-in animation |
| `Loader.vue` | `.loader` with accent spinner |
| toasts | `#toasts .toast` cards with a coloured leading edge (`--toast-color`) |
| `Icon.vue` | Material Design Icons font: `<icon name="server" />`; semantic names are mapped at the end of `_icons.scss` (add new ones there) |

## Branding assets

`public/img/brand/`: `fugu-mark.svg` (accent mark, used as SVG favicon),
`fugu-mark-mono.svg` (single colour), `fugu-app-icon.svg` (rounded dark tile,
source of the PNG app icons). `public/img/logo.svg` is the mark + "fugu"
wordmark. `public/favicon.ico` (16/32/48) and `public/favicon.png` /
`public/img/appicons/*.png` are rendered from these SVGs, e.g.:

```sh
rsvg-convert -w 192 public/img/brand/fugu-app-icon.svg -o public/img/appicons/192.png
```

The mark is a geometric pufferfish: a circle body with eight spines, a
triangular tail and a cut-out eye. It is drawn on a 32px grid so it stays
recognisable at 16px. Do not use PufferPanel logos for Fugu branding.

## Checks

```sh
cd client
yarn install --frozen-lockfile
yarn build                      # includes eslint
yarn workspace frontend test    # vitest: tokens contrast, shell + branding helpers
```
