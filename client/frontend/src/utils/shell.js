// Pure helpers for the app shell (sidebar navigation and topbar breadcrumbs).
// Kept free of Vue so they can be unit tested, see shell.test.js.

// Navigation groups in display order. A route can pick its group with
// `meta.group`; without it routes everyone can see (permission === true) go
// to "main" and scope protected routes go to "admin".
export const NAV_GROUPS = ['main', 'operations', 'admin']

export function navGroupOf(route) {
  const meta = route.meta || {}
  if (meta.group && NAV_GROUPS.indexOf(meta.group) !== -1) return meta.group
  return meta.permission === true ? 'main' : 'admin'
}

// Routes shown in the sidebar: same rules as upstream (permission === true or
// the user holds the permission scope).
export function filterNavRoutes(routes, isLoggedIn, hasScope) {
  return routes.filter(r => {
    const meta = r.meta || {}
    if (meta.permission === true) return true
    return !!meta.permission && isLoggedIn && hasScope(meta.permission)
  })
}

// Route guard check: a route whose meta.permission names a scope may only be
// opened by users holding it (the sidebar hides it already, this also stops
// direct URLs). `permission: true` and routes without one are always allowed.
export function canOpenRoute(meta, hasScope) {
  const permission = (meta || {}).permission
  if (typeof permission !== 'string' || permission === '') return true
  return !!hasScope(permission)
}

// router.getRoutes() lists routes in vue-router's matching order (by path
// score), not in the order routes.js defines them: '/beaconlabs/:tab?' came
// before '/servers'. The sidebar shows them in the defined order instead
// (`defined`: router.options.routes); unknown routes go last.
export function inDefinitionOrder(routes, defined) {
  const index = new Map((defined || []).map((r, i) => [r.name || r.path, i]))
  const at = r => index.has(r.name || r.path) ? index.get(r.name || r.path) : Infinity
  return routes.map((r, i) => [r, i]).sort((a, b) => (at(a[0]) - at(b[0])) || (a[1] - b[1])).map(e => e[0])
}

// -> [{ id: 'main', routes: [...] }, { id: 'admin', routes: [...] }]
// empty groups are omitted, route order within a group is preserved
export function groupNavRoutes(routes) {
  return NAV_GROUPS
    .map(id => ({ id, routes: routes.filter(r => navGroupOf(r) === id) }))
    .filter(g => g.routes.length > 0)
}

export function navLabelKey(route) {
  const meta = route.meta || {}
  return meta.tkey ? meta.tkey : 'common.navigation.' + route.name
}

function normalize(path) {
  if (!path) return '/'
  return path.length > 1 && path.endsWith('/') ? path.slice(0, -1) : path
}

// true if `path` is the nav route itself or one of its sub pages,
// e.g. /servers/view/abc belongs to /servers
export function isNavActive(navRoute, path) {
  const base = normalize(navRoute.path)
  const p = normalize(path)
  if (base === '/') return p === '/'
  return p === base || p.startsWith(base + '/')
}

// the nav route the current path belongs to, longest match wins
export function findNavSection(navRoutes, path) {
  return navRoutes
    .filter(r => isNavActive(r, path))
    .sort((a, b) => normalize(b.path).length - normalize(a.path).length)[0]
}

// Labels for routes that are not part of the sidebar. Values are i18n keys.
const PAGE_LABEL_KEYS = {
  Self: 'common.shell.Account'
}

// Builds the breadcrumb trail for the topbar.
// Returns [{ key?: i18nKey, label?: string, to?: routeLocation }]; the last
// entry is the current page and has no `to`.
// `pageTitle` lets a view name the current page (e.g. the server name).
export function buildBreadcrumbs(current, navRoutes, pageTitle) {
  if (!current || !current.path) return []
  const crumbs = []
  const section = findNavSection(navRoutes, current.path)
  const onSection = section && (section.name === current.name || normalize(section.path) === normalize(current.path))

  if (section) {
    crumbs.push({ key: navLabelKey(section), to: { name: section.name } })
  }

  if (!onSection) {
    if (pageTitle) {
      crumbs.push({ label: pageTitle })
    } else if (PAGE_LABEL_KEYS[current.name]) {
      crumbs.push({ key: PAGE_LABEL_KEYS[current.name] })
    } else if (/\/new\/?$/.test(current.path)) {
      crumbs.push({ key: 'common.Add' })
    }
  }

  // the last crumb is the current page, it is not a link
  if (crumbs.length > 0) delete crumbs[crumbs.length - 1].to
  return crumbs
}
