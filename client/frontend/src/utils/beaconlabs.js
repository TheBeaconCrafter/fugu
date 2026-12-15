// Pure helpers for the BeaconLabs page (views/BeaconLabs.vue and
// components/beaconlabs). No Vue in here so it can be unit tested, see
// beaconlabs.test.js. API reference: docs/features/beaconlabs.md.

export const BL_BASE = '/api/beaconlabs'

// Tabs of the page in display order. `scope` is the extra scope a tab needs on
// top of beaconlabs.view, `table` the plugin table whose absence hides it.
export const BL_TABS = [
  { id: 'overview' },
  { id: 'players', table: 'player_stats' },
  { id: 'punishments', table: 'punishments' },
  { id: 'reports', table: 'player_reports' },
  { id: 'whitelist', table: 'proxy_whitelist' },
  { id: 'legal', table: 'legal_acceptance' },
  { id: 'antiabuse', table: 'antibot_ip_cache' },
  { id: 'config' },
  { id: 'logs' }
]

// tables: { name: bool } from /state database.tables; unknown (missing map or
// key) counts as present so a tab is only hidden when the plugin really lacks it
export function visibleTabs(tables) {
  return BL_TABS.filter(tab => !tab.table || !tables || tables[tab.table] !== false).map(tab => tab.id)
}

export function tabOrDefault(tab, visible) {
  return visible.indexOf(tab) !== -1 ? tab : visible[0] || 'overview'
}

// --- setup ------------------------------------------------------------------

// status: GET /status. Returns { state, missing }:
// disabled -> the admin has not turned the page on
// setup    -> on, but proxy server or database are missing
// ready    -> everything needed is configured
export function setupState(status) {
  if (!status || !status.enabled) return { state: 'disabled', missing: [] }
  const missing = []
  if (!status.proxyConfigured) missing.push('proxy')
  if (!status.dbConfigured) missing.push('database')
  return { state: missing.length ? 'setup' : 'ready', missing }
}

// Sidebar: a route with meta.feature is only listed when the feature flag is on.
export function isFeatureVisible(meta, flags) {
  if (!meta || !meta.feature) return true
  return !!(flags && flags[meta.feature])
}

// --- errors -----------------------------------------------------------------

// axios error -> { status, code, msg }
export function describeError(e) {
  const response = (e && e.response) || {}
  const error = (response.data && response.data.error) || {}
  return {
    status: response.status || 0,
    code: error.code || (response.status ? 'ErrUnknownError' : 'ErrNetwork'),
    msg: error.msg || ''
  }
}

// What the UI should do with an error: setup (link to settings), missing (the
// plugin has no such table/feature), forbidden, readonly, invalid (show msg),
// notfound, down (proxy or database unreachable).
export function errorKind(err) {
  if (!err) return 'down'
  switch (err.code) {
    case 'ErrBeaconLabsDisabled':
    case 'ErrBeaconLabsDatabaseNotConfigured':
    case 'ErrBeaconLabsNoProxyServer':
      return 'setup'
    case 'ErrBeaconLabsTableMissing':
      return 'missing'
    case 'ErrBeaconLabsReadOnly':
      return 'readonly'
    case 'ErrBeaconLabsNotFound':
      return 'notfound'
  }
  if (err.status === 403) return 'forbidden'
  if (err.status === 400) return 'invalid'
  if (err.status === 404) return 'notfound'
  return 'down'
}

export function cleanParams(params = {}) {
  const out = {}
  Object.keys(params).forEach(k => {
    const v = params[k]
    if (v !== undefined && v !== null && v !== '' && v !== false) out[k] = v
  })
  return out
}

// --- pagination -------------------------------------------------------------

export function pageInfo(total, limit, offset) {
  const t = Math.max(0, Number(total) || 0)
  const l = Math.max(1, Number(limit) || 50)
  const o = Math.max(0, Math.min(Number(offset) || 0, t === 0 ? 0 : Math.floor((t - 1) / l) * l))
  return {
    page: Math.floor(o / l) + 1,
    pages: Math.max(1, Math.ceil(t / l)),
    from: t === 0 ? 0 : o + 1,
    to: Math.min(t, o + l),
    offset: o,
    hasPrev: o > 0,
    hasNext: o + l < t
  }
}

// --- validation (mirrors beaconlabs/validate.go) -------------------------------

const PLAYER_RE = /^[.*]?[A-Za-z0-9_]{1,16}$/
const DURATION_RE = /^([1-9][0-9]{0,8})(ms|s|m|h|d|mo|y)$/
const SERVER_RE = /^[A-Za-z0-9_.-]{1,64}$/
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export const DURATION_PRESETS = ['10m', '1h', '1d', '7d', '30d', 'permanent']

export function isValidPlayer(name) {
  return typeof name === 'string' && PLAYER_RE.test(name)
}

// empty and "permanent" both mean permanent
export function isValidDuration(d) {
  if (d === undefined || d === null) return true
  const s = String(d).trim().toLowerCase()
  return s === '' || s === 'permanent' || DURATION_RE.test(s)
}

export function isValidIPv4(ip) {
  if (typeof ip !== 'string') return false
  const parts = ip.split('.')
  return parts.length === 4 && parts.every(p => /^(0|[1-9][0-9]{0,2})$/.test(p) && Number(p) <= 255)
}

export function isUUID(s) {
  return typeof s === 'string' && UUID_RE.test(s)
}

// control characters are rejected by the backend, 255 chars max
export function isValidText(s, required = false) {
  const v = s === undefined || s === null ? '' : String(s)
  if (required && v.trim() === '') return false
  // eslint-disable-next-line no-control-regex
  return v.length <= 255 && !/[\u0000-\u001f\u007f]/.test(v)
}

// Builds the POST /actions body for an action form and validates it.
// Returns { payload } or { error: <field> }.
export const ACTION_FIELDS = {
  ban: ['player', 'duration', 'reason'],
  mute: ['player', 'duration', 'reason'],
  kick: ['player', 'reason'],
  warn: ['player', 'reasonKey'],
  unban: ['player'],
  unmute: ['player'],
  clearPunishments: ['player'],
  whitelistAdd: ['player'],
  whitelistRemove: ['player'],
  send: ['player', 'server'],
  proxyTransfer: ['player', 'server'],
  broadcast: ['reason'],
  reportStatus: ['reportId', 'status', 'reason'],
  antiAbuseWhitelist: ['target', 'enabled'],
  antiAbuseBlacklist: ['target', 'enabled'],
  screenClean: ['target'],
  screenForce: ['player'],
  antiAbuseMode: ['mode'],
  whitelist: ['enabled'],
  maintenance: ['enabled'],
  featherDebug: ['enabled'],
  serverGuardReload: [],
  reloadProxy: []
}

export const REPORT_STATUSES = ['OPEN', 'IN_PROGRESS', 'RESOLVED', 'REJECTED']
export const DEFENSE_MODES = ['normal', 'elevated', 'attack']
export const PUNISHMENT_TYPES = ['ban', 'mute', 'kick', 'warn']

export function buildAction(action, form = {}) {
  const fields = ACTION_FIELDS[action]
  if (!fields) return { error: 'action' }
  const payload = { action }
  const trim = v => (v === undefined || v === null ? '' : String(v).trim())
  const allowAll = action === 'send' || action === 'proxyTransfer'
  for (const field of fields) {
    const v = trim(form[field])
    switch (field) {
      case 'player':
        if (!(allowAll && v === '*') && !isValidPlayer(v)) return { error: 'player' }
        payload.player = v
        break
      case 'duration': {
        if (!isValidDuration(v)) return { error: 'duration' }
        const d = v.toLowerCase()
        if (d && d !== 'permanent') payload.duration = d
        break
      }
      case 'reason': {
        const required = action === 'broadcast'
        if (!isValidText(v, required)) return { error: 'reason' }
        if (v) payload.reason = v
        break
      }
      case 'reasonKey':
        if (!/^[a-z0-9_-]{1,64}$/.test(v)) return { error: 'reasonKey' }
        payload.reasonKey = v
        break
      case 'server':
        if (!SERVER_RE.test(v)) return { error: 'server' }
        payload.server = v
        break
      case 'reportId': {
        const id = Number(v)
        if (!Number.isInteger(id) || id <= 0) return { error: 'reportId' }
        payload.reportId = id
        break
      }
      case 'status':
        if (REPORT_STATUSES.indexOf(v) === -1) return { error: 'status' }
        payload.status = v
        break
      case 'mode':
        if (DEFENSE_MODES.indexOf(v) === -1) return { error: 'mode' }
        payload.mode = v
        break
      case 'enabled':
        payload.enabled = form.enabled === undefined ? true : !!form.enabled
        break
      case 'target':
        if (isValidIPv4(v)) payload.ip = v
        else if (isValidPlayer(v)) payload.player = v
        else return { error: 'target' }
        break
    }
  }
  if (form.proxyServer) payload.proxyServer = form.proxyServer
  return { payload }
}

// --- formatting -------------------------------------------------------------

// 3 723 000 -> "1h 2m"; the two largest units, zero parts after the first dropped
export function formatDuration(ms) {
  const n = Math.max(0, Math.floor((Number(ms) || 0) / 1000))
  if (n < 60) return n === 0 ? '0m' : `${n}s`
  const units = [['d', 86400], ['h', 3600], ['m', 60]]
  const first = units.findIndex(([, size]) => n >= size)
  const [u1, s1] = units[first]
  const v1 = Math.floor(n / s1)
  const next = units[first + 1]
  const v2 = next ? Math.floor((n - v1 * s1) / next[1]) : 0
  return v2 > 0 ? `${v1}${u1} ${v2}${next[0]}` : `${v1}${u1}`
}

// Playtime in hours with one decimal below 10h, e.g. "4.5 h", "128 h"
export function formatHours(ms) {
  const h = (Number(ms) || 0) / 3600000
  if (h === 0) return '0 h'
  if (h < 10) return `${(Math.round(h * 10) / 10).toString()} h`
  return `${Math.round(h).toLocaleString('en')} h`
}

// effective state of a punishment row
// kick/warn -> issued, active -> permanent|active, else expired|revoked
export function punishmentState(p, now = Date.now()) {
  if (!p) return 'expired'
  if (p.type === 'kick' || p.type === 'warn') return 'issued'
  if (p.active) return p.permanent ? 'permanent' : 'active'
  // still flagged active in the table but past its end: the plugin expires lazily
  if (p.storedActive && p.endTime && p.endTime <= now) return 'expired'
  // ended at (or after) its planned end -> ran out; earlier -> lifted by staff
  if (!p.permanent && p.durationMs > 0 && p.startTime && p.endTime && p.endTime + 1000 >= p.startTime + p.durationMs) return 'expired'
  return 'revoked'
}

export const STATE_TONES = {
  permanent: 'error',
  active: 'warning',
  issued: '',
  expired: '',
  revoked: ''
}

export const REPORT_TONES = {
  OPEN: 'warning',
  IN_PROGRESS: 'info',
  RESOLVED: 'success',
  REJECTED: ''
}

export function remaining(p, now = Date.now()) {
  if (!p || !p.active) return 0
  if (p.permanent || !p.endTime) return Infinity
  return Math.max(0, p.endTime - now)
}

// "Alice" from player-ish objects of the different list shapes
export function playerLabel(row) {
  if (!row) return ''
  return row.name || row.playerName || row.reportedName || row.username || row.uuid || row.playerUuid || ''
}

// --- logs -------------------------------------------------------------------

export const LOG_LEVELS = ['TRACE', 'DEBUG', 'INFO', 'WARN', 'ERROR']

export function levelRank(level) {
  const l = String(level || '').toUpperCase()
  const i = LOG_LEVELS.indexOf(l === 'WARNING' ? 'WARN' : l === 'SEVERE' || l === 'FATAL' ? 'ERROR' : l)
  return i === -1 ? 2 : i
}

export function levelTone(level) {
  const r = levelRank(level)
  if (r >= 4) return 'error'
  if (r === 3) return 'warning'
  if (r <= 1) return 'subtle'
  return ''
}

// appends new entries, keeps the last `max`
export function mergeLogEntries(prev, next, max = 2000) {
  const all = (prev || []).concat(next || [])
  return all.length > max ? all.slice(all.length - max) : all
}

export function filterLogEntries(entries, { level = '', search = '' } = {}) {
  const min = level ? levelRank(level) : -1
  const q = String(search || '').trim().toLowerCase()
  return (entries || []).filter(e => {
    if (min >= 0 && levelRank(e.level) < min) return false
    if (q && String(e.message || '').toLowerCase().indexOf(q) === -1 && String(e.logger || '').toLowerCase().indexOf(q) === -1) return false
    return true
  })
}

// eslint-disable-next-line no-control-regex
const ANSI_RE = /\u001b\[[0-9;?]*[ -/]*[@-~]/g
export function stripAnsi(s) {
  return String(s === undefined || s === null ? '' : s).replace(ANSI_RE, '')
}

// --- chat filter words ------------------------------------------------------

export const MAX_BADWORDS = 10000

// text (one word per line or comma separated) or array -> trimmed, unique
// (case-insensitive, first spelling wins) list
export function normalizeWords(input) {
  const list = Array.isArray(input) ? input : String(input || '').split(/[\n,]/)
  const seen = new Set()
  const out = []
  for (const raw of list) {
    const w = String(raw || '').trim()
    if (!w) continue
    const key = w.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    out.push(w)
  }
  return out
}

export function diffWords(before, after) {
  const b = new Set((before || []).map(w => w.toLowerCase()))
  const a = new Set((after || []).map(w => w.toLowerCase()))
  return {
    added: (after || []).filter(w => !b.has(w.toLowerCase())),
    removed: (before || []).filter(w => !a.has(w.toLowerCase()))
  }
}

// --- metrics ----------------------------------------------------------------

// The overview's figures, in display order, from GET /metrics
export function metricRows(m) {
  if (!m) return []
  const reports = m.reports || {}
  return [
    { key: 'players', value: m.players },
    { key: 'uniqueLogins24h', value: m.uniqueLogins24h },
    { key: 'newPlayers7d', value: m.newPlayers7d },
    { key: 'openReports', value: (reports.OPEN || 0) + (reports.IN_PROGRESS || 0) },
    { key: 'activeBans', value: m.activeBans },
    { key: 'activeMutes', value: m.activeMutes }
  ].map(r => ({ ...r, value: Number.isFinite(r.value) ? r.value : null }))
}

// Server guard (servers.yml parsed) -> rows for the rules table
export function serverGuardRules(parsed) {
  const p = parsed || {}
  const servers = p.servers && typeof p.servers === 'object' ? p.servers : {}
  return {
    defaultAction: String(p['default-action'] || 'ALLOW').toUpperCase(),
    alwaysAllowed: Array.isArray(p['always-allowed']) ? p['always-allowed'].map(String) : [],
    rules: Object.keys(servers).sort().map(name => ({ server: name, permission: String(servers[name] === null || servers[name] === undefined ? '' : servers[name]) }))
  }
}

// --- config files -----------------------------------------------------------

export const MAX_CONFIG_BYTES = 1024 * 1024

// Quick checks before a YAML file is sent; the backend parses it and checks
// the plugin's known keys. Returns [{ line, kind }] (line is 1-based).
export function lintYaml(text) {
  const problems = []
  const s = String(text === undefined || text === null ? '' : text)
  if (new Blob([s]).size > MAX_CONFIG_BYTES) problems.push({ line: 0, kind: 'tooLarge' })
  if (s.trim() === '') problems.push({ line: 0, kind: 'empty' })
  s.split('\n').forEach((line, i) => {
    // YAML forbids tabs in indentation
    if (/^ *\t/.test(line)) problems.push({ line: i + 1, kind: 'tab' })
  })
  return problems
}

// "line 12: ..." / "yaml: line 12: ..." in a backend message -> 12
export function errorLine(msg) {
  const m = /line (\d+)/i.exec(String(msg || ''))
  return m ? Number(m[1]) : 0
}

// secrets come back as ******** and are kept when sent back unchanged
export const REDACTED = '********'

// splits text around case-insensitive matches of q: [{ text, hit }]
export function highlightParts(text, q) {
  const m = String(text === undefined || text === null ? '' : text)
  const query = String(q || '')
  if (!query) return [{ text: m, hit: false }]
  const out = []
  const lower = m.toLowerCase()
  const ql = query.toLowerCase()
  let i = 0
  while (i < m.length) {
    const j = lower.indexOf(ql, i)
    if (j === -1) {
      out.push({ text: m.slice(i), hit: false })
      break
    }
    if (j > i) out.push({ text: m.slice(i, j), hit: false })
    out.push({ text: m.slice(j, j + query.length), hit: true })
    i = j + query.length
  }
  return out
}

// --- integration settings ---------------------------------------------------

// Partial PUT /settings body: only fields that differ from the saved settings.
// The password is write-only: sent when typed, clearPassword when asked to forget.
export function settingsChanges(saved, form, password = '', clearPassword = false) {
  const out = {}
  const s = saved || {}
  ;['enabled', 'readOnly', 'pluginDir', 'logFile'].forEach(k => {
    if (form[k] !== undefined && form[k] !== (s[k] === undefined ? (typeof form[k] === 'boolean' ? false : '') : s[k])) out[k] = form[k]
  })
  if (JSON.stringify(form.proxyServers || []) !== JSON.stringify(s.proxyServers || [])) out.proxyServers = (form.proxyServers || []).slice()
  const db = {}
  const fdb = form.database || {}
  const sdb = s.database || {}
  ;['host', 'name', 'user', 'tls'].forEach(k => {
    if ((fdb[k] || '') !== (sdb[k] || '')) db[k] = fdb[k] || ''
  })
  if (Number(fdb.port || 3306) !== Number(sdb.port || 3306)) db.port = Number(fdb.port)
  if (password) db.password = password
  if (clearPassword && !password) db.clearPassword = true
  if (Object.keys(db).length) out.database = db
  return out
}
