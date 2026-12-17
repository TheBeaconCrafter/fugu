import { serverAddress } from './format'
import { nodeDisplayName } from './identity'

// Client side filtering/sorting for the server list. The API only supports a
// name filter, so status and node filters are applied on the loaded page(s).

export const STATUS_FILTERS = ['all', 'online', 'offline', 'installing']

export function normalizeQuery(q) {
  return typeof q === 'string' ? q.trim().toLowerCase() : ''
}

export function matchesQuery(server, query) {
  const q = normalizeQuery(query)
  if (!q) return true
  const haystack = [
    server.name,
    server.id,
    server.slug,
    server.type,
    server.node && server.node.name,
    server.node && server.node.nickname,
    serverAddress(server)
  ].filter(Boolean).join(' ').toLowerCase()
  return q.split(/\s+/).every(part => haystack.indexOf(part) !== -1)
}

export function matchesStatus(server, status) {
  if (!status || status === 'all') return true
  return server.online === status
}

// The server list api scrubs node ids (they are 0 for everyone), so nodes
// are told apart by id when present and by name otherwise.
export function nodeKey(server) {
  const node = server.node
  const id = node && node.id ? node.id : server.nodeId
  if (id) return String(id)
  return node && node.name ? 'name:' + node.name : ''
}

export function matchesNode(server, key) {
  if (key === undefined || key === null || key === '' || key === 'all') return true
  return nodeKey(server) === String(key)
}

export function filterServers(servers, { query = '', status = 'all', node = 'all' } = {}) {
  return servers.filter(s => matchesQuery(s, query) && matchesStatus(s, status) && matchesNode(s, node))
}

// distinct nodes of the loaded servers, sorted by name, for the node filter
export function nodesOf(servers) {
  const seen = new Map()
  for (const s of servers) {
    if (!s.node) continue
    const key = nodeKey(s)
    if (key && !seen.has(key)) seen.set(key, { key, name: nodeDisplayName(s.node) || key })
  }
  return [...seen.values()].sort((a, b) => String(a.name).localeCompare(String(b.name)))
}

export function countByStatus(servers) {
  const counts = { all: servers.length, online: 0, offline: 0, installing: 0 }
  for (const s of servers) {
    if (counts[s.online] !== undefined) counts[s.online]++
  }
  return counts
}

// meter colour class for a usage percentage
export function meterLevel(percent) {
  if (percent >= 90) return 'meter-error'
  if (percent >= 70) return 'meter-warning'
  return ''
}

// temporaryBadge describes the "temporary" mark of a server the Minecraft
// network screen tears down (server.temporary from the API), or null.
// key/params are i18n: servers.TemporaryEnds {when}, TemporaryWhenEmpty
// {time}, TemporaryPaused. soon is true within the last hour.
export function temporaryBadge(server, now = Date.now()) {
  const temp = server && server.temporary
  if (!temp) return null
  if (temp.paused) return { key: 'servers.TemporaryPaused', expiresAt: temp.expiresAt || null, soon: false }
  const end = temp.expiresAt ? new Date(temp.expiresAt).getTime() : NaN
  if (Number.isFinite(end)) {
    return { key: 'servers.TemporaryEnds', expiresAt: temp.expiresAt, emptyMinutes: temp.emptyMinutes || 0, soon: end - now < 3600 * 1000 }
  }
  if (temp.emptyMinutes > 0) return { key: 'servers.TemporaryWhenEmpty', emptyMinutes: temp.emptyMinutes, soon: false }
  return null
}
