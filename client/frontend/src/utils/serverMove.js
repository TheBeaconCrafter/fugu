// Pure helpers for moving servers between nodes (server admin tab and the
// network screen). Kept free of Vue so they can be unit tested, see
// serverMove.test.js. API reference: docs/features/server-move.md

export const MOVE_POLL_MS = 2000

// nodes a server on nodeId can move to, by name
export function moveTargets(nodes, nodeId) {
  return (nodes || [])
    .filter((n) => n && n.id !== nodeId)
    .slice()
    .sort((a, b) => String(a.name || '').localeCompare(String(b.name || '')))
}

export function isRunning(move) {
  return !!move && move.status === 'running'
}

// the move of a list that is still running, if any
export function activeMove(moves) {
  return (moves || []).find(isRunning) || null
}

// 0..100 for the copy of the server's archive, null when unknown
export function copyPercent(move) {
  if (!move || !move.archiveSize) return null
  const p = Math.floor((100 * (move.bytesSent || 0)) / move.archiveSize)
  return Math.max(0, Math.min(100, p))
}

// what can be done with a finished move: rollback, cleanup
export function moveActions(move) {
  if (!move || isRunning(move)) return { rollback: false, cleanup: false }
  return { rollback: !!move.canRollback, cleanup: !!move.canCleanup }
}

// a rollback the new node did not answer to can be forced (the copy there is
// parked once the node is back)
export function canForceRollback(error) {
  return !!error && error.code === 'ErrMoveNodeUnreachable'
}

// i18n key under servers.move.state for the old copy of a move
export function sourceStateKey(move) {
  if (!move || move.kind === 'rollback') return ''
  switch (move.sourceState) {
    case 'parked':
    case 'stale':
    case 'restored':
    case 'replaced':
    case 'removed':
      return move.sourceState
  }
  return ''
}

// "1.5 GB" style sizes for the archive
export function formatBytes(n) {
  if (!n || n < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return (i === 0 ? String(v) : v.toFixed(v < 10 ? 1 : 0)) + ' ' + units[i]
}

// "3 min 5 s"
export function formatDuration(ms) {
  if (ms == null || ms < 0) return ''
  const s = Math.round(ms / 1000)
  if (s < 60) return s + ' s'
  const m = Math.floor(s / 60)
  if (m < 60) return m + ' min' + (s % 60 ? ' ' + (s % 60) + ' s' : '')
  const h = Math.floor(m / 60)
  return h + ' h' + (m % 60 ? ' ' + (m % 60) + ' min' : '')
}

// start option of the form ('auto', 'yes', 'no') -> API value
export function startValue(option) {
  if (option === 'yes') return true
  if (option === 'no') return false
  return undefined
}

// request of the network "move" action, null while the form is incomplete
export function networkMoveRequest(member, form) {
  if (!member || !form) return null
  if (form.nodeId === null || form.nodeId === undefined || form.nodeId === '') return null
  const nodeId = Number(form.nodeId)
  if (!Number.isInteger(nodeId) || nodeId < 0 || nodeId === member.nodeId) return null
  const req = { server: member.serverId, nodeId }
  const start = startValue(form.start)
  if (start !== undefined) req.start = start
  if (form.keepAddresses) req.keepAddresses = true
  if (form.restart && form.restart !== 'none') req.restartProxies = form.restart
  return req
}
