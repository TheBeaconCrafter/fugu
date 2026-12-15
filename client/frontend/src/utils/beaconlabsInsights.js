// Pure helpers for the BeaconLabs player details, IP details, player heads,
// name lookups and the overview activity charts. No Vue in here so it can be
// unit tested, see beaconlabsInsights.test.js. API: docs/features/beaconlabs.md.

import { PUNISHMENT_TYPES } from './beaconlabs'

const UUID_RE = /^[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}$/i

// --- player heads -------------------------------------------------------------

// Mojang (online mode) accounts have version 4 UUIDs. Offline mode servers
// derive version 3 UUIDs from the name, which no skin service knows.
export function isOnlineUUID(uuid) {
  if (typeof uuid !== 'string' || !UUID_RE.test(uuid)) return false
  return uuid.replace(/-/g, '')[12] === '4'
}

// Image URLs to try in order; empty when the UUID has no Mojang skin, so the
// caller shows its local placeholder right away instead of a broken image.
export function headSources(uuid, size = 32) {
  if (!isOnlineUUID(uuid)) return []
  const id = uuid.replace(/-/g, '').toLowerCase()
  const px = Math.max(8, Math.min(512, Math.round(Number(size) || 32)))
  return [`https://mc-heads.net/avatar/${id}/${px}`, `https://minotar.net/helm/${id}/${px}`]
}

// --- names --------------------------------------------------------------------

export const MAX_NAME_LOOKUP = 100

// UUIDs worth asking GET /names about: valid, lower case, unique, not known
// yet and not already being fetched. Returned in chunks of MAX_NAME_LOOKUP.
export function namesToFetch(uuids, known = {}, pending = new Set()) {
  const seen = new Set()
  const out = []
  for (const raw of uuids || []) {
    if (typeof raw !== 'string' || !UUID_RE.test(raw)) continue
    const u = raw.toLowerCase()
    if (seen.has(u) || pending.has(u) || Object.prototype.hasOwnProperty.call(known, u)) continue
    seen.add(u)
    out.push(u)
  }
  const chunks = []
  for (let i = 0; i < out.length; i += MAX_NAME_LOOKUP) chunks.push(out.slice(i, i + MAX_NAME_LOOKUP))
  return chunks
}

// --- IP information -----------------------------------------------------------

// "DE · Hetzner Online GmbH" from the parsed AbuseIPDB answer (IPInfo)
export function ipOrigin(info) {
  if (!info) return ''
  return [info.countryCode, info.isp || info.domain].filter(Boolean).join(' · ')
}

// confidence score tone against the plugin's block threshold
export function scoreTone(score, min = 75) {
  const s = Number(score) || 0
  const m = Number(min) || 75
  if (s >= m) return 'error'
  if (s >= m / 2) return 'warning'
  return ''
}

// AbuseIPDB report categories (https://www.abuseipdb.com/categories)
export const ABUSE_CATEGORIES = {
  1: 'DNS Compromise', 2: 'DNS Poisoning', 3: 'Fraud Orders', 4: 'DDoS Attack', 5: 'FTP Brute-Force',
  6: 'Ping of Death', 7: 'Phishing', 8: 'Fraud VoIP', 9: 'Open Proxy', 10: 'Web Spam', 11: 'Email Spam',
  12: 'Blog Spam', 13: 'VPN IP', 14: 'Port Scan', 15: 'Hacking', 16: 'SQL Injection', 17: 'Spoofing',
  18: 'Brute-Force', 19: 'Bad Web Bot', 20: 'Exploited Host', 21: 'Web App Attack', 22: 'SSH', 23: 'IoT Targeted'
}

export function categoryNames(ids) {
  return (ids || []).map(id => ABUSE_CATEGORIES[id]).filter(Boolean)
}

// --- player details -----------------------------------------------------------

// { ban: 2, warn: 1 } -> [{ type: 'ban', n: 2 }, { type: 'warn', n: 1 }] in the
// usual type order, unknown types last
export function punishmentBreakdown(counts) {
  const c = counts || {}
  const types = PUNISHMENT_TYPES.concat(Object.keys(c).filter(k => PUNISHMENT_TYPES.indexOf(k) === -1).sort())
  return types.filter(type => Number(c[type]) > 0).map(type => ({ type, n: Number(c[type]) }))
}

// known names other than the current one, most recent first
export function otherNames(known, current) {
  const cur = String(current || '').toLowerCase()
  return (known || [])
    .filter(k => k && k.name && k.name.toLowerCase() !== cur)
    .slice()
    .sort((a, b) => (b.lastSeen || 0) - (a.lastSeen || 0))
}

// --- charts -------------------------------------------------------------------

export function seriesValues(series, key) {
  return (series || []).map(d => Math.max(0, Number(d && d[key]) || 0))
}

// Bars for a small SVG column chart: [{ x, y, w, h, value, index }] inside a
// width x height box, `gap` px between bars, zero values drawn as a 1px stub
// so the day still shows.
export function barGeometry(values, width = 300, height = 80, gap = 2) {
  const list = (values || []).map(v => Math.max(0, Number(v) || 0))
  if (list.length === 0) return { bars: [], max: 0 }
  const max = Math.max(...list)
  const slot = width / list.length
  const w = Math.max(1, slot - gap)
  const bars = list.map((value, index) => {
    const h = max > 0 ? Math.max(value > 0 ? 2 : 1, (value / max) * height) : 1
    return { x: round(index * slot + (slot - w) / 2), y: round(height - h), w: round(w), h: round(h), value, index }
  })
  return { bars, max }
}

function round(n) {
  return Math.round(n * 100) / 100
}

// Headline figures of an activity window (GET /activity)
export function activityTotals(a) {
  const series = (a && a.series) || []
  const sum = key => seriesValues(series, key).reduce((s, v) => s + v, 0)
  const days = series.length || 1
  return {
    logins: sum('logins'),
    newPlayers: sum('newPlayers'),
    playtimeMs: sum('playtimeMs'),
    punishments: sum('punishments'),
    reports: sum('reports'),
    avgPlayers: Math.round((sum('uniquePlayers') / days) * 10) / 10,
    peakOnline: (a && a.peakOnline) || 0,
    peakOnlineAt: (a && a.peakOnlineAt) || null
  }
}

// hour (0-23) with the most logins, -1 without any
export function busiestHour(loginsByHour) {
  const list = loginsByHour || []
  let best = -1
  let bestN = 0
  list.forEach((n, h) => {
    if ((Number(n) || 0) > bestN) {
      best = h
      bestN = Number(n)
    }
  })
  return best
}

// x axis ticks for a daily series: first, last and a few evenly spaced days in
// between, as indexes
export function dayTicks(count, max = 5) {
  if (count <= 0) return []
  if (count <= max) return Array.from({ length: count }, (_, i) => i)
  const out = []
  const step = (count - 1) / (max - 1)
  for (let i = 0; i < max; i++) out.push(Math.round(i * step))
  return Array.from(new Set(out))
}
