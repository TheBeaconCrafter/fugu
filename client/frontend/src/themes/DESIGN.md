# Fugu UI direction

Read this before you touch a page. It says what the panel should feel like
and lists the rules every page follows. Token names and component classes
are in `README.md`.

## The idea

Fugu is a tool people keep open while they run game servers. It should feel
like a well-made ops console: quiet, dense, fast to scan. The **game art is
the only picture on the screen**, and it carries meaning: you recognise your
Terraria server by its banner before you read its name. Everything else is
neutral surfaces, one grotesk typeface, aligned numbers and small status
marks. We take the structure of panels like Pelican (sidebar, server tiles
with artwork, tables for admin objects) but none of their code, assets or
logos.

## Foundations

| | Rule |
| --- | --- |
| Ground | True neutral greys, no navy or slate. Dark `--bg #0d0e10`, cards `--surface #131416`; light `#f6f6f7` / white. The sidebar and top bar sit on `--surface` and are separated by one 1px `--border`. |
| Accent | Fugu teal `--accent` (user configurable). Used on: the one primary button of a screen, focus rings, meters (data), links. Not on nav items, tabs, card edges or headings. |
| Status colours | `--success`, `--warning`, `--error`, `--info`, only on status marks (dot + word), meters over 70/90 %, and destructive buttons. |
| Type | System grotesk (`--font-sans`). Scale 12 / 13 / 14 / 16 / 20: meta and table headers 12, secondary 13, body and cells 14, card banner names 16, page title 20 (`--text-xl`). Weights 400, 500, 600. Nothing on a working screen is larger than 24px. Numbers use `font-variant-numeric: tabular-nums` and are right aligned in columns. |
| Monospace | Only for real code, logs and the console. Addresses, ports and IDs use the text face with tabular figures. |
| Space | 4px grid. Card padding 16px (`--space-4`), gaps between cards 12px (`--space-3`), page sections 16-20px apart. One gap value per grid. |
| Radii | 4px small marks and thumbnails, 6px controls (buttons, inputs, segmented), 8px cards and panels, 12px dialogs, full only for pills. |
| Surfaces | A 1px `--border` and a tone step. **No shadow at rest.** Shadows (`--shadow-md/lg`) only on what floats: menus, popovers, dialogs, toasts. |
| Controls | One height: `--control-height` 36px for buttons, inputs, selects, segmented controls in a toolbar; `--control-height-sm` 28px for icon buttons inside rows and tiles. |
| Icons | Material Design Icons, outline-looking glyphs at 16-18px in `--fg-subtle`. One icon before a label at most. No icons in tinted squares or circles. |
| Width | Content is fluid up to `--content-max-width` (88rem) with 24px gutters (16px on phones). |

## Game banners

`components/server/GameBanner.vue` + `components/game-banner.scss`. The
artwork lives in `public/img/heros/<game>.jpg`, the small icons in
`public/img/icons/<game>.png`; `utils/gameBanner.js` maps a server's `icon`
or `type` to a game key (aliases such as `paper` -> `minecraft-java`).

* **Where:** the top of every server tile (`size="card"`, 100px), the server
  page header (`size="header"`), and a 48x32 thumbnail in table rows
  (`size="thumb"`). Nowhere else.
* **Treatment:** image covers the box, `--banner-scrim` from the bottom,
  white 16px/600 name and 12px muted type on the scrim, status as a small
  dark chip in the top corner. No borders, overlays, blur or tints on the
  art beyond the scrim.
* **Unknown game:** flat accent tinted field (`--banner-fallback`) with the
  Fugu mark cropped at the trailing edge, text in ink. Never another game's
  art as a stand-in.
* **Theme setting "Server Type Display":** image (default), icon only (flat
  field + small game icon), none (flat field). The component handles it via
  the classes on `#root`; pages do nothing.

## Patterns

* **Page header:** `h1.page-title` 20px, optional `page-description` in 13px muted
  when the page needs instructions, actions right aligned on the same row (they stay there on
  phones). One primary button per screen; secondary actions are neutral.
* **Server list:** tiles in an auto-fill grid (min 19rem, 12px gap): banner,
  with the node beside the game type. Below it, show the address and copy
  control, with live CPU and memory beneath when available. Keep power and
  console actions aligned at the end as 32px icon buttons. Table view: thumbnail,
  name + type, status, address, node, CPU and memory right aligned, actions.
  Phones always get tiles.
* **Admin lists (nodes, users, templates):** a table in a card. Rows 52px,
  header 36px with 12px grey sentence-case labels and no band, row rules
  only, hover = `--surface-hover`. The identity column gets the most width
  and truncates with an ellipsis; secondary info is a 12px grey second line,
  not another column. A trailing chevron when the whole row opens a page.
  On phones hide secondary columns (`.hide-sm`), keep identity + status.
* **Detail pages:** back link, header (name, status chip, copyable address,
  actions), then a two column grid: facts card (key/value rows: grey label
  left, value right, 40px rows with hairlines) and the edit form. Stacks on
  phones.
* **Contextual sidebar:** on a server page (`ServerView`) and the account
  page (`Self`) the sidebar swaps the main navigation for that page's
  sections (`utils/contextNav.js` is the one list, with the scope checks).
  Order: a back link with an arrow (to Servers, or to the page you came
  from), a mini header (48x32 banner thumbnail or the 32px avatar, name in
  14/600, one 12px grey line: status dot + word, or the email), a hairline,
  then the sections as normal nav items. Sections are hash links
  (`#console`), so the router drives the active item and the in-page tab
  bar. On desktop the page hides its own tab bar; below `lg` the tab bar
  stays and the drawer shows the same list. The swap is a 120ms fade with
  an 8px slide (a cut with reduced motion), and keyboard focus moves to the
  first link of the new list. "Classic" in Account > Preferences turns all
  of this off (`shell-ctx-*` classes on `#root`).
* **Settings cards (account):** one card per section, labels above
  controls, a two column grid of fields. Choices with two to four options
  are a segmented control (`components/ui/Segmented.vue`), longer lists a
  dropdown. Preferences that save immediately say "Saved" (or "Saved in
  this browser only") in 12px grey at the card header's right instead of a
  toast.
* **Status:** `badge badge-dot` with a short word ("Online", "Offline",
  "Checking"). Long explanations go into `title` or a sentence next to the
  thing that failed, never into the chip.
* **Empty / error inside a card:** one line with a small icon, the sentence
  and a text button (Retry/Refresh). Full empty states (icon + heading) only
  when the whole page has nothing.
* **Loading:** skeletons in the final geometry (same row heights, same
  banner height), flat colour that breathes, no shimmer gradient.
* **Long text:** every flex child that holds user text has `min-width: 0`
  and truncates (`.truncate`) or wraps with `overflow-wrap: anywhere`.
  Chips and pills are `flex: none; white-space: nowrap` and never squeeze.
  Lists of facts ("Linux · ARM 64bit · Docker") are one string on one line
  that truncates, never separate flex items that can wrap word by word.

## Don't

* No coloured left (or right) border stripes on cards, rows, alerts or nav
  items. Status is a dot and a word.
* No accent fill or edge bar on the active sidebar item: neutral pill
  (`--nav-active`) and full ink.
* No oversized boxes: no card taller than its content needs, no 24px+
  padding on working screens, no min-heights that leave empty bands, no
  single card stretched across the page for two lines of text.
* No uppercase letter-spaced labels (group titles, table headers, section
  titles are sentence case).
* No shadows on cards at rest, no glows, no glass or backdrop blur panels.
* No gradients except the banner scrim.
* No icons in tinted squares/circles on cards or list rows; no icon per
  fact when the label says it.
* No KPI tiles with sparklines, no decorative charts, no invented numbers.
* No monospace for addresses, ports, labels or numbers outside code/logs.
* No long sentences in pills; no pill that can overflow its container.
* No hero headers, greetings or page titles above 24px; no emoji.
* No PufferPanel or Pelican logos or artwork as Fugu branding.

## Checking your page

Screenshot it at 1440, 1024 and 390px in dark and light mode with real data
(the demo backend has six servers and two nodes) and look at the pictures:
is the biggest thing the thing the page is about, do all blocks share the
same edges, does any text wrap word by word or overflow, is any box mostly
empty. Then `yarn workspace frontend test` and `yarn build`.
