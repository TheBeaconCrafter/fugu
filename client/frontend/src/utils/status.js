// Pure helpers for the installation status page (views/Status.vue, docs/features/status.md).
// Kept free of Vue so they can be unit tested, see status.test.js.

export const SERVER_STATES = ['running', 'stopped', 'installing', 'crashed', 'unknown']
export const STATE_FILTERS = ['running', 'problems', 'all']

// badge class for a server state
export function serverStateClass(state) {
  switch (state) {
    case 'running': return 'badge-success'
    case 'installing': return 'badge-warning'
    case 'crashed': return 'badge-error'
    case 'stopped': return ''
    default: return 'badge-unknown'
  }
}

// badge class for a node state (online, limited, offline)
export function nodeStateClass(state) {
  switch (state) {
    case 'online': return 'badge-success'
    case 'limited': return 'badge-warning'
    default: return 'badge-error'
  }
}

// share of a part in a whole in percent, null when the whole is unknown
export function percentOf(part, whole) {
  const p = Number(part)
  const w = Number(whole)
  if (!Number.isFinite(p) || !Number.isFinite(w) || w <= 0) return null
  return Math.min(100, Math.max(0, (p / w) * 100))
}

// host usage of a node as percentages; null fields when the node did not report them
export function nodeUsage(node) {
  const h = node && node.host
  if (!h) return { cpu: null, memory: null, disk: null }
  return {
    cpu: Number.isFinite(h.cpuPercent) && h.cpuCores > 0 ? Math.min(100, Math.max(0, h.cpuPercent)) : null,
    memory: percentOf(h.memoryUsed, h.memoryTotal),
    disk: percentOf(h.diskUsed, h.diskTotal)
  }
}

// seconds -> "3d 4h", "5h 12m", "12m", "40s"; '' for missing or negative input
export function formatDuration(seconds) {
  const s = Math.floor(Number(seconds))
  if (!Number.isFinite(s) || s < 0) return ''
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d > 0) return h > 0 ? `${d}d ${h}h` : `${d}d`
  if (h > 0) return m > 0 ? `${h}h ${m}m` : `${h}h`
  if (m > 0) return `${m}m`
  return `${s}s`
}

// seconds since an ISO timestamp, null when missing; `now` in ms
export function secondsSince(iso, now = Date.now()) {
  if (!iso) return null
  const t = new Date(iso).getTime()
  if (!Number.isFinite(t)) return null
  return Math.max(0, Math.floor((now - t) / 1000))
}

// the label of a node of the status response
export function statusNodeName(node) {
  if (!node) return ''
  return node.nickname || node.name || ''
}

export function matchesStateFilter(server, filter) {
  switch (filter) {
    case 'running': return server.state === 'running'
    case 'stopped': return server.state === 'stopped'
    case 'problems': return server.state === 'crashed' || server.state === 'unknown' || server.state === 'installing' || isHighCpu(server)
    default: return true
  }
}

// filters the server rows by a free text query (name, type, id, node name) and a state filter
export function filterStatusServers(servers, { query = '', state = 'all' } = {}, nodesById = {}) {
  const q = String(query || '').trim().toLowerCase()
  return (servers || []).filter(s => {
    if (!matchesStateFilter(s, state)) return false
    if (!q) return true
    const node = nodesById[s.nodeId]
    return [s.name, s.type, s.id, statusNodeName(node)].join(' ').toLowerCase().indexOf(q) !== -1
  })
}

// order of the states when sorting by state: what needs attention first
const STATE_RANK = { crashed: 0, unknown: 1, installing: 2, running: 3, stopped: 4 }

function sortValue(server, key, nodesById, now) {
  switch (key) {
    case 'name': return String(server.name || '').toLowerCase()
    case 'state': return STATE_RANK[server.state] ?? 5
    case 'node': return statusNodeName(nodesById[server.nodeId]).toLowerCase()
    case 'cpu': return server.cpu ?? null
    case 'memory': return server.memory ?? null
    case 'players': return server.players ?? null
    case 'uptime': return secondsSince(server.startedAt, now)
    default: return null
  }
}

// sorts server rows by a column; missing values (null) always go last, ties are broken by name
export function sortStatusServers(servers, key = 'name', dir = 'asc', nodesById = {}, now = Date.now()) {
  const sign = dir === 'desc' ? -1 : 1
  return [...(servers || [])].sort((a, b) => {
    const va = sortValue(a, key, nodesById, now)
    const vb = sortValue(b, key, nodesById, now)
    if (va === null && vb !== null) return 1
    if (vb === null && va !== null) return -1
    if (va !== null && vb !== null && va !== vb) {
      if (typeof va === 'string') return sign * va.localeCompare(vb)
      return sign * (va < vb ? -1 : 1)
    }
    return String(a.name || '').localeCompare(String(b.name || ''))
  })
}

// clicking a column header: the same column flips the direction, a new one starts with its natural order
// (names ascending, numbers descending so the biggest consumer comes first)
export function nextSort(current, key) {
  if (current && current.key === key) return { key, dir: current.dir === 'asc' ? 'desc' : 'asc' }
  return { key, dir: key === 'name' || key === 'node' || key === 'state' ? 'asc' : 'desc' }
}

// thresholds for the attention list (percent)
export const LIMITS = { cpu: 90, disk: 90, memory: 95 }

export function isHighCpu(server) {
  return server.state === 'running' && Number.isFinite(server.cpu) && server.cpu >= LIMITS.cpu
}

// Everything that needs a look, most urgent first. Empty when all is well, so the page can leave the
// attention area out. Each item: { id, severity: 'error' | 'warning', kind, name, nodeId?, serverId?, value?,
// detail? }; `kind` picks the i18n text under status.attention.
export function attentionItems(status) {
  if (!status) return []
  const nodes = status.nodes || []
  const byId = Object.fromEntries(nodes.map(n => [n.id, n]))
  const out = []
  for (const n of nodes) {
    if (n.state === 'offline') out.push({ id: 'node-offline-' + n.id, severity: 'error', kind: 'NodeOffline', name: statusNodeName(n), nodeId: n.id, detail: n.error || '' })
  }
  for (const s of status.servers || []) {
    if (s.state === 'crashed') out.push({ id: 'crashed-' + s.id, severity: 'error', kind: 'ServerCrashed', name: s.name, serverId: s.id, nodeId: s.nodeId, detail: statusNodeName(byId[s.nodeId]) })
  }
  for (const n of nodes) {
    const u = nodeUsage(n)
    if (u.disk !== null && u.disk >= LIMITS.disk) out.push({ id: 'disk-' + n.id, severity: u.disk >= 97 ? 'error' : 'warning', kind: 'DiskFull', name: statusNodeName(n), nodeId: n.id, value: u.disk })
    if (u.memory !== null && u.memory >= LIMITS.memory) out.push({ id: 'memory-' + n.id, severity: 'warning', kind: 'MemoryFull', name: statusNodeName(n), nodeId: n.id, value: u.memory })
  }
  for (const s of status.servers || []) {
    if (isHighCpu(s)) out.push({ id: 'cpu-' + s.id, severity: 'warning', kind: 'ServerCpu', name: s.name, serverId: s.id, nodeId: s.nodeId, value: s.cpu })
  }
  for (const n of nodes) {
    if (n.state === 'limited') out.push({ id: 'node-limited-' + n.id, severity: 'warning', kind: 'NodeLimited', name: statusNodeName(n), nodeId: n.id, detail: n.version || '' })
  }
  return out
}

// Keeps the last `max` samples per key across refreshes for the sparklines: node CPU by node id and the
// total of players online. Returns a new history object; inputs are not changed.
export function recordHistory(history, status, max = 40) {
  const next = { nodes: { ...((history && history.nodes) || {}) }, players: ((history && history.players) || []).slice() }
  if (!status) return next
  const push = (arr, v) => {
    const a = arr ? arr.slice(-(max - 1)) : []
    a.push(v)
    return a
  }
  const seen = new Set()
  for (const n of status.nodes || []) {
    seen.add(String(n.id))
    const u = nodeUsage(n)
    if (u.cpu !== null) next.nodes[n.id] = push(next.nodes[n.id], u.cpu)
  }
  for (const id of Object.keys(next.nodes)) if (!seen.has(id)) delete next.nodes[id]
  const t = status.totals || {}
  if (t.playersKnown) next.players = push(next.players, t.playersOnline || 0)
  return next
}

// Runs fn every `interval` ms while the document is visible. Hidden tabs do not poll; when the tab
// becomes visible again and the last run is older than the interval, fn runs at once.
// Returns a stop function. `doc` and `timers` are injectable for tests.
export function createVisibleInterval(fn, interval, doc = globalThis.document, timers = globalThis) {
  let timer = null
  let last = 0
  let stopped = false

  const run = () => {
    last = Date.now()
    fn()
  }
  const start = () => {
    if (timer === null) timer = timers.setInterval(run, interval)
  }
  const pause = () => {
    if (timer !== null) {
      timers.clearInterval(timer)
      timer = null
    }
  }
  const onVisibility = () => {
    if (stopped) return
    if (doc.visibilityState === 'hidden') {
      pause()
      return
    }
    if (Date.now() - last >= interval) run()
    start()
  }

  last = Date.now()
  if (!doc || doc.visibilityState !== 'hidden') start()
  if (doc) doc.addEventListener('visibilitychange', onVisibility)

  return () => {
    stopped = true
    pause()
    if (doc) doc.removeEventListener('visibilitychange', onVisibility)
  }
}
