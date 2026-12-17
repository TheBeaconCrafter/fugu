// Plugin updates and sources (docs/features/network.md, "Plugin updates and
// sources"): the updates list grouped per plugin, the plugin-update request,
// remembered source mappings and the registry variant per server software.

// one collator for every comparison (localeCompare with options builds a new one per call)
const numericCollator = new Intl.Collator('en', { numeric: true })
const numeric = (a, b) => numericCollator.compare(String(a || ''), String(b || ''))
// the number (5.5.95) is the same for every platform's build; the version name may carry it (v5.5.95-bukkit)
const versionOf = (r) => r?.number || r?.version || ''

// groupUpdates turns GET /plugins/updates into what the Updates tab shows:
//   ready:   plugins with at least one server that can update (status update)
//   held:    items held back because only a newer major exists
//   sources: plugins without a usable source (unresolved, unknown)
//   other:   items that cannot be updated right now (none, error)
// Each ready group: { plugin, name, logical, source, by, items, from, to, search }
export function groupUpdates(data) {
  const items = data?.items || []
  const groups = new Map()
  const held = [],
    sources = new Map(),
    other = []
  for (const it of items) {
    if (it.status === 'update') {
      const key = it.logical || it.plugin
      if (!groups.has(key))
        groups.set(key, { plugin: it.plugin, name: it.name || it.plugin, logical: it.logical || '', source: it.source, by: it.by, items: [] })
      groups.get(key).items.push(it)
    } else if (it.status === 'held') held.push(it)
    else if (it.status === 'unresolved' || it.status === 'unknown') {
      const key = it.logical || it.plugin
      if (!sources.has(key)) sources.set(key, { plugin: it.plugin, name: it.name || it.plugin, logical: it.logical || '', status: it.status, items: [] })
      sources.get(key).items.push(it)
    } else if (it.status === 'none' || it.status === 'error') other.push(it)
  }
  const ready = [...groups.values()].map((g) => {
    const from = [...new Set(g.items.map((i) => i.installed).filter(Boolean))].sort((a, b) => numeric(b, a))
    const targets = [...new Set(g.items.map((i) => versionOf(i.target)).filter(Boolean))].sort((a, b) => numeric(b, a))
    return {
      ...g,
      from,
      to: targets[0] || '',
      mixedTargets: targets.length > 1,
      // a name match from a catalog search: the update needs search on
      search: g.items.some((i) => i.by === 'search')
    }
  })
  ready.sort((a, b) => b.items.length - a.items.length || a.name.localeCompare(b.name))
  held.sort((a, b) => (a.name || a.plugin).localeCompare(b.name || b.plugin) || (a.server || '').localeCompare(b.server || ''))
  return {
    ready,
    held,
    sources: [...sources.values()].sort((a, b) => a.name.localeCompare(b.name)),
    other,
    servers: new Set(ready.flatMap((g) => g.items.map((i) => i.serverId))).size
  }
}

// pluginUpdateRequest is the plugin-update action: plugins by descriptor id
// (or all), limited to servers when given. allowMajor is an explicit opt-in.
export function pluginUpdateRequest({ plugins = [], all = false, servers = [], allowMajor = false, search = false, restart = 'none' } = {}) {
  const request = { restart }
  if (servers.length) request.selector = { servers: [...new Set(servers)].sort() }
  if (all) request.all = true
  else request.plugins = [...new Set(plugins)]
  if (allowMajor) request.allowMajor = true
  if (search) request.search = true
  return request
}

// groupRequest updates one ready group on its servers
export const groupRequest = (group, restart = 'none') =>
  pluginUpdateRequest({ plugins: [group.plugin], servers: group.items.map((i) => i.serverId), search: group.search, restart })

// allRequest updates every ready plugin on every server; search follows the list
export const allRequest = (ready = [], restart = 'none') =>
  pluginUpdateRequest({ all: true, search: ready.some((g) => g.search), restart })

// majorRequest crosses the major version for one held item
export const majorRequest = (item, restart = 'none') =>
  pluginUpdateRequest({ plugins: [item.plugin], servers: [item.serverId], allowMajor: true, search: item.by === 'search', restart })

// platform keys per server software, in order (network/known_plugins.go)
export const PLATFORM_KEYS = {
  paper: ['paper', 'spigot', 'bukkit'],
  purpur: ['purpur', 'paper', 'spigot', 'bukkit'],
  asp: ['asp', 'paper', 'spigot', 'bukkit'],
  folia: ['folia'],
  spigot: ['spigot', 'bukkit'],
  bukkit: ['bukkit'],
  velocity: ['velocity'],
  bungeecord: ['bungeecord', 'waterfall'],
  waterfall: ['waterfall', 'bungeecord'],
  fabric: ['fabric'],
  forge: ['forge'],
  neoforge: ['neoforge'],
  sponge: ['sponge']
}
export const platformKeys = (software = '') => PLATFORM_KEYS[software] || (software ? [software] : [])

// registryEntry finds the registry plugin for a descriptor id or key
export function registryEntry(registry = [], plugin = '') {
  const id = String(plugin).toLowerCase()
  return registry.find((r) => r.key === id || (r.ids || []).includes(id)) || null
}

// registryVariant is the variant the registry picks for a server software:
// the first whose platforms contain one of the software's keys, in key order
export function registryVariant(entry, software) {
  if (!entry) return null
  for (const key of platformKeys(software)) {
    const v = (entry.variants || []).find((x) => (x.platforms || []).includes(key))
    if (v) return v
  }
  return null
}

// mappingFor is the remembered source for a plugin on a software: its
// platform keys in order, then the all-platform mapping
export function mappingFor(mappings = [], plugin = '', software = '', logical = '') {
  const ids = [String(plugin).toLowerCase(), logical].filter(Boolean)
  for (const id of ids) {
    for (const key of [...platformKeys(software), '']) {
      const m = mappings.find((x) => x.plugin === id && (x.platform || '') === key)
      if (m) return m
    }
  }
  return null
}

// sourcesBySoftware lists, per software the plugin is installed on, where
// updates come from: a remembered mapping, the registry, or nothing
export function sourcesBySoftware({ plugin, logical, softwares = [], registry = [], mappings = [] }) {
  const entry = registryEntry(registry, logical || plugin)
  return [...new Set(softwares.filter(Boolean))].sort().map((software) => {
    const m = mappingFor(mappings, plugin, software, entry?.key || logical)
    if (m) return { software, by: 'remembered', source: m.source, id: m.id, asset: m.asset || '', platform: m.platform || '' }
    const v = registryVariant(entry, software)
    if (v) return { software, by: 'known', source: v.source, id: v.id, asset: v.asset || '' }
    return { software, by: 'none', note: entry?.notes || '' }
  })
}

// mappingRequest is the PUT /plugins/mappings body for a chosen candidate;
// platform '' remembers it for every software
export function mappingRequest(candidate, platform = '') {
  const body = { platform, source: candidate.source, id: candidate.id }
  if (candidate.asset) body.asset = candidate.asset
  if (candidate.prerelease) body.prerelease = true
  return body
}

// validMapping checks a hand-written source before saving
export function validMapping({ source, id, asset } = {}) {
  if (!['modrinth', 'hangar', 'github'].includes(source) || !id?.trim()) return false
  if (source === 'github' && !/^[\w.-]+\/[\w.-]+$/.test(id.trim())) return false
  if (asset) {
    try {
      new RegExp(asset)
    } catch {
      return false
    }
  }
  return true
}

// sourceLabel: "modrinth" → "Modrinth"
export const sourceLabel = (s = '') =>
  ({ modrinth: 'Modrinth', hangar: 'Hangar', github: 'GitHub', infernalsuite: 'InfernalSuite', spigot: 'Spigot', artifact: 'uploaded jar', url: 'URL', auto: 'registry' })[s] || s

// sourceText: "Modrinth luckperms", "GitHub NEZNAMY/TAB-Bridge"
export const sourceText = (s) => (s ? [sourceLabel(s.source), s.id].filter(Boolean).join(' ') : '')
