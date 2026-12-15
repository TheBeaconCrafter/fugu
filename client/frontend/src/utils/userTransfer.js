// Moving a deleted user's server access to another account (DELETE
// /api/users/:id?transferTo= and bulk delete with transferTo, see
// docs/features/users.md). Pure functions, see userTransfer.test.js.

// Flattens the server access of the users about to be deleted.
// `accessById` maps user IDs to GET /api/users/:id/servers answers (or null
// when it could not be loaded). Returns the servers sorted by name, the
// users who reach every server through a panel permission (that part is not
// moved) and whether some lists are missing.
export function transferSummary(users, accessById) {
  const servers = []
  const allServers = []
  let missing = 0
  for (const u of users || []) {
    const access = accessById ? accessById[u.id] : undefined
    if (!access) {
      missing++
      continue
    }
    if (access.allServers) allServers.push(u.username)
    for (const s of access.servers || []) {
      servers.push({
        key: u.id + ':' + s.serverId,
        userId: u.id,
        username: u.username,
        serverId: s.serverId,
        serverName: s.serverName || s.serverId,
        nodeName: s.nodeName || ''
      })
    }
  }
  servers.sort((a, b) => a.serverName.localeCompare(b.serverName) || a.username.localeCompare(b.username))
  const distinct = new Set(servers.map(s => s.serverId)).size
  return { servers, distinct, allServers, missing }
}

// choice: { mode: 'transfer' | 'drop', target: user | null }
// The transferTo value for the API, or undefined to delete without moving.
export function transferTo(choice) {
  if (!choice || choice.mode !== 'transfer' || !choice.target) return undefined
  return choice.target.id
}

// Whether the delete can run: picking "transfer" needs a target user.
export function transferReady(choice) {
  if (!choice || choice.mode !== 'transfer') return true
  return !!(choice.target && choice.target.id)
}

// Users the picker offers: never one of the users being deleted.
export function pickerCandidates(results, excludeIds) {
  const exclude = new Set(excludeIds || [])
  return (results || []).filter(u => u && u.id && !exclude.has(u.id))
}
