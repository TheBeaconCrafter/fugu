// Personal preferences of the signed in user (sidebar style, display name,
// time zone, date format, console and notification settings, avatar).
//
// Storage: every preference is one key in the upstream per-user key/value
// store (`GET /api/userSettings`, `PUT /api/userSettings/:key`, values are
// strings of at most 4000 characters), so no new endpoint or table is
// needed. A copy is kept in localStorage, which is what the panel uses when
// the key is absent on the backend (never saved, an older panel, or the
// request failed).
//
// Pure functions only, see preferences.test.js. The reactive store that
// talks to the API lives in plugins/preferences.js.

import { normalizeSidebarMode, DEFAULT_SIDEBAR_MODE } from './contextNav'

export const PREF_KEYS = {
  sidebarMode: 'fugu.sidebarMode',
  displayName: 'fugu.displayName',
  locale: 'fugu.locale',
  timezone: 'fugu.timezone',
  dateFormat: 'fugu.dateFormat',
  timeFormat: 'fugu.timeFormat',
  console: 'fugu.console',
  notifications: 'fugu.notifications',
  avatar: 'fugu.avatar',
  avatarSource: 'fugu.avatarSource'
}

export const LOCAL_PREFIX = 'fugu.pref.'

// Preferences that are also kept in localStorage. Personal data (display
// name, picture) and notifications stay on the backend only, so the next
// person using the same browser doesn't see them.
export const LOCAL_PREFS = ['sidebarMode', 'locale', 'timezone', 'dateFormat', 'timeFormat', 'console']

// the backend stores values in a VARCHAR(4000)
export const MAX_VALUE_LENGTH = 4000
export const MAX_DISPLAY_NAME = 64

export const DATE_FORMATS = ['auto', 'iso', 'dmy', 'mdy']
export const TIME_FORMATS = ['auto', '24h', '12h']
export const AVATAR_SOURCES = ['auto', 'initials', 'upload']
export const CONSOLE_FONT_SIZES = ['sm', 'md', 'lg']
export const CONSOLE_SCROLLBACK = [1000, 2000, 5000, 10000]

export const DEFAULT_CONSOLE = { fontSize: 'md', wrap: true, scrollback: 2000 }
export const DEFAULT_NOTIFICATIONS = { serverStopped: false, installFinished: false }

export const DEFAULTS = {
  sidebarMode: DEFAULT_SIDEBAR_MODE,
  displayName: '',
  locale: '',
  timezone: '',
  dateFormat: 'auto',
  timeFormat: 'auto',
  console: DEFAULT_CONSOLE,
  notifications: DEFAULT_NOTIFICATIONS,
  avatar: '',
  avatarSource: 'auto'
}

function oneOf(list, value, fallback) {
  return list.indexOf(value) !== -1 ? value : fallback
}

function parseJson(value) {
  if (value && typeof value === 'object') return value
  if (typeof value !== 'string' || value === '') return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

// trims and drops control characters, at most MAX_DISPLAY_NAME characters
export function normalizeDisplayName(value) {
  if (typeof value !== 'string') return ''
  // eslint-disable-next-line no-control-regex
  const clean = value.replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\s+/g, ' ').trim()
  return Array.from(clean).slice(0, MAX_DISPLAY_NAME).join('')
}

export function isValidTimeZone(tz) {
  if (typeof tz !== 'string' || tz === '') return false
  try {
    new Intl.DateTimeFormat('en', { timeZone: tz })
    return true
  } catch {
    return false
  }
}

export function normalizeConsole(value) {
  const v = parseJson(value)
  const scrollback = Number(v.scrollback)
  return {
    fontSize: oneOf(CONSOLE_FONT_SIZES, v.fontSize, DEFAULT_CONSOLE.fontSize),
    wrap: typeof v.wrap === 'boolean' ? v.wrap : DEFAULT_CONSOLE.wrap,
    scrollback: CONSOLE_SCROLLBACK.indexOf(scrollback) !== -1 ? scrollback : DEFAULT_CONSOLE.scrollback
  }
}

export function normalizeNotifications(value) {
  const v = parseJson(value)
  return {
    serverStopped: v.serverStopped === true,
    installFinished: v.installFinished === true
  }
}

// only small inline raster images are accepted as an avatar
export function isValidAvatar(value) {
  return typeof value === 'string' &&
    value.length <= MAX_VALUE_LENGTH &&
    /^data:image\/(webp|jpeg|png);base64,[A-Za-z0-9+/]+=*$/.test(value)
}

// normalizes one preference from its stored string (or undefined)
export function normalizePref(name, value) {
  switch (name) {
    case 'sidebarMode': return normalizeSidebarMode(value)
    case 'displayName': return normalizeDisplayName(value)
    case 'locale': return typeof value === 'string' && /^[a-z]{2,3}_[A-Z]{2}$/.test(value) ? value : ''
    case 'timezone': return isValidTimeZone(value) ? value : ''
    case 'dateFormat': return oneOf(DATE_FORMATS, value, DEFAULTS.dateFormat)
    case 'timeFormat': return oneOf(TIME_FORMATS, value, DEFAULTS.timeFormat)
    case 'console': return normalizeConsole(value)
    case 'notifications': return normalizeNotifications(value)
    case 'avatar': return isValidAvatar(value) ? value : ''
    case 'avatarSource': return oneOf(AVATAR_SOURCES, value, DEFAULTS.avatarSource)
    default: throw new Error(`unknown preference '${name}'`)
  }
}

// the string that goes to the backend / localStorage
export function serializePref(name, value) {
  const v = normalizePref(name, value)
  return typeof v === 'object' ? JSON.stringify(v) : String(v)
}

// Resolves all preferences. `remote` is the userSettings map from the API
// (may be empty), `local` anything with getItem (localStorage). The backend
// wins; localStorage is used when the backend has no value for a key.
export function resolvePrefs(remote, local) {
  const r = remote || {}
  const out = {}
  for (const name of Object.keys(PREF_KEYS)) {
    let raw = r[PREF_KEYS[name]]
    if (raw === undefined && LOCAL_PREFS.indexOf(name) !== -1 && local && typeof local.getItem === 'function') {
      const stored = local.getItem(LOCAL_PREFIX + name)
      if (stored !== null) raw = stored
    }
    out[name] = normalizePref(name, raw)
  }
  return out
}

// Options for Intl.DateTimeFormat from the date and time format settings.
export function dateTimeOptions({ timezone, timeFormat } = {}) {
  const opts = {}
  if (isValidTimeZone(timezone)) opts.timeZone = timezone
  if (timeFormat === '24h') opts.hourCycle = 'h23'
  if (timeFormat === '12h') opts.hourCycle = 'h12'
  return opts
}

function pad(n) {
  return String(n).padStart(2, '0')
}

// Formats a date with the user's settings. 'auto' follows the language,
// 'iso' is 2026-12-15 14:05, 'dmy' 15.12.2026 14:05, 'mdy' 12/15/2026 2:05 PM
// (time part per timeFormat; 'auto' gives 24h for iso/dmy and 12h for mdy).
export function formatDateTimeWith(date, locale = 'en', prefs = {}) {
  const d = date instanceof Date ? date : new Date(date)
  if (!Number.isFinite(d.getTime())) return ''
  const loc = typeof locale === 'string' && locale ? locale.replace('_', '-') : 'en'
  const opts = dateTimeOptions(prefs)
  const format = oneOf(DATE_FORMATS, prefs.dateFormat, 'auto')

  if (format === 'auto') {
    try {
      return new Intl.DateTimeFormat([loc, 'en'], { dateStyle: 'medium', timeStyle: 'short', ...opts }).format(d)
    } catch {
      return d.toISOString()
    }
  }

  const hour12 = prefs.timeFormat === '12h' || (prefs.timeFormat !== '24h' && format === 'mdy')
  const parts = {}
  new Intl.DateTimeFormat('en-US', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: 'numeric', minute: '2-digit',
    hourCycle: hour12 ? 'h12' : 'h23',
    ...(opts.timeZone ? { timeZone: opts.timeZone } : {})
  }).formatToParts(d).forEach(p => { parts[p.type] = p.value })

  const time = hour12
    ? `${Number(parts.hour)}:${parts.minute} ${(parts.dayPeriod || '').toUpperCase()}`
    : `${pad(Number(parts.hour) % 24)}:${parts.minute}`
  switch (format) {
    case 'iso': return `${parts.year}-${parts.month}-${parts.day} ${time}`
    case 'dmy': return `${parts.day}.${parts.month}.${parts.year} ${time}`
    default: return `${parts.month}/${parts.day}/${parts.year} ${time}`
  }
}

// Time zones for the picker; the browser's list when available.
export function timeZoneList() {
  try {
    if (typeof Intl.supportedValuesOf === 'function') return Intl.supportedValuesOf('timeZone')
  } catch {
    // older browsers
  }
  return ['UTC']
}

export function browserTimeZone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

// Which notification (if any) a status change of the open server triggers:
// 'stopped' when it went from online to offline, 'installed' when an install
// ended. `prev` / `next` are 'online' | 'offline' | 'installing' | null.
export function notificationFor(prev, next, notifications) {
  const n = notifications || {}
  if (!prev || !next || prev === next) return null
  if (prev === 'installing' && next !== 'installing') return n.installFinished ? 'installed' : null
  if (prev === 'online' && next === 'offline') return n.serverStopped ? 'stopped' : null
  return null
}
