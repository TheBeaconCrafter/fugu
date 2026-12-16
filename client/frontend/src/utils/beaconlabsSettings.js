// Fugu: form helpers for the BeaconLabs integration settings on the settings
// page (GET/PUT /api/beaconlabs/settings, docs/features/beaconlabs.md).

export const BL_TLS_MODES = ['false', 'true', 'skip-verify', 'preferred']
export const BL_MAX_PROXIES = 32

const DB_FIELDS = ['host', 'port', 'name', 'user', 'tls']

export function blForm(settings) {
  const s = settings || {}
  const db = s.database || {}
  return {
    enabled: s.enabled === true,
    readOnly: s.readOnly !== false,
    proxyServers: Array.isArray(s.proxyServers) ? [...s.proxyServers] : [],
    pluginDir: s.pluginDir || 'plugins/BeaconLabsVelocity',
    logFile: s.logFile || 'logs/latest.log',
    host: db.host || '',
    port: Number.isFinite(db.port) && db.port > 0 ? db.port : 3306,
    name: db.name || '',
    user: db.user || '',
    tls: BL_TLS_MODES.includes(db.tls) ? db.tls : 'false',
    passwordSet: db.passwordSet === true
  }
}

function isRelativeInside(p) {
  const v = String(p || '').trim()
  if (v === '' || v.startsWith('/') || v.startsWith('\\') || /^[A-Za-z]:/.test(v)) return false
  return !v.split(/[\\/]+/).some(seg => seg === '..')
}

// Mirrors beaconlabs.dbTLSRank: only 'true' verifies the server.
function tlsRank(mode) {
  if (mode === 'true') return 2
  if (mode === 'preferred' || mode === 'skip-verify') return 1
  return 0
}

// The panel refuses to point a stored password at another database (host, port) or to lower
// TLS unless the password is entered again or removed (beaconlabs.ApplyUpdate).
export function blNeedsPassword(initial, form, passwordEdit = null) {
  if (!initial || !initial.passwordSet || !String(initial.host || '').trim()) return false
  if (passwordEdit && (passwordEdit.mode === 'clear' || (passwordEdit.mode === 'set' && passwordEdit.value !== ''))) return false
  const host = String(form.host || '').trim().toLowerCase()
  return host !== String(initial.host || '').trim().toLowerCase() ||
    Number(form.port) !== Number(initial.port) ||
    tlsRank(form.tls) < tlsRank(initial.tls)
}

export function validateBlForm(form, initial = null, passwordEdit = null) {
  const errors = {}
  if (blNeedsPassword(initial, form, passwordEdit)) errors.password = 'PasswordAgain'
  const port = Number(form.port)
  if (form.port === '' || !Number.isInteger(port) || port < 1 || port > 65535) errors.port = 'Port'
  if (!isRelativeInside(form.pluginDir)) errors.pluginDir = 'RelativePath'
  if (!isRelativeInside(form.logFile)) errors.logFile = 'RelativePath'
  if (form.proxyServers.length > BL_MAX_PROXIES) errors.proxyServers = 'TooMany'
  if (!BL_TLS_MODES.includes(form.tls)) errors.tls = 'Option'
  if (form.enabled && form.proxyServers.length === 0) errors.proxyServers = 'ProxyRequired'
  return errors
}

function sameList(a, b) {
  return a.length === b.length && a.every((e, i) => e === b[i])
}

// Partial update (SettingsUpdate) with only the changed fields. passwordEdit
// is the SecretField state for database.password.
export function blPayload(initial, form, passwordEdit = null) {
  const out = {}
  for (const k of ['enabled', 'readOnly', 'pluginDir', 'logFile']) {
    const v = typeof form[k] === 'string' ? form[k].trim() : form[k]
    if (v !== initial[k]) out[k] = v
  }
  if (!sameList(initial.proxyServers, form.proxyServers)) out.proxyServers = [...form.proxyServers]
  const db = {}
  for (const k of DB_FIELDS) {
    let v = form[k]
    if (k === 'port') v = Number(v)
    else if (typeof v === 'string') v = v.trim()
    if (v !== initial[k]) db[k] = v
  }
  if (passwordEdit && passwordEdit.mode === 'set' && passwordEdit.value !== '') db.password = passwordEdit.value
  if (passwordEdit && passwordEdit.mode === 'clear') db.clearPassword = true
  if (Object.keys(db).length > 0) out.database = db
  return out
}

export function blChangeCount(initial, form, passwordEdit = null) {
  const p = blPayload(initial, form, passwordEdit)
  const db = p.database ? Object.keys(p.database).length : 0
  return Object.keys(p).filter(k => k !== 'database').length + db
}

// { found, total, missing } from a test result's tables map.
export function tableSummary(tables) {
  const entries = Object.entries(tables || {})
  const missing = entries.filter(([, ok]) => !ok).map(([name]) => name).sort()
  return { found: entries.length - missing.length, total: entries.length, missing }
}

// Applies an import result ({ found }) to the form; returns the new form.
export function applyImport(form, found) {
  if (!found) return form
  return {
    ...form,
    host: found.host || form.host,
    port: Number.isFinite(found.port) && found.port > 0 ? found.port : form.port,
    name: found.database || form.name,
    user: found.username || form.user
  }
}

// Servers for the proxy picker: selected ones first, then likely proxies
// (Velocity, BungeeCord, Waterfall in the type or name), then by name.
// Configured identifiers the list does not contain are kept as missing.
export function proxyCandidates(servers = [], selected = []) {
  const looksLikeProxy = s => /velocity|bungee|waterfall|proxy/i.test(`${s.type || ''} ${s.name || ''}`)
  const list = servers.map(s => ({ id: s.id, name: s.name || s.id, type: s.type || '', node: (s.node && (s.node.nickname || s.node.name)) || '', missing: false }))
  for (const id of selected) {
    if (!list.some(s => s.id === id)) list.push({ id, name: id, type: '', node: '', missing: true })
  }
  const rank = s => (selected.includes(s.id) ? 0 : looksLikeProxy(s) ? 1 : 2)
  return list.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name))
}
