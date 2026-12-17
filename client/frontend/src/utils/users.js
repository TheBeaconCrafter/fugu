// Helpers for the user management screens (views/UserList.vue, UserView.vue,
// RoleList.vue, AuditLog.vue). The API is documented in docs/features/users.md.
// Everything here is pure so it can be unit tested.

export const USER_STATUSES = ['active', 'suspended', 'locked']
export const USER_SORTS = ['id', 'username', 'email', 'createdAt', 'lastLogin', 'status']
export const LAST_LOGIN_FILTERS = ['any', '7d', '30d', '90d', 'older', 'never']
export const PAGE_SIZES = [20, 50, 100]
const DAY = 24 * 60 * 60 * 1000

export const DEFAULT_USER_FILTERS = Object.freeze({
  q: '',
  status: '',
  role: '',
  admin: '',
  lastLogin: 'any',
  sort: 'id',
  order: 'asc',
  page: 1,
  limit: 20
})

function str(v) {
  if (Array.isArray(v)) v = v[0]
  return typeof v === 'string' ? v : (v === undefined || v === null ? '' : String(v))
}

function positiveInt(v, fallback) {
  const n = Number.parseInt(str(v), 10)
  return Number.isFinite(n) && n > 0 ? n : fallback
}

// Reads the list state from the route query, dropping anything invalid, so a
// shared or reloaded URL shows the same view.
export function userFiltersFromQuery(query = {}) {
  const f = { ...DEFAULT_USER_FILTERS }
  f.q = str(query.q).slice(0, 200)
  const status = str(query.status)
  if (USER_STATUSES.includes(status)) f.status = status
  const role = str(query.role)
  if (/^\d+$/.test(role)) f.role = role
  const admin = str(query.admin)
  if (admin === 'true' || admin === 'false') f.admin = admin
  const lastLogin = str(query.lastLogin)
  if (LAST_LOGIN_FILTERS.includes(lastLogin)) f.lastLogin = lastLogin
  const sort = str(query.sort)
  if (USER_SORTS.includes(sort)) f.sort = sort
  if (str(query.order) === 'desc') f.order = 'desc'
  f.page = positiveInt(query.page, 1)
  const limit = positiveInt(query.limit, DEFAULT_USER_FILTERS.limit)
  f.limit = PAGE_SIZES.includes(limit) ? limit : DEFAULT_USER_FILTERS.limit
  return f
}

// The inverse of userFiltersFromQuery: only values that differ from the
// defaults end up in the URL.
export function userFiltersToQuery(filters) {
  const out = {}
  for (const [key, def] of Object.entries(DEFAULT_USER_FILTERS)) {
    const v = filters[key]
    if (v === undefined || v === null || v === '' || v === def) continue
    out[key] = String(v)
  }
  return out
}

// Number of filters (not search, sort or paging) that narrow the list.
export function activeFilterCount(filters) {
  let n = 0
  if (filters.status) n++
  if (filters.role) n++
  if (filters.admin) n++
  if (filters.lastLogin && filters.lastLogin !== 'any') n++
  return n
}

// Query parameters for GET /api/users/details. now is injectable for tests.
export function userFiltersToParams(filters, now = Date.now()) {
  const p = {
    sort: filters.sort || 'id',
    order: filters.order === 'desc' ? 'desc' : 'asc',
    page: filters.page || 1,
    limit: filters.limit || DEFAULT_USER_FILTERS.limit
  }
  const q = str(filters.q).trim()
  if (q) p.q = q
  if (filters.status) p.status = filters.status
  if (filters.role) p.role = filters.role
  if (filters.admin) p.admin = filters.admin
  switch (filters.lastLogin) {
    case '7d':
    case '30d':
    case '90d':
      p.lastLoginAfter = new Date(now - Number.parseInt(filters.lastLogin, 10) * DAY).toISOString()
      break
    case 'older':
      // logged in at some point, but not in the last 90 days
      p.lastLoginBefore = new Date(now - 90 * DAY).toISOString()
      p.neverLoggedIn = 'false'
      break
    case 'never':
      p.neverLoggedIn = 'true'
      break
  }
  return p
}

// Clicking a column header: same column flips the order, a new column starts
// ascending (dates start with the newest first).
export function nextSort(filters, column) {
  if (filters.sort === column) {
    return { sort: column, order: filters.order === 'asc' ? 'desc' : 'asc' }
  }
  const newestFirst = column === 'lastLogin' || column === 'createdAt'
  return { sort: column, order: newestFirst ? 'desc' : 'asc' }
}

function toTime(v) {
  if (!v) return NaN
  const t = v instanceof Date ? v.getTime() : new Date(v).getTime()
  return t
}

// What to show for a user's account state. An automatic lock whose
// lockedUntil passed counts as active again (the server does the same).
// Returns { key, badge, reason, until } where key is
// active | suspended | locked | lockedAuto.
export function userStatus(user, now = Date.now()) {
  const status = (user && user.status) || 'active'
  const reason = (user && user.statusReason) || ''
  if (status === 'suspended') return { key: 'suspended', badge: 'error', reason, until: null }
  if (status === 'locked') {
    const until = toTime(user.lockedUntil)
    if (Number.isFinite(until)) {
      if (until <= now) return { key: 'active', badge: 'success', reason: '', until: null }
      return { key: 'lockedAuto', badge: 'warning', reason, until: new Date(until) }
    }
    return { key: 'locked', badge: 'warning', reason, until: null }
  }
  return { key: 'active', badge: 'success', reason: '', until: null }
}

export function isBlocked(user, now = Date.now()) {
  return userStatus(user, now).key !== 'active'
}

// "1-20 of 134". Returns zeros for an empty list.
export function pageRange(paging, shown) {
  const total = Number((paging && paging.total) || 0)
  const size = Number((paging && (paging.pageSize || paging.size)) || 20)
  const page = Number((paging && paging.page) || 1)
  const pages = Math.max(1, Math.ceil(total / size))
  if (total === 0 || !shown) return { from: 0, to: 0, total, page, pages }
  const from = (page - 1) * size + 1
  return { from, to: Math.min(total, from + shown - 1), total, page, pages }
}

// Groups the per user results of POST /api/users/bulk by error code.
// Returns { succeeded, failed, errors: [{ code, ids }] } with the
// most frequent error first.
export function summarizeBulk(result) {
  const results = (result && result.results) || []
  const byCode = new Map()
  let succeeded = 0
  let failed = 0
  for (const r of results) {
    if (r.ok) {
      succeeded++
      continue
    }
    failed++
    const code = (r.error && r.error.code) || 'ErrUnknownError'
    if (!byCode.has(code)) byCode.set(code, [])
    byCode.get(code).push(r.id)
  }
  const errors = [...byCode.entries()].map(([code, ids]) => ({ code, ids })).sort((a, b) => b.ids.length - a.ids.length)
  return {
    succeeded: result && Number.isFinite(result.succeeded) ? result.succeeded : succeeded,
    failed: result && Number.isFinite(result.failed) ? result.failed : failed,
    errors
  }
}

// Bulk actions and the scope each needs (in addition to users.info.view).
export const BULK_ACTIONS = [
  { action: 'activate', scope: 'users.status.edit', destructive: false },
  { action: 'suspend', scope: 'users.status.edit', destructive: true, reason: true },
  { action: 'lock', scope: 'users.status.edit', destructive: true, reason: true },
  { action: 'requirePasswordReset', scope: 'users.security.edit', destructive: false },
  { action: 'revokeSessions', scope: 'users.sessions.edit', destructive: true },
  { action: 'assignRoles', scope: 'users.perms.edit', destructive: false },
  { action: 'delete', scope: 'users.info.edit', destructive: true }
]

export function allowedBulkActions(hasScope) {
  if (!hasScope('users.info.view')) return []
  return BULK_ACTIONS.filter(a => hasScope(a.scope))
}

// A short, human description of a user agent: "Firefox on macOS".
// Returns '' when nothing is recognised.
export function describeUserAgent(ua) {
  if (typeof ua !== 'string' || !ua) return ''
  let browser = ''
  if (/Edg\//.test(ua)) browser = 'Edge'
  else if (/OPR\/|Opera/.test(ua)) browser = 'Opera'
  else if (/Firefox\//.test(ua)) browser = 'Firefox'
  else if (/Chrome\/|CriOS\//.test(ua)) browser = 'Chrome'
  else if (/Safari\//.test(ua) && /Version\//.test(ua)) browser = 'Safari'
  else if (/^curl\//.test(ua)) browser = 'curl'
  else if (/okhttp|python-requests|Go-http-client|axios/i.test(ua)) browser = ua.split('/')[0]

  let os = ''
  if (/iPhone|iPad|iPod/.test(ua)) os = 'iOS'
  else if (/Android/.test(ua)) os = 'Android'
  else if (/Mac OS X|Macintosh/.test(ua)) os = 'macOS'
  else if (/Windows/.test(ua)) os = 'Windows'
  else if (/CrOS/.test(ua)) os = 'ChromeOS'
  else if (/Linux/.test(ua)) os = 'Linux'

  if (browser && os) return `${browser} on ${os}`
  return browser || os
}

// Groups global scopes for the role and permission editors. Takes the list
// of GET /api/scopes ([{ value, forServer }]) or plain strings; server scopes
// are skipped. Known groups keep a fixed order, unknown prefixes follow.
const GROUP_ORDER = ['general', 'servers', 'nodes', 'users', 'templates', 'automations', 'backups', 'beaconlabs', 'network', 'audit', 'other']
const GENERAL = ['admin', 'login', 'self.edit', 'self.clients', 'settings.edit', 'status.view']

export function scopeGroup(scope) {
  if (GENERAL.includes(scope)) return 'general'
  if (scope.startsWith('server.') || scope === 'servers.create') return 'servers'
  if (scope.startsWith('nodes.')) return 'nodes'
  if (scope.startsWith('users.') || scope.startsWith('user.')) return 'users'
  if (scope.startsWith('templates.')) return 'templates'
  if (scope.startsWith('automations.') || scope.startsWith('automation.')) return 'automations'
  if (scope.startsWith('backups.')) return 'backups'
  if (scope.startsWith('beaconlabs.')) return 'beaconlabs'
  if (scope.startsWith('network.')) return 'network'
  if (scope.startsWith('audit.')) return 'audit'
  if (scope.startsWith('self.') || scope.startsWith('settings.')) return 'general'
  return 'other'
}

// scopes the panel uses internally; nobody should hand them out by hand
const INTERNAL_SCOPES = ['oauth2.auth', 'panel']

export function groupGlobalScopes(list) {
  const groups = new Map()
  for (const item of list || []) {
    const value = typeof item === 'string' ? item : item && item.value
    if (!value || INTERNAL_SCOPES.includes(value)) continue
    if (typeof item === 'object' && item.forServer && value !== 'server.create') continue
    const g = scopeGroup(value)
    if (!groups.has(g)) groups.set(g, [])
    if (!groups.get(g).includes(value)) groups.get(g).push(value)
  }
  return GROUP_ORDER.filter(g => groups.has(g)).map(key => ({
    key,
    // general keeps its well known order, the rest are alphabetical
    scopes: key === 'general'
      ? groups.get(key).sort((a, b) => orderIndex(a) - orderIndex(b))
      : groups.get(key).sort()
  }))
}

function orderIndex(scope) {
  const i = GENERAL.indexOf(scope)
  return i === -1 ? GENERAL.length : i
}

// i18n key fragment for a scope: users.info.view -> users-info-view
export function scopeKey(scope) {
  return String(scope).replace(/\./g, '-')
}

// --- audit log -------------------------------------------------------------

export const DEFAULT_AUDIT_FILTERS = Object.freeze({
  q: '',
  action: '',
  actor: '',
  actorType: '',
  client: '',
  targetType: '',
  targetId: '',
  ip: '',
  success: '',
  range: 'any',
  page: 1,
  limit: 50
})

export const AUDIT_RANGES = ['any', '1h', '24h', '7d', '30d']
const RANGE_MS = { '1h': 60 * 60 * 1000, '24h': DAY, '7d': 7 * DAY, '30d': 30 * DAY }

export function auditFiltersFromQuery(query = {}) {
  const f = { ...DEFAULT_AUDIT_FILTERS }
  const action = str(query.action)
  if (/^[a-z0-9_.]*\*?$/i.test(action)) f.action = action.slice(0, 100)
  const actor = str(query.actor)
  if (/^\d+$/.test(actor)) f.actor = actor
  const actorType = str(query.actorType)
  if (AUDIT_ACTOR_TYPES.includes(actorType)) f.actorType = actorType
  f.client = str(query.client).slice(0, 100)
  f.q = str(query.q).slice(0, 200)
  f.targetType = str(query.targetType).slice(0, 50)
  f.targetId = str(query.targetId).slice(0, 100)
  f.ip = str(query.ip).slice(0, 64)
  const success = str(query.success)
  if (success === 'true' || success === 'false') f.success = success
  const range = str(query.range)
  if (AUDIT_RANGES.includes(range)) f.range = range
  f.page = positiveInt(query.page, 1)
  const limit = positiveInt(query.limit, DEFAULT_AUDIT_FILTERS.limit)
  f.limit = Math.min(100, limit)
  return f
}

export function auditFiltersToQuery(filters) {
  const out = {}
  for (const [key, def] of Object.entries(DEFAULT_AUDIT_FILTERS)) {
    const v = filters[key]
    if (v === undefined || v === null || v === '' || v === def) continue
    out[key] = String(v)
  }
  return out
}

export function auditFiltersToParams(filters, now = Date.now()) {
  const p = { page: filters.page || 1, limit: filters.limit || DEFAULT_AUDIT_FILTERS.limit }
  for (const key of ['q', 'action', 'actor', 'actorType', 'client', 'targetType', 'targetId', 'ip', 'success']) {
    const v = str(filters[key]).trim()
    if (v) p[key] = v
  }
  if (RANGE_MS[filters.range]) p.since = new Date(now - RANGE_MS[filters.range]).toISOString()
  return p
}

export const AUDIT_ACTOR_TYPES = ['user', 'client', 'system', 'anonymous']

// The "who" filter as one <select> value: "user:7", "client:ci-bot", "system",
// "anonymous" or "" for anyone.
export function auditWhoValue(filters) {
  if (filters.actor) return 'user:' + filters.actor
  if (filters.client) return 'client:' + filters.client
  return filters.actorType || ''
}

// The filters a "who" <select> value stands for (clears the other who filters).
export function auditWhoPatch(value) {
  const patch = { actor: '', actorType: '', client: '' }
  const v = str(value)
  if (v.startsWith('user:')) patch.actor = v.slice(5)
  else if (v.startsWith('client:')) patch.client = v.slice(7)
  else if (AUDIT_ACTOR_TYPES.includes(v)) patch.actorType = v
  return patch
}

// The <select> value of an actor from GET /api/audit/actors.
export function auditActorValue(actor) {
  if (!actor) return ''
  if (actor.type === 'client' && actor.clientId) return 'client:' + actor.clientId
  if (actor.type === 'user' && actor.id) return 'user:' + actor.id
  return actor.type === 'system' || actor.type === 'anonymous' ? actor.type : ''
}

// The "on what" filter as one <select> value: "server|ab12cd34" for one
// target, "server|" for every server, "" for anything.
export function auditTargetValue(filters) {
  if (!filters.targetType) return ''
  return filters.targetType + '|' + (filters.targetId || '')
}

export function auditTargetPatch(value) {
  const v = str(value)
  const i = v.indexOf('|')
  if (!v || i === -1) return { targetType: '', targetId: '' }
  return { targetType: v.slice(0, i), targetId: v.slice(i + 1) }
}

// Targets from GET /api/audit/targets grouped by type for <optgroup>s, in
// the order they arrive (most recent first inside a type).
export function groupAuditTargets(targets) {
  const groups = new Map()
  for (const tg of targets || []) {
    if (!tg || !tg.type || !tg.id) continue
    if (!groups.has(tg.type)) groups.set(tg.type, [])
    groups.get(tg.type).push(tg)
  }
  return [...groups.entries()].map(([type, items]) => ({ type, items }))
}

// i18n key of a target type ("backup.target" -> "users.audit.targetType.backup_target").
export function auditTargetTypeKey(type) {
  return 'users.audit.targetType.' + str(type).replace(/\./g, '_')
}

// "user.status.change" -> "user". Used to group the action filter.
export function auditActionGroup(action) {
  const s = str(action)
  const i = s.indexOf('.')
  return i === -1 ? s : s.slice(0, i)
}

// Groups action names for a <select> with <optgroup>s.
export function groupAuditActions(actions) {
  const groups = new Map()
  for (const a of [...new Set(actions || [])].sort()) {
    const g = auditActionGroup(a)
    if (!groups.has(g)) groups.set(g, [])
    groups.get(g).push(a)
  }
  return [...groups.entries()].map(([group, items]) => ({ group, actions: items }))
}

// Flattens an entry's details into [label, text] rows for the details
// drawer. Nested values are shown as compact JSON.
export function auditDetailRows(details) {
  if (!details || typeof details !== 'object') return []
  return Object.keys(details).sort().map(key => {
    const v = details[key]
    let text
    if (v === null || v === undefined) text = '-'
    else if (typeof v === 'object') text = JSON.stringify(v)
    else text = String(v)
    return [key, text]
  })
}

// The name of who did something, for a log row.
export function auditActor(entry) {
  if (!entry) return ''
  if (entry.actorName) return entry.actorName
  if (entry.actorType === 'client' && entry.actorClientId) return entry.actorClientId
  if (entry.actorType === 'user' && entry.actorId) return '#' + entry.actorId
  return entry.actorType || ''
}

// The name of what was acted on, for a log row.
export function auditTarget(entry) {
  if (!entry || !entry.targetType) return ''
  return entry.targetName || entry.targetId || ''
}

// Where a target links to inside the panel, or null.
export function auditTargetRoute(entry) {
  if (!entry || !entry.targetId) return null
  switch (entry.targetType) {
    case 'user':
      return /^\d+$/.test(String(entry.targetId)) ? { name: 'UserView', params: { id: String(entry.targetId) } } : null
    case 'server':
      return { name: 'ServerView', params: { id: String(entry.targetId) } }
    case 'node':
      return /^\d+$/.test(String(entry.targetId)) ? { name: 'NodeView', params: { id: String(entry.targetId) } } : null
    default:
      return null
  }
}

// A throwaway password for invited accounts: the person sets their own one
// through the invite link, nobody ever sees this one.
const PASSWORD_ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789-_'
export function randomPassword(length = 32, cryptoImpl = globalThis.crypto) {
  const bytes = new Uint8Array(length)
  cryptoImpl.getRandomValues(bytes)
  let out = ''
  for (const b of bytes) out += PASSWORD_ALPHABET[b % PASSWORD_ALPHABET.length]
  return out
}

// A username suggestion from an email address, at least 5 characters as
// the panel requires: "jo.doe@x.com" -> "jo.doe"
export function usernameFromEmail(email) {
  const local = String(email || '').split('@')[0].replace(/[^a-zA-Z0-9._-]/g, '').slice(0, 100)
  if (!local) return ''
  return local.length >= 5 ? local : (local + '_user').slice(0, Math.max(5, local.length + 5))
}

// One line under the action on phones: who · what · when. The target is
// left out when it is the actor (a sign-in targets the user who signed in).
export function auditSubline(actor, target, when) {
  return [actor, target && target !== actor ? target : '', when].filter(Boolean).join(' · ')
}
