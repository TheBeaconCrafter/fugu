// Cron helpers for the automation trigger editor: validation, a readable
// description and the next fire times. Covers the 5 field syntax gocron
// accepts (lists, ranges, steps, names) plus the @descriptors.
// Pure functions, see cron.test.js.

export const CRON_PRESETS = [
  { key: 'every15', cron: '*/15 * * * *' },
  { key: 'hourly', cron: '0 * * * *' },
  { key: 'every6h', cron: '0 */6 * * *' },
  { key: 'daily4', cron: '0 4 * * *' },
  { key: 'midnight', cron: '0 0 * * *' },
  { key: 'weekly', cron: '0 4 * * 1' },
  { key: 'monthly', cron: '0 4 1 * *' }
]

const DESCRIPTORS = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *'
}

const MONTHS = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec']
const DAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']

const FIELDS = [
  { name: 'minute', min: 0, max: 59 },
  { name: 'hour', min: 0, max: 23 },
  { name: 'dayOfMonth', min: 1, max: 31 },
  { name: 'month', min: 1, max: 12, names: MONTHS, offset: 1 },
  { name: 'dayOfWeek', min: 0, max: 7, names: DAYS, offset: 0 }
]

function parseValue(raw, field) {
  const lower = raw.toLowerCase()
  if (field.names) {
    const i = field.names.indexOf(lower)
    if (i !== -1) return i + field.offset
  }
  if (!/^\d+$/.test(raw)) return NaN
  return parseInt(raw, 10)
}

// Expands one field into a sorted array of allowed values, or throws.
export function expandField(text, field) {
  const values = new Set()
  for (const part of text.split(',')) {
    if (part === '') throw new Error(field.name)
    let [range, stepText] = part.split('/')
    let step = 1
    if (stepText !== undefined) {
      if (!/^\d+$/.test(stepText) || parseInt(stepText, 10) < 1) throw new Error(field.name)
      step = parseInt(stepText, 10)
    }
    let lo, hi
    if (range === '*' || range === '?') {
      lo = field.min
      hi = field.max === 7 ? 6 : field.max
    } else if (range.indexOf('-') !== -1) {
      const [a, b] = range.split('-')
      lo = parseValue(a, field)
      hi = parseValue(b, field)
    } else {
      lo = parseValue(range, field)
      hi = stepText !== undefined ? (field.max === 7 ? 6 : field.max) : lo
    }
    if (!Number.isInteger(lo) || !Number.isInteger(hi) || lo < field.min || hi > field.max || lo > hi) {
      throw new Error(field.name)
    }
    for (let v = lo; v <= hi; v += step) values.add(field.max === 7 && v === 7 ? 0 : v)
  }
  return [...values].sort((a, b) => a - b)
}

// -> { valid, error?: field name | 'fields' | 'empty', fields?: string[], sets?: number[][], every?: ms }
export function parseCron(expr) {
  const text = (expr || '').trim()
  if (!text) return { valid: false, error: 'empty' }
  if (text.toLowerCase().startsWith('tz=') || text.toLowerCase().startsWith('cron_tz=')) {
    return { valid: false, error: 'tz' }
  }
  const descriptor = DESCRIPTORS[text.toLowerCase()]
  const fields = (descriptor || text).split(/\s+/)
  if (fields.length !== 5) return { valid: false, error: 'fields' }
  try {
    const sets = fields.map((f, i) => expandField(f, FIELDS[i]))
    return { valid: true, fields, sets, restrictedDom: fields[2] !== '*' && fields[2] !== '?', restrictedDow: fields[4] !== '*' && fields[4] !== '?' }
  } catch (e) {
    return { valid: false, error: e.message }
  }
}

function pad(n) {
  return String(n).padStart(2, '0')
}

function isNum(s) {
  return /^\d+$/.test(s)
}

// A readable description as an i18n key below automations.cron.describe plus params.
// Unknown shapes return { key: 'custom', params: { expr } }.
export function describeCron(expr) {
  const parsed = parseCron(expr)
  if (!parsed.valid) return { key: 'invalid', params: {} }
  const [min, hour, dom, mon, dow] = parsed.fields
  const any = s => s === '*' || s === '?'
  const at = isNum(min) && isNum(hour) ? `${pad(parseInt(hour, 10))}:${pad(parseInt(min, 10))}` : null

  if (any(dom) && any(mon) && any(dow)) {
    if (min === '*' && any(hour)) return { key: 'everyMinute', params: {} }
    let m = /^\*\/(\d+)$/.exec(min)
    if (m && any(hour)) return { key: 'everyNMinutes', params: { n: parseInt(m[1], 10) } }
    if (isNum(min) && any(hour)) return { key: 'hourlyAt', params: { minute: parseInt(min, 10) } }
    m = /^\*\/(\d+)$/.exec(hour)
    if (isNum(min) && m) return { key: 'everyNHours', params: { n: parseInt(m[1], 10), minute: parseInt(min, 10) } }
    if (at) return { key: 'dailyAt', params: { time: at } }
  }
  if (at && any(dom) && any(mon) && !any(dow)) {
    const days = parsed.sets[4]
    if (days.join(',') === '1,2,3,4,5') return { key: 'weekdaysAt', params: { time: at } }
    if (days.join(',') === '0,6') return { key: 'weekendsAt', params: { time: at } }
    return { key: 'weeklyAt', params: { time: at, days: days.map(d => DAYS[d]) } }
  }
  if (at && isNum(dom) && any(mon) && any(dow)) {
    return { key: 'monthlyAt', params: { time: at, day: parseInt(dom, 10) } }
  }
  return { key: 'custom', params: { expr: (expr || '').trim() } }
}

function matches(parsed, d) {
  const [mins, hours, doms, mons, dows] = parsed.sets
  if (mins.indexOf(d.getMinutes()) === -1) return false
  if (hours.indexOf(d.getHours()) === -1) return false
  if (mons.indexOf(d.getMonth() + 1) === -1) return false
  const domOk = doms.indexOf(d.getDate()) !== -1
  const dowOk = dows.indexOf(d.getDay()) !== -1
  // standard cron: if both day fields are restricted, either may match
  if (parsed.restrictedDom && parsed.restrictedDow) return domOk || dowOk
  return domOk && dowOk
}

// Next `count` fire times after `from` in the local time zone of the runtime.
export function nextCronRuns(expr, from = new Date(), count = 3) {
  const parsed = parseCron(expr)
  if (!parsed.valid) return []
  const out = []
  const d = new Date(from.getTime())
  d.setSeconds(0, 0)
  d.setMinutes(d.getMinutes() + 1)
  // at most ~2 years of minutes, skipping whole hours and days that cannot match
  const limit = from.getTime() + 2 * 366 * 24 * 3600 * 1000
  while (out.length < count && d.getTime() < limit) {
    if (parsed.sets[3].indexOf(d.getMonth() + 1) === -1) {
      d.setMonth(d.getMonth() + 1, 1)
      d.setHours(0, 0, 0, 0)
      continue
    }
    if (parsed.sets[1].indexOf(d.getHours()) === -1) {
      d.setHours(d.getHours() + 1, 0, 0, 0)
      continue
    }
    if (matches(parsed, d)) out.push(new Date(d.getTime()))
    d.setMinutes(d.getMinutes() + 1)
  }
  return out
}
