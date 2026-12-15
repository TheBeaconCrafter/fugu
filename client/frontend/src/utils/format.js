// Small, locale aware formatters shared by the server, file and stats views.

import { formatDateTimeWith } from './preferences'

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

const formatters = new Map()
function numberFormat(locale, digits) {
  const key = `${locale}|${digits}`
  if (!formatters.has(key)) {
    let f
    try {
      f = new Intl.NumberFormat([normalizeLocale(locale), 'en'], { maximumFractionDigits: digits })
    } catch {
      f = new Intl.NumberFormat('en', { maximumFractionDigits: digits })
    }
    formatters.set(key, f)
  }
  return formatters.get(key)
}

// vue-i18n uses en_US style ids, Intl wants en-US
export function normalizeLocale(locale) {
  if (typeof locale !== 'string' || locale === '') return 'en'
  return locale.replace('_', '-')
}

// formats a byte count with binary (IEC) units, e.g. 1536 -> "1.5 KiB"
export function formatBytes(value, locale = 'en', digits = 2) {
  let n = Number(value)
  if (!Number.isFinite(n) || n <= 0) return numberFormat(locale, digits).format(0) + ' B'
  let unit = 0
  while (n >= 1024 && unit < UNITS.length - 1) {
    n = n / 1024
    unit++
  }
  return numberFormat(locale, digits).format(n) + ' ' + UNITS[unit]
}

// formats a percentage value (already in percent, e.g. 12.345 -> "12.3 %")
export function formatPercent(value, locale = 'en', digits = 1) {
  const n = Number(value)
  return numberFormat(locale, digits).format(Number.isFinite(n) ? n : 0) + ' %'
}

export function clamp(value, min, max) {
  const n = Number(value)
  if (!Number.isFinite(n)) return min
  return Math.min(max, Math.max(min, n))
}

// address users connect to: the server ip unless it binds to all interfaces,
// then the node's public host; port appended when set
export function serverAddress(server) {
  if (!server) return ''
  let host = (server.node && server.node.publicHost) || ''
  if (server.ip && server.ip !== '0.0.0.0') host = server.ip
  if (!host) return server.port ? String(server.port) : ''
  return host + (server.port ? ':' + server.port : '')
}

// "3 minutes ago" style text. now is injectable for tests.
const RELATIVE_STEPS = [
  ['second', 60],
  ['minute', 60],
  ['hour', 24],
  ['day', 7],
  ['week', 4.34524],
  ['month', 12],
  ['year', Infinity]
]

export function formatRelativeTime(date, locale = 'en', now = Date.now()) {
  const time = date instanceof Date ? date.getTime() : new Date(date).getTime()
  if (!Number.isFinite(time)) return ''
  let delta = (time - now) / 1000
  let rtf
  try {
    rtf = new Intl.RelativeTimeFormat([normalizeLocale(locale), 'en'], { numeric: 'auto' })
  } catch {
    rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
  }
  for (const [unit, size] of RELATIVE_STEPS) {
    if (Math.abs(delta) < size) return rtf.format(Math.round(delta), unit)
    delta = delta / size
  }
  return ''
}

// time zone and date/time format chosen in the account preferences, set by
// plugins/preferences.js; empty means "follow the browser and language"
let dateTimePrefs = {}
export function setDateTimePrefs(prefs) {
  dateTimePrefs = { ...(prefs || {}) }
}

export function formatDateTime(date, locale = 'en', prefs = dateTimePrefs) {
  return formatDateTimeWith(date, normalizeLocale(locale), prefs)
}

// whole numbers with the locale's grouping, e.g. 12345 -> "12,345"
export function formatCount(value, locale = 'en') {
  const n = Number(value)
  return numberFormat(locale, 0).format(Number.isFinite(n) ? Math.round(n) : 0)
}
