import { serverAddress } from './format'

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
    server.type,
    server.node && server.node.name,
    serverAddress(server)
  ].filter(Boolean).join(' ').toLowerCase()
  return q.split(/\s+/).every(part => haystack.indexOf(part) !== -1)
}

export function matchesStatus(server, status) {
  if (!status || status === 'all') return true
  return server.online === status
}

export function matchesNode(server, nodeId) {
  if (nodeId === undefined || nodeId === null || nodeId === '' || nodeId === 'all') return true
  const id = server.node ? server.node.id : server.nodeId
  return String(id) === String(nodeId)
}

export function filterServers(servers, { query = '', status = 'all', node = 'all' } = {}) {
  return servers.filter(s => matchesQuery(s, query) && matchesStatus(s, status) && matchesNode(s, node))
}

// distinct nodes of the loaded servers, sorted by name, for the node filter
export function nodesOf(servers) {
  const seen = new Map()
  for (const s of servers) {
    if (!s.node) continue
    const id = s.node.id !== undefined ? s.node.id : s.nodeId
    if (!seen.has(String(id))) seen.set(String(id), { id, name: s.node.name || String(id) })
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
