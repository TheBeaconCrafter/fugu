// Helpers for the network overview and server table: short proxy labels,
// version drift per software, the attention list and server filters.
import { filterRows } from './network'

// one collator for every comparison: localeCompare with options builds a new one per call, which made sorting
// a large network's lists take milliseconds (same order: localeCompare is defined by Intl.Collator)
const numericCollator = new Intl.Collator('en', { numeric: true })
const numeric = (a, b) => numericCollator.compare(String(a), String(b))

// proxyLabels maps each proxy's server id to a short label for chips: its
// BeaconLabs proxy id (EU, NA) when it has one, else the words that tell the
// proxy names apart ("[MC] Velocity Proxy EU (latest)" → "EU").
export function proxyLabels(proxies = []) {
  const words = (name) =>
    String(name || '')
      .replace(/\[[^\]]*\]|\([^)]*\)/g, ' ')
      .split(/[\s_-]+/)
      .filter(Boolean)
  const lists = proxies.map((p) => words(p.name))
  const common = new Set(lists.length > 1 ? lists[0].filter((w) => lists.every((l) => l.includes(w))) : [])
  const labels = new Map()
  proxies.forEach((p, i) => {
    let label = p.proxyId ? p.proxyId.toUpperCase() : lists[i].filter((w) => !common.has(w)).join(' ')
    if (!label) label = lists[i].at(-1) || p.name || p.serverId
    if (label.length > 12) label = label.slice(0, 11) + '…'
    labels.set(p.serverId, label)
  })
  return labels
}

// versionSpread lists, per software, how many servers run each version,
// newest first; drift is true when more than one version is in use.
export function versionSpread(members = []) {
  const bySoftware = new Map()
  for (const m of members) {
    if (!m.software) continue
    if (!bySoftware.has(m.software)) bySoftware.set(m.software, new Map())
    const counts = bySoftware.get(m.software)
    const v = m.version || ''
    counts.set(v, (counts.get(v) || 0) + 1)
  }
  return [...bySoftware]
    .map(([software, counts]) => {
      const versions = [...counts]
        .map(([version, count]) => ({ version, count }))
        .sort((a, b) => numeric(b.version, a.version))
      return {
        software,
        total: versions.reduce((n, v) => n + v.count, 0),
        versions,
        drift: versions.filter((v) => v.version).length > 1
      }
    })
    .sort((a, b) => b.total - a.total || a.software.localeCompare(b.software))
}

// attention groups the overview warnings into what the overview shows:
// errors one by one, version and plugin drift as counts (their detail lives
// in the software and plugin screens), and the rest one line each.
export function attention(warnings = []) {
  const out = { errors: [], versionDrift: [], pluginDrift: [], other: [] }
  for (const w of warnings || []) {
    if (w.severity === 'error' || w.kind?.endsWith('-error')) out.errors.push(w)
    else if (w.kind === 'version-drift') out.versionDrift.push(w)
    else if (w.kind === 'plugin-drift') out.pluginDrift.push(w)
    else out.other.push(w)
  }
  return out
}

// firstLine shortens an error to its first clause for a one line summary;
// the full message stays available in the details.
export function firstLine(message = '', max = 110) {
  const text = String(message).split('\n')[0]
  const cut = text.search(/: (dial|read|write|open|could not|i\/o)/i)
  const short = cut > 20 ? text.slice(0, cut) : text
  return short.length > max ? short.slice(0, max - 1) + '…' : short
}

// isTemporary is true for servers the network tears down on its own: the
// panel sets `temporary` on them (lifetime, empty timeout or both)
export const isTemporary = (r) => r?.temporary != null

// serverRows filters the inventory for the server table. Besides the
// filterRows fields it knows `proxy` (a proxy server id), `status`
// (online/offline) and `temporary` (true: temporary servers only).
export function serverRows(rows = [], f = {}, sort = 'name', dir = 1) {
  const { proxy, status, temporary, ...rest } = f
  return filterRows(
    rows.filter(
      (r) =>
        (!proxy || (proxy === 'none' ? !r.onProxies?.length : r.onProxies?.includes(proxy))) &&
        (!status || (status === 'online' ? r.running === true : r.running !== true)) &&
        (!temporary || isTemporary(r))
    ),
    rest,
    sort,
    dir
  )
}

// activeFilters counts the filters that narrow the table (search excluded)
export const activeFilters = (f = {}) => Object.entries(f).filter(([k, v]) => k !== 'search' && v).length

// options of one filter field: distinct values with their counts
export function filterOptions(rows = [], key) {
  const counts = new Map()
  for (const r of rows) {
    for (const v of [].concat(r[key] ?? [])) {
      if (v === '' || v == null) continue
      counts.set(String(v), (counts.get(String(v)) || 0) + 1)
    }
  }
  return [...counts].sort(([a], [b]) => numeric(a, b)).map(([value, count]) => ({ value, count }))
}

// commonVersion maps each software to the version most of its servers run
// (the newer one on a tie); the server table marks the others.
export function commonVersions(members = []) {
  return new Map(
    versionSpread(members).map((s) => [
      s.software,
      [...s.versions].sort((a, b) => b.count - a.count || numeric(b.version, a.version))[0]?.version
    ])
  )
}
