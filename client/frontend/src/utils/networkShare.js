// Sharing a temporary server with someone from the network screen: what
// they may do (a preset of server scopes) and for how long.

const VIEW = ['server.view', 'server.status', 'server.stats', 'server.console']
const PLAY = [...VIEW, 'server.start', 'server.stop', 'server.console.send', 'server.files.view', 'server.sftp']
const MANAGE = [
  ...PLAY,
  'server.kill',
  'server.install',
  'server.files.edit',
  'server.data.view',
  'server.data.edit',
  'server.backup.view',
  'server.backup.create',
  'server.backup.restore',
  'server.software.view'
]

export const SHARE_ROLES = { view: VIEW, play: PLAY, manage: MANAGE }

// 'teardown' gives access without an end of its own: it goes with the server
export const SHARE_DURATIONS = ['teardown', '1d', '7d']
const DAYS = { '1d': 1, '7d': 7 }

// the request body for PUT /api/servers/{id}/user/{email}, or null when the
// input is not usable. A duration that outlasts the server's lifetime is left
// without an end: the access goes with the server anyway.
export function shareRequest({ email, role, duration }, { expiresAt = null, now = Date.now() } = {}) {
  const address = String(email || '').trim()
  if (!/^[^\s@]+@[^\s@]+$/.test(address) || !SHARE_ROLES[role] || !SHARE_DURATIONS.includes(duration)) return null
  const body = { email: address, scopes: [...SHARE_ROLES[role]] }
  if (DAYS[duration]) {
    const end = now + DAYS[duration] * 86400 * 1000
    const serverEnd = expiresAt ? new Date(expiresAt).getTime() : NaN
    if (!(Number.isFinite(serverEnd) && serverEnd <= end)) body.expiresAt = new Date(end).toISOString()
  }
  return body
}
