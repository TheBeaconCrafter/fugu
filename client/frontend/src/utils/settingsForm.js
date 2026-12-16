// Fugu: pure helpers behind the admin settings page (views/Settings.vue).
//
// The page is driven by the settings metadata endpoint (`GET /api/settings`,
// see docs/features/profile-settings.md). Panels that do not serve it yet
// (upstream PufferPanel, older Fugu builds) get FALLBACK_SETTINGS, the keys
// the upstream settings page always edited, read one by one.

// Tabs in display order. A tab is shown when it has settings or a panel of
// its own (integrations). The audit log and backup targets have their own
// pages (/audit, /backups), so their few settings live in Security and Servers.
export const TABS = ['general', 'security', 'email', 'servers', 'integrations', 'appearance']

// Backend groups without a tab of their own, and the tab that shows them.
export const GROUP_TABS = {
  audit: 'security',
  backups: 'servers',
  network: 'integrations'
}

// Where a setting is shown when it differs from its backend group.
// The theme lives in the backend's "general" group but reads better next to
// the other appearance options.
export const TAB_OVERRIDES = {
  'panel.settings.defaultTheme': 'appearance',
  'panel.settings.themeSettings': 'appearance',
  'panel.audit.retentionDays': 'security'
}

// Keys whose tab is known even when the backend schema predates groups for
// them (e.g. the audit and lockout keys of the users feature).
const KEY_PREFIX_TABS = [
  ['panel.audit.', 'security'],
  ['panel.security.', 'security'],
  ['panel.email.', 'email'],
  ['panel.servers.', 'servers'],
  ['panel.backups.', 'servers'],
  ['panel.appearance.', 'appearance'],
  ['panel.integrations.', 'integrations']
]

// Settings rendered by a dedicated control instead of the generic field.
export const CUSTOM_KEYS = new Set([
  'panel.settings.defaultTheme',
  'panel.settings.themeSettings'
])

export const EMAIL_PROVIDER_KEY = 'panel.email.provider'

// Fields each email provider uses, in form order (upstream Settings.vue).
export const EMAIL_PROVIDER_FIELDS = {
  none: [],
  smtp: ['from', 'host', 'username', 'password'],
  mailgun: ['domain', 'from', 'key'],
  mailjet: ['domain', 'from', 'key'],
  debug: []
}

export const EMAIL_PROVIDERS = ['none', 'smtp', 'mailgun', 'mailjet']

const SECRET_KEYS = new Set(['panel.email.password', 'panel.email.key'])

export const FALLBACK_SETTINGS = [
  { key: 'panel.settings.companyName', group: 'general', type: 'string' },
  { key: 'panel.settings.masterUrl', group: 'general', type: 'string' },
  { key: 'panel.registrationEnabled', group: 'general', type: 'bool' },
  { key: 'panel.settings.defaultTheme', group: 'general', type: 'string' },
  { key: 'panel.settings.themeSettings', group: 'general', type: 'string' },
  { key: 'panel.email.provider', group: 'email', type: 'string', options: EMAIL_PROVIDERS },
  { key: 'panel.email.from', group: 'email', type: 'string' },
  { key: 'panel.email.domain', group: 'email', type: 'string' },
  { key: 'panel.email.host', group: 'email', type: 'string' },
  { key: 'panel.email.username', group: 'email', type: 'string' },
  { key: 'panel.email.password', group: 'email', type: 'string', secret: true },
  { key: 'panel.email.key', group: 'email', type: 'string', secret: true },
  // users feature (Fugu); left out when the panel does not know them
  { key: 'panel.security.lockoutAttempts', group: 'security', type: 'int', min: 0, optional: true },
  { key: 'panel.security.lockoutMinutes', group: 'security', type: 'int', min: 1, optional: true },
  { key: 'panel.audit.retentionDays', group: 'audit', type: 'int', min: 0, optional: true }
]

export function tabForSetting(setting) {
  if (TAB_OVERRIDES[setting.key]) return TAB_OVERRIDES[setting.key]
  if (setting.group && TABS.includes(setting.group)) return setting.group
  if (setting.group && GROUP_TABS[setting.group]) return GROUP_TABS[setting.group]
  for (const [prefix, tab] of KEY_PREFIX_TABS) {
    if (setting.key.startsWith(prefix)) return tab
  }
  return 'general'
}

// i18n id of a setting: the key without "panel.", dots replaced, so it can
// be used as a vue-i18n path segment ("security_passwordMinLength").
export function settingId(key) {
  return String(key).replace(/^panel\./, '').replace(/\./g, '_')
}

// Readable fallback label from the last key segment: "passwordMinLength"
// becomes "Password min length".
export function humanizeKey(key) {
  const last = String(key).split('.').pop() || ''
  const words = last.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/[_-]+/g, ' ').trim().toLowerCase()
  return words.charAt(0).toUpperCase() + words.slice(1)
}

function normalizeSetting(raw) {
  if (!raw || typeof raw.key !== 'string' || raw.key === '') return null
  const type = ['string', 'bool', 'int', 'stringArray'].includes(raw.type) ? raw.type : 'string'
  const secret = raw.secret === true || SECRET_KEYS.has(raw.key)
  const s = {
    key: raw.key,
    id: settingId(raw.key),
    group: raw.group || '',
    type,
    description: raw.description || '',
    secret,
    hasValue: secret ? raw.hasValue === true : true,
    value: secret ? null : raw.value,
    default: secret ? null : raw.default
  }
  if (Array.isArray(raw.options) && raw.options.length > 0) s.options = raw.options.map(String)
  if (typeof raw.min === 'number') s.min = raw.min
  if (typeof raw.max === 'number') s.max = raw.max
  s.tab = tabForSetting(s)
  return s
}

// Turns a `GET /api/settings` response into the shape the page uses, or
// returns null when the response is not a settings schema (old backend).
export function normalizeSchema(raw) {
  if (!raw || typeof raw !== 'object' || !Array.isArray(raw.settings)) return null
  const settings = raw.settings.map(normalizeSetting).filter(Boolean)
  const groups = Array.isArray(raw.groups)
    ? raw.groups.filter(g => g && typeof g.key === 'string').map(g => ({ key: g.key, description: g.description || '' }))
    : []
  return { groups, settings, fallback: false }
}

// Schema for a backend without the metadata endpoint. `values` maps keys to
// what `GET /api/settings/{key}` returned.
export function fallbackSchema(values = {}) {
  const settings = FALLBACK_SETTINGS.filter(def => !def.optional || (values[def.key] !== undefined && values[def.key] !== null && values[def.key] !== '')).map(def => {
    const v = values[def.key]
    return normalizeSetting({
      ...def,
      value: def.secret ? null : v,
      hasValue: def.secret ? (v !== undefined && v !== null && v !== '') : true
    })
  })
  return { groups: [], settings, fallback: true }
}

export function settingsForTab(schema, tab) {
  if (!schema) return []
  return schema.settings.filter(s => s.tab === tab)
}

export function groupDescription(schema, tab) {
  if (!schema) return ''
  const g = schema.groups.find(e => e.key === tab)
  return g ? g.description : ''
}

// Brings a stored value into the type of its control.
export function coerce(setting, value) {
  switch (setting.type) {
    case 'bool':
      return value === true || value === 'true' || value === 1 || value === '1'
    case 'int': {
      if (value === null || value === undefined || value === '') return setting.default ?? 0
      const n = Number(value)
      return Number.isFinite(n) ? n : (setting.default ?? 0)
    }
    case 'stringArray':
      if (Array.isArray(value)) return value.map(String)
      if (typeof value === 'string' && value !== '') {
        try {
          const parsed = JSON.parse(value)
          if (Array.isArray(parsed)) return parsed.map(String)
        } catch {
          return value.split(',').map(e => e.trim()).filter(Boolean)
        }
      }
      return []
    default:
      // upstream stores "" for "no provider"; the form shows that as None
      if (setting.key === EMAIL_PROVIDER_KEY && (value === null || value === undefined || value === '')) return 'none'
      if (value === null || value === undefined) return setting.default ?? ''
      return String(value)
  }
}

// Draft values of every non-secret setting. Secrets are not part of the
// draft: their edits live in a separate map (see secretPayload).
export function initialValues(schema) {
  const values = {}
  if (!schema) return values
  for (const s of schema.settings) {
    if (s.secret) continue
    values[s.key] = coerce(s, s.value)
  }
  return values
}

const URL_KEYS = new Set(['panel.settings.masterUrl'])
const EMAIL_KEYS = new Set(['panel.email.from'])

// Returns an error id (an i18n key below settings.errors) or null.
export function validateSetting(setting, value, values = {}) {
  if (setting.secret) return null
  if (setting.type === 'int') {
    if (value === '' || value === null || value === undefined) return 'Required'
    const n = Number(value)
    if (!Number.isInteger(n)) return 'WholeNumber'
    if (typeof setting.min === 'number' && n < setting.min) return 'Min'
    if (typeof setting.max === 'number' && n > setting.max) return 'Max'
    return null
  }
  if (setting.type === 'string') {
    const v = value === null || value === undefined ? '' : String(value)
    if (setting.options && v !== '' && !setting.options.includes(v)) return 'Option'
    if (URL_KEYS.has(setting.key)) {
      if (v.trim() === '') return 'Required'
      if (!isHttpUrl(v)) return 'Url'
    }
    if (setting.key === 'panel.settings.companyName' && v.trim() === '') return 'Required'
    if (EMAIL_KEYS.has(setting.key) && v.trim() !== '' && !isEmailish(v)) return 'Email'
    if (setting.key === 'panel.settings.themeSettings' && v.trim() !== '') {
      try { JSON.parse(v) } catch { return 'Json' }
    }
    if (setting.key.startsWith('panel.email.') && setting.key !== EMAIL_PROVIDER_KEY) {
      const provider = values[EMAIL_PROVIDER_KEY]
      const field = setting.key.substring('panel.email.'.length)
      if ((EMAIL_PROVIDER_FIELDS[provider] || []).includes(field) && field !== 'username' && v.trim() === '') return 'Required'
    }
  }
  if (setting.type === 'stringArray') {
    if (!Array.isArray(value)) return 'List'
    if (value.some(e => String(e).trim() === '')) return 'EmptyEntry'
  }
  return null
}

export function isHttpUrl(v) {
  try {
    const u = new URL(String(v).trim())
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.host !== ''
  } catch {
    return false
  }
}

// "Name <a@b.c>" or "a@b.c": enough to catch typos, the provider decides.
export function isEmailish(v) {
  const s = String(v).trim()
  const m = s.match(/<([^>]+)>\s*$/)
  const addr = m ? m[1] : s
  return /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(addr)
}

// Whether a setting is shown at all given the current draft (email fields
// depend on the chosen provider).
export function isSettingVisible(setting, values) {
  if (setting.key.startsWith('panel.email.') && setting.key !== EMAIL_PROVIDER_KEY) {
    const field = setting.key.substring('panel.email.'.length)
    const provider = values[EMAIL_PROVIDER_KEY]
    const known = Object.values(EMAIL_PROVIDER_FIELDS).some(f => f.includes(field))
    if (!known) return true
    return (EMAIL_PROVIDER_FIELDS[provider] || []).includes(field)
  }
  return true
}

// Errors of every visible setting, keyed by setting key.
export function validateAll(schema, values) {
  const errors = {}
  if (!schema) return errors
  for (const s of schema.settings) {
    if (s.secret || !isSettingVisible(s, values)) continue
    const err = validateSetting(s, values[s.key], values)
    if (err) errors[s.key] = err
  }
  return errors
}

function sameValue(a, b) {
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false
    return a.every((e, i) => e === b[i])
  }
  return a === b
}

// Keys whose draft differs from the loaded value.
export function changedKeys(initial, draft) {
  return Object.keys(draft).filter(k => !sameValue(initial[k], draft[k]))
}

// Secret edits: { key: { mode: 'set', value } | { mode: 'clear' } }.
// Untouched secrets are left out of the payload so the backend keeps them.
export function secretPayload(secretEdits = {}) {
  const out = {}
  for (const [key, edit] of Object.entries(secretEdits)) {
    if (!edit) continue
    if (edit.mode === 'clear') out[key] = ''
    else if (edit.mode === 'set' && typeof edit.value === 'string' && edit.value !== '') out[key] = edit.value
  }
  return out
}

// Body for `POST /api/settings`: changed values (ints as numbers, arrays as
// arrays) plus the secrets that were edited.
export function buildPayload(schema, initial, draft, secretEdits = {}) {
  const payload = {}
  const byKey = new Map((schema ? schema.settings : []).map(s => [s.key, s]))
  for (const key of changedKeys(initial, draft)) {
    const s = byKey.get(key)
    if (!s) continue
    payload[key] = s.type === 'int' ? Number(draft[key]) : draft[key]
  }
  return { ...payload, ...secretPayload(secretEdits) }
}

export function countChanges(initial, draft, secretEdits = {}) {
  return changedKeys(initial, draft).length + Object.keys(secretPayload(secretEdits)).length
}

// Maps a 400 ErrSettingInvalid response to { key: reason } for inline errors.
export function errorFromResponse(err) {
  const meta = err && err.response && err.response.error && err.response.error.metadata
  if (meta && typeof meta.setting === 'string') return { [meta.setting]: meta.reason || 'Invalid' }
  return {}
}

// Sections of each tab, in order. Settings of a tab that no section names
// (keys added by newer backends) are collected in a trailing "other"
// section, so nothing the backend offers is hidden.
export const TAB_SECTIONS = {
  general: [
    { id: 'panel', keys: ['panel.settings.companyName', 'panel.settings.masterUrl', 'panel.settings.defaultLocale'] },
    { id: 'registration', keys: ['panel.registrationEnabled'] }
  ],
  security: [
    { id: 'passwords', keys: ['panel.security.passwordMinLength', 'panel.security.passwordComplexity'] },
    { id: 'sessions', keys: ['panel.security.sessionLifetime', 'panel.security.enforceAdminTwoFactor'] },
    { id: 'logins', keys: ['panel.security.loginRateLimit', 'panel.security.lockoutAttempts', 'panel.security.lockoutMinutes'] },
    { id: 'audit', keys: ['panel.audit.retentionDays'] }
  ],
  email: [
    { id: 'provider', keys: ['panel.email.provider', 'panel.email.from', 'panel.email.domain', 'panel.email.host', 'panel.email.username', 'panel.email.password', 'panel.email.key'] }
  ],
  servers: [
    { id: 'creation', keys: ['panel.servers.allowedTypes'] },
    { id: 'backups', keys: ['panel.backups.maxPerServer'] }
  ],
  integrations: [
    { id: 'network', keys: ['panel.network.enable', 'panel.network.portRange', 'panel.network.artifactCacheMB', 'panel.network.jobConcurrency', 'panel.network.pluginAutoUpdateHours'] }
  ],
  appearance: [
    { id: 'theme', keys: ['panel.settings.defaultTheme', 'panel.settings.themeSettings'] },
    { id: 'profiles', keys: ['panel.appearance.allowUserAvatars'] }
  ]
}

// [{ id, settings: [...] }] for one tab; sections without any setting the
// backend knows are left out.
export function layoutTab(schema, tab) {
  const settings = settingsForTab(schema, tab)
  const byKey = new Map(settings.map(s => [s.key, s]))
  const used = new Set()
  const sections = []
  for (const section of TAB_SECTIONS[tab] || []) {
    const list = section.keys.filter(k => byKey.has(k)).map(k => byKey.get(k))
    list.forEach(s => used.add(s.key))
    if (list.length > 0) sections.push({ id: section.id, settings: list })
  }
  const rest = settings.filter(s => !used.has(s.key))
  if (rest.length > 0) sections.push({ id: 'other', settings: rest })
  return sections
}

// "8 to 72", "at least 0", "at most 10" or '' for the hint of an int field.
export function rangeText(setting, t = (k, p) => `${k} ${JSON.stringify(p || {})}`) {
  const hasMin = typeof setting.min === 'number'
  const hasMax = typeof setting.max === 'number'
  if (hasMin && hasMax) return t('settings.range.Between', { min: setting.min, max: setting.max })
  if (hasMin) return t('settings.range.AtLeast', { min: setting.min })
  if (hasMax) return t('settings.range.AtMost', { max: setting.max })
  return ''
}

// "0 turns it off" + "Between 0 and 10." -> "0 turns it off. Between 0 and 10."
export function joinSentences(...parts) {
  const list = parts.map(p => String(p || '').trim()).filter(Boolean)
  return list.map((p, i) => (i < list.length - 1 && !/[.!?:]$/.test(p) ? p + '.' : p)).join(' ')
}
