// The plugin screen's views of GET /api/network/plugins: one row per plugin
// with its versions and variants, and the plugins of one server.

// one collator for every comparison: localeCompare with options builds a new one per call, which made sorting
// a large network's lists take milliseconds (same order: localeCompare is defined by Intl.Collator)
const numericCollator = new Intl.Collator('en', { numeric: true })
const numeric = (a, b) => numericCollator.compare(String(a), String(b))
const nameCollator = new Intl.Collator(undefined, { sensitivity: 'base' })
const localNumeric = new Intl.Collator(undefined, { numeric: true })

// fileBase strips the version and extension from a jar name:
// "LuckPerms-Bukkit-5.4.145.jar" → "LuckPerms-Bukkit"
export function fileBase(file = '') {
  const name = String(file).split('/').pop().replace(/\.jar$/i, '')
  const m = name.match(/^(.*?)[-_ ]v?\d+(?:[.\d]*)(?:[-+.][\w.+-]*)?$/)
  return m && m[1] ? m[1] : name
}

// pluginList turns the matrix into rows: how many servers have the plugin,
// the versions in use (most common first), drift and the per-software
// variants ("Paper: LuckPerms-Bukkit 5.4.145").
export function pluginList(matrix, members = []) {
  const software = new Map(members.map((m) => [m.serverId, m.software]))
  return (matrix?.plugins || [])
    .map((p) => {
      const installs = (p.installs || []).filter((i) => !i.error || i.version)
      const counts = new Map()
      for (const i of installs) counts.set(i.version || '', (counts.get(i.version || '') || 0) + 1)
      const versions = [...counts]
        .map(([version, count]) => ({ version, count }))
        .sort((a, b) => b.count - a.count || numeric(b.version, a.version))
      const newest = [...counts.keys()].filter(Boolean).sort(numeric).at(-1) || ''
      return {
        id: p.id,
        name: p.name || p.id,
        kind: p.kind || 'plugin',
        count: installs.length,
        servers: installs.map((i) => i.serverId),
        installs,
        versions,
        newest,
        behind: installs.filter((i) => i.version && numeric(i.version, newest) < 0).map((i) => i.serverId),
        drift: versions.filter((v) => v.version).length > 1,
        errors: (p.installs || []).filter((i) => i.error).length,
        variants: variantsOf(installs, software)
      }
    })
    .sort((a, b) => nameCollator.compare(a.name, b.name))
}

// variantsOf groups installs by the software of their server: one logical
// plugin can be a different jar per software (LuckPerms-Bukkit on Paper,
// LuckPerms-Velocity on Velocity).
export function variantsOf(installs = [], software = new Map()) {
  const groups = new Map()
  for (const i of installs) {
    const key = software.get(i.serverId) || i.platform || ''
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key).push(i)
  }
  return [...groups]
    .map(([sw, list]) => ({
      software: sw,
      file: mostCommon(list.map((i) => fileBase(i.file))),
      versions: [...new Set(list.map((i) => i.version).filter(Boolean))].sort(numeric).reverse(),
      servers: list.map((i) => i.serverId)
    }))
    .sort((a, b) => b.servers.length - a.servers.length)
}

function mostCommon(values) {
  const counts = new Map()
  for (const v of values) counts.set(v, (counts.get(v) || 0) + 1)
  return [...counts].sort((a, b) => b[1] - a[1])[0]?.[0] || ''
}

// filterPlugins narrows the list: free text on name and id, and `show`
// (all, drift, single: on one server only)
// show "selected" keeps the plugins on at least one of the given servers.
export function filterPlugins(list = [], { search = '', show = 'all', servers = [] } = {}) {
  const q = search.trim().toLowerCase()
  const only = show === 'selected' && servers.length ? new Set(servers) : null
  return list.filter(
    (p) =>
      (!q || p.name.toLowerCase().includes(q) || p.id.toLowerCase().includes(q)) &&
      (show !== 'drift' || p.drift) &&
      (show !== 'single' || p.count === 1) &&
      (!only || p.servers.some((id) => only.has(id)))
  )
}

// serverPlugins is the secondary per-server view: each server with its
// plugins and the ones that run an older version than elsewhere.
export function serverPlugins(list = [], members = []) {
  return members
    .map((m) => {
      const plugins = list
        .filter((p) => p.servers.includes(m.serverId))
        .map((p) => {
          const install = p.installs.find((i) => i.serverId === m.serverId)
          return { id: p.id, name: p.name, version: install?.version || '', behind: p.behind.includes(m.serverId), newest: p.newest }
        })
      return { ...m, plugins, behind: plugins.filter((p) => p.behind).length }
    })
    .sort((a, b) => localNumeric.compare(a.name, b.name))
}

// targetsFor picks the servers an action starts with: an update targets the
// servers on an older version (all of them when nothing is older), a removal
// every server with the plugin, an install none (the user picks them).
export function targetsFor(plugin, operation) {
  if (!plugin) return []
  if (operation === 'plugin-install') return []
  if (operation === 'plugin-upgrade') return plugin.behind.length ? [...plugin.behind] : [...plugin.servers]
  return [...plugin.servers]
}

// pluginRequest builds the plugin-install/upgrade/remove request from the
// action form. source: { type, id, version } of a catalog, or an uploaded
// artifact (sha256).
export function pluginRequest({ operation, plugin, servers, restart = 'none', source, artifact }) {
  const request = { selector: { servers: [...servers] }, restart }
  if (operation !== 'plugin-install') request.plugin = plugin
  if (operation !== 'plugin-remove') {
    request.source = artifact
      ? { type: 'artifact', artifact }
      : { type: source.type, id: source.id, ...(source.version ? { version: source.version } : {}) }
  }
  return request
}
