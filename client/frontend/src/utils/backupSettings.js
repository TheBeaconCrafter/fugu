// Fugu: form helpers for backup targets and the panel backup policy on the
// settings page (docs/features/backups.md, api.backup.*).

export const TARGET_TYPES = ['local', 'webdav']

const BASE_PATH_RE = /^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)*$/

// Editable form of a target (or of a new one).
export function targetForm(target) {
  const t = target || {}
  const c = t.config || {}
  return {
    name: t.name || '',
    type: t.type || 'local',
    path: c.path || '',
    url: c.url || '',
    username: c.username || '',
    basePath: c.basePath || '',
    insecureSkipVerify: c.insecureSkipVerify === true,
    verifyChecksum: t.verifyChecksum === true,
    hasPassword: t.hasPassword === true
  }
}

// Errors keyed by form field (values are i18n ids below settings.errors or
// settings.backups.errors).
export function validateTargetForm(form) {
  const errors = {}
  if (!form.name || form.name.trim() === '') errors.name = 'Required'
  else if (form.name.length > 100) errors.name = 'TooLong'
  if (!TARGET_TYPES.includes(form.type)) errors.type = 'Option'
  if (form.type === 'local') {
    const p = (form.path || '').trim()
    if (p === '') errors.path = 'Required'
    else if (!p.startsWith('/')) errors.path = 'AbsolutePath'
    else if (p === '/') errors.path = 'NotRoot'
  }
  if (form.type === 'webdav') {
    const u = (form.url || '').trim()
    if (u === '') errors.url = 'Required'
    else {
      let parsed = null
      try { parsed = new URL(u) } catch { parsed = null }
      if (!parsed || (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.host) errors.url = 'Url'
      else if (parsed.username || parsed.password) errors.url = 'NoCredentialsInUrl'
      else if (parsed.search) errors.url = 'NoQuery'
    }
    const b = (form.basePath || '').trim().replace(/^\/+|\/+$/g, '')
    if (b !== '' && (!BASE_PATH_RE.test(b) || b.split('/').some(s => s === '..' || s === '.'))) errors.basePath = 'BasePath'
  }
  return errors
}

// Request body for create (isEdit false) or update. passwordEdit is the
// SecretField state: null keeps the stored password, { mode: 'set', value }
// sets it, { mode: 'clear' } removes it.
export function targetPayload(form, passwordEdit = null, isEdit = false) {
  const body = { name: form.name.trim(), verifyChecksum: form.verifyChecksum === true }
  if (!isEdit) body.type = form.type
  if (form.type === 'local') {
    body.config = { path: form.path.trim() }
  } else {
    body.config = {
      url: form.url.trim(),
      username: (form.username || '').trim(),
      basePath: (form.basePath || '').trim().replace(/^\/+|\/+$/g, ''),
      insecureSkipVerify: form.insecureSkipVerify === true
    }
    if (passwordEdit && passwordEdit.mode === 'set' && passwordEdit.value !== '') body.password = passwordEdit.value
    if (passwordEdit && passwordEdit.mode === 'clear') body.password = ''
  }
  return body
}

// One line describing where a target stores archives.
export function targetLocation(target) {
  if (!target || !target.config) return ''
  if (target.type === 'local') return target.config.path || ''
  if (target.type === 'webdav') {
    const base = target.config.basePath ? '/' + target.config.basePath : ''
    return (target.config.url || '').replace(/\/+$/, '') + base
  }
  return ''
}

// --- schedules ----------------------------------------------------------------

export const SCHEDULE_PRESETS = ['hourly', 'every6h', 'daily', 'weekly', 'custom']

function pad(n) {
  return String(n).padStart(2, '0')
}

// Reads schedule/intervalMinutes of a policy into the preset form.
export function scheduleFromPolicy(policy) {
  const p = policy || {}
  const s = { preset: 'daily', time: '04:00', weekday: 0, cron: '', intervalMinutes: 0 }
  const cron = (p.schedule || '').trim()
  if (!cron) {
    if (p.intervalMinutes === 360) return { ...s, preset: 'every6h' }
    if (p.intervalMinutes === 60) return { ...s, preset: 'hourly' }
    if (p.intervalMinutes > 0) return { ...s, preset: 'custom', cron: `@every ${p.intervalMinutes}m`, intervalMinutes: p.intervalMinutes }
    return s
  }
  if (cron === '@hourly') return { ...s, preset: 'hourly' }
  if (cron === '@daily') return { ...s, preset: 'daily', time: '00:00' }
  if (cron === '@every 6h') return { ...s, preset: 'every6h' }
  const m = cron.match(/^(\d{1,2}) (\d{1,2}) \* \* (\*|[0-6])$/)
  if (m && Number(m[1]) < 60 && Number(m[2]) < 24) {
    const time = `${pad(m[2])}:${pad(m[1])}`
    if (m[3] === '*') return { ...s, preset: 'daily', time }
    return { ...s, preset: 'weekly', time, weekday: Number(m[3]) }
  }
  return { ...s, preset: 'custom', cron }
}

// Turns the preset form back into { schedule, intervalMinutes }.
export function scheduleToPolicy(s) {
  const [h, m] = String(s.time || '04:00').split(':').map(Number)
  switch (s.preset) {
    case 'hourly': return { schedule: '@hourly', intervalMinutes: 0 }
    case 'every6h': return { schedule: '', intervalMinutes: 360 }
    case 'daily': return { schedule: `${m || 0} ${h || 0} * * *`, intervalMinutes: 0 }
    case 'weekly': return { schedule: `${m || 0} ${h || 0} * * ${Number(s.weekday) || 0}`, intervalMinutes: 0 }
    default: {
      const cron = String(s.cron || '').trim()
      const every = cron.match(/^@every (\d+)m$/)
      if (every) return { schedule: '', intervalMinutes: Number(every[1]) }
      return { schedule: cron, intervalMinutes: 0 }
    }
  }
}

// Cheap client-side check of a custom schedule; the server has the final word.
export function validateSchedule(s) {
  if (s.preset === 'daily' || s.preset === 'weekly') {
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(String(s.time || ''))) return 'Time'
    return null
  }
  if (s.preset !== 'custom') return null
  const cron = String(s.cron || '').trim()
  if (cron === '') return 'Required'
  if (/^@(hourly|daily|weekly|monthly|yearly|annually|midnight)$/.test(cron)) return null
  const every = cron.match(/^@every (\d+)(m|h)$/)
  if (every) {
    const minutes = Number(every[1]) * (every[2] === 'h' ? 60 : 1)
    return minutes >= 5 && minutes <= 525600 ? null : 'Interval'
  }
  if (cron.split(/\s+/).length !== 5) return 'Cron'
  return null
}

// --- panel policy ---------------------------------------------------------------

export function policyForm(policy) {
  const p = policy || {}
  return {
    enabled: p.enabled === true,
    ...scheduleFromPolicy(p),
    timezone: p.timezone || '',
    keepLast: Number.isFinite(p.keepLast) ? p.keepLast : 7,
    maxAgeDays: Number.isFinite(p.maxAgeDays) ? p.maxAgeDays : 0,
    targetId: p.targetId === undefined || p.targetId === null ? null : p.targetId,
    // a stored policy without schedule shows the daily preset, which must
    // then be sent even though the form did not change it
    hasSchedule: !!((p.schedule || '').trim() || p.intervalMinutes > 0)
  }
}

export function validatePolicyForm(form) {
  const errors = {}
  const sched = validateSchedule(form)
  if (sched) errors.schedule = sched
  const kl = Number(form.keepLast)
  if (form.keepLast === '' || !Number.isInteger(kl) || kl < 0 || kl > 1000) errors.keepLast = 'KeepLast'
  const age = Number(form.maxAgeDays)
  if (form.maxAgeDays === '' || !Number.isInteger(age) || age < 0 || age > 3650) errors.maxAgeDays = 'MaxAge'
  return errors
}

// PUT body with the fields that differ from the loaded policy (PUT applies
// on top of the stored policy, so unchanged fields are left out).
export function policyPayload(initialForm, form) {
  const a = { ...scheduleToPolicy(initialForm), enabled: initialForm.enabled, timezone: initialForm.timezone, keepLast: Number(initialForm.keepLast), maxAgeDays: Number(initialForm.maxAgeDays), targetId: initialForm.targetId }
  const b = { ...scheduleToPolicy(form), enabled: form.enabled, timezone: form.timezone, keepLast: Number(form.keepLast), maxAgeDays: Number(form.maxAgeDays), targetId: form.targetId }
  const out = {}
  for (const k of Object.keys(b)) {
    if (a[k] !== b[k]) out[k] = b[k]
  }
  // schedule and interval go together: one of them is always empty
  if ('schedule' in out || 'intervalMinutes' in out || initialForm.hasSchedule === false) {
    out.schedule = b.schedule
    out.intervalMinutes = b.intervalMinutes
  }
  return out
}

// "1m 21s", "3.2s", "450ms" for job durations.
export function formatDuration(ms) {
  if (!Number.isFinite(ms) || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  const s = ms / 1000
  if (s < 60) return `${s < 10 ? s.toFixed(1) : Math.round(s)}s`
  const m = Math.floor(s / 60)
  const rest = Math.round(s - m * 60)
  if (m < 60) return rest ? `${m}m ${rest}s` : `${m}m`
  const h = Math.floor(m / 60)
  return `${h}h ${m - h * 60}m`
}

// Number of changed policy fields (schedule and interval count as one).
export function policyChangeCount(initialForm, form) {
  const keys = Object.keys(policyPayload({ ...initialForm, hasSchedule: true }, form))
  const sched = keys.includes('schedule') || keys.includes('intervalMinutes') ? 1 : 0
  return keys.filter(k => k !== 'schedule' && k !== 'intervalMinutes').length + sched
}

// Weekday choices for the weekly preset, Sunday (0) first like cron.
export function weekdayChoices(locale = 'en') {
  let fmt
  try {
    fmt = new Intl.DateTimeFormat([String(locale).replace('_', '-'), 'en'], { weekday: 'long', timeZone: 'UTC' })
  } catch {
    fmt = new Intl.DateTimeFormat('en', { weekday: 'long', timeZone: 'UTC' })
  }
  // 2023-01-01 was a Sunday
  return [0, 1, 2, 3, 4, 5, 6].map(value => ({ value, label: fmt.format(new Date(Date.UTC(2023, 0, 1 + value))) }))
}

// Target choices for a policy: "none" (empty string, the select cannot hold null) first, then the targets by name.
export function targetChoices(targets = [], noneLabel = '') {
  const list = [...targets].sort((a, b) => String(a.name).localeCompare(String(b.name)))
  return [{ value: '', label: noneLabel }, ...list.map(t => ({ value: t.id, label: t.name }))]
}

export function hasRunningJob(jobs = []) {
  return jobs.some(j => j && j.status === 'running')
}
