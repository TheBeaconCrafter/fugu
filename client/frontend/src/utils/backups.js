// Pure helpers for the backup pages: the schedule editor of a backup policy,
// retention text, job status and target form validation.
// Kept free of Vue so they can be unit tested, see backups.test.js.
// API reference: docs/features/backups.md
import { parseCron } from './cron'
import { parseDuration } from './automations'

export const POLICY_FORMATS = ['tar.gz', 'tar.zst', 'tar.xz', 'tar.bz2', 'zip', 'tar']
export const SCHEDULE_MODES = ['hourly', 'every6h', 'daily', 'weekly', 'interval', 'custom']

function pad(n) {
  return String(n).padStart(2, '0')
}

// policy { schedule, intervalMinutes } -> editor form
// { mode, time: 'HH:MM', day: 0-6, cron, intervalMinutes }
export function scheduleForm(policy) {
  const p = policy || {}
  const schedule = (p.schedule || '').trim()
  const form = { mode: 'daily', time: '04:00', day: 1, cron: schedule, intervalMinutes: p.intervalMinutes || 60 }
  if (!schedule) {
    if (p.intervalMinutes === 360) form.mode = 'every6h'
    else if (p.intervalMinutes > 0) form.mode = 'interval'
    return form
  }
  if (schedule === '@hourly' || schedule === '0 * * * *') {
    form.mode = 'hourly'
    return form
  }
  if (schedule === '@daily' || schedule === '@midnight') {
    form.time = '00:00'
    return form
  }
  if (schedule === '@weekly') {
    form.mode = 'weekly'
    form.time = '00:00'
    form.day = 0
    return form
  }
  const f = schedule.split(/\s+/)
  const num = s => /^\d+$/.test(s)
  if (f.length === 5 && num(f[0]) && num(f[1]) && f[2] === '*' && f[3] === '*' && parseInt(f[0], 10) < 60 && parseInt(f[1], 10) < 24) {
    form.time = `${pad(parseInt(f[1], 10))}:${pad(parseInt(f[0], 10))}`
    if (f[4] === '*') return form
    if (/^[0-7]$/.test(f[4])) {
      form.mode = 'weekly'
      form.day = parseInt(f[4], 10) % 7
      return form
    }
  }
  form.mode = 'custom'
  return form
}

// editor form -> { schedule, intervalMinutes } for the policy PUT
export function scheduleFromForm(form) {
  const [h, m] = (form.time || '04:00').split(':').map(x => parseInt(x, 10) || 0)
  switch (form.mode) {
    case 'hourly': return { schedule: '@hourly', intervalMinutes: 0 }
    case 'every6h': return { schedule: '', intervalMinutes: 360 }
    case 'daily': return { schedule: `${m} ${h} * * *`, intervalMinutes: 0 }
    case 'weekly': return { schedule: `${m} ${h} * * ${Number(form.day) || 0}`, intervalMinutes: 0 }
    case 'interval': return { schedule: '', intervalMinutes: Math.round(Number(form.intervalMinutes) || 0) }
    default: return { schedule: (form.cron || '').trim(), intervalMinutes: 0 }
  }
}

// '' when valid, otherwise an error key below backups.errors
export function scheduleError(form) {
  if (form.mode === 'interval') {
    const n = Number(form.intervalMinutes)
    if (!Number.isInteger(n) || n < 5 || n > 525600) return 'interval'
    return ''
  }
  if (form.mode === 'daily' || form.mode === 'weekly') {
    return /^([01]\d|2[0-3]):[0-5]\d$/.test(form.time || '') ? '' : 'time'
  }
  if (form.mode === 'custom') {
    const c = (form.cron || '').trim()
    const every = /^@every\s+(.+)$/.exec(c)
    if (every) return parseDuration(every[1].replace(/\s+/g, '')) >= 60000 ? '' : 'cron'
    return parseCron(c).valid ? '' : 'cron'
  }
  return ''
}

// retention -> [{ key, n }] parts for i18n
export function retentionParts(policy) {
  const p = policy || {}
  const parts = []
  if (p.keepLast > 0) parts.push({ key: 'keepLast', n: p.keepLast })
  if (p.maxAgeDays > 0) parts.push({ key: 'maxAgeDays', n: p.maxAgeDays })
  if (!parts.length) parts.push({ key: 'forever' })
  return parts
}

export function isJobRunning(job) {
  return !!job && job.status === 'running'
}

export function jobTone(status) {
  switch (status) {
    case 'success': return 'success'
    case 'failed': return 'error'
    case 'running': return 'accent'
    default: return ''
  }
}

// bytes -> "1.2 GiB" (null/undefined -> '')
export function formatSize(bytes) {
  if (bytes === null || bytes === undefined || !Number.isFinite(Number(bytes))) return ''
  let v = Number(bytes)
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(v < 10 ? 1 : 0)} ${units[i]}`
}

function urlEndpoint(raw) {
  const m = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]*)/i.exec(String(raw || '').trim())
  if (!m) return null
  return { scheme: m[1].toLowerCase(), host: m[2].slice(m[2].lastIndexOf('@') + 1).toLowerCase() }
}

// Mirrors services.webdavEndpointChanged: pointing a WebDAV target with a stored password at
// another scheme or host, or turning off certificate checks, needs the password again.
export function webdavEndpointChanged(prev, next) {
  const p = prev || {}
  const n = next || {}
  if (n.insecureSkipVerify && !p.insecureSkipVerify) return true
  const a = urlEndpoint(p.url)
  const b = urlEndpoint(n.url)
  if (!a || !b) return true
  return a.scheme !== b.scheme || a.host !== b.host
}

// True when saving form over the stored target needs the password typed again.
export function targetNeedsPassword(form, original) {
  if (!original || !original.hasPassword || form.type !== 'webdav') return false
  return webdavEndpointChanged(original.config, form.config)
}

// Target form errors: { field: key below backups.errors }. original is the stored target
// when editing.
export function targetErrors(form, original = null) {
  const e = {}
  if (targetNeedsPassword(form, original) && !form.password) e.password = 'passwordAgain'
  if (!(form.name || '').trim()) e.name = 'required'
  const c = form.config || {}
  if (form.type === 'local') {
    const path = (c.path || '').trim()
    if (!path) e.path = 'required'
    else if (!path.startsWith('/')) e.path = 'absolutePath'
    else if (path.replace(/\/+$/, '') === '') e.path = 'rootPath'
  } else if (form.type === 'webdav') {
    const url = (c.url || '').trim()
    if (!url) e.url = 'required'
    else {
      let u = null
      try { u = new URL(url) } catch { u = null }
      if (!u || (u.protocol !== 'http:' && u.protocol !== 'https:')) e.url = 'url'
      else if (u.username || u.password) e.url = 'urlCredentials'
      else if (u.search) e.url = 'urlQuery'
    }
    const base = (c.basePath || '').trim()
    if (base && (base.startsWith('/') || base.split('/').some(s => s === '..' || s === '.' || !/^[A-Za-z0-9._-]+$/.test(s)))) {
      e.basePath = 'basePath'
    }
  }
  return e
}

// Request body for create/update. password: undefined keeps the stored one.
export function targetBody(form, { includeType = true } = {}) {
  const body = { name: (form.name || '').trim(), verifyChecksum: !!form.verifyChecksum }
  if (includeType) body.type = form.type
  const c = form.config || {}
  if (form.type === 'local') body.config = { path: (c.path || '').trim() }
  else if (form.type === 'webdav') {
    body.config = {
      url: (c.url || '').trim(),
      username: (c.username || '').trim(),
      basePath: (c.basePath || '').trim().replace(/^\/+|\/+$/g, ''),
      insecureSkipVerify: !!c.insecureSkipVerify
    }
  } else body.config = { ...c }
  if (form.password !== undefined && form.password !== null) body.password = form.password
  return body
}

// short location line for a target row
export function targetLocation(target) {
  const c = (target && target.config) || {}
  if (target && target.type === 'local') return c.path || ''
  if (target && target.type === 'webdav') {
    const base = c.basePath ? '/' + c.basePath : ''
    return (c.url || '') + base
  }
  return ''
}
