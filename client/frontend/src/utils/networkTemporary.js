// Temporary servers (docs/features/network.md, "Temporary servers"): the
// lifetime choice on Create server, the countdown on members and the bodies
// of the change, extend and re-arm calls.

// choice values besides a preset id
export const EMPTY_ONLY = 'empty'
export const CUSTOM = 'custom'
const MAX = 525600

const minutes = (n) => (n === '' || n == null ? 0 : Number(n))
const inRange = (n) => Number.isInteger(n) && n >= 0 && n <= MAX

// temporaryChoice validates a lifetime choice { preset, minutes, emptyMinutes }:
// a preset id, EMPTY_ONLY (only the empty timeout) or CUSTOM (lifetime and/or
// empty timeout). At least one of lifetime and empty timeout is needed.
export function temporaryValid(choice = {}) {
  const { preset } = choice
  if (!preset) return false
  if (preset !== EMPTY_ONLY && preset !== CUSTOM) return true
  const life = preset === CUSTOM ? minutes(choice.minutes) : 0
  const empty = minutes(choice.emptyMinutes)
  return inRange(life) && inRange(empty) && life + empty > 0
}

// spinTemporary is the spin-up request's `temporary`: { preset } or
// { minutes?, teardownWhenEmptyMinutes? }; undefined when invalid
export function spinTemporary(choice = {}) {
  if (!temporaryValid(choice)) return undefined
  if (choice.preset !== EMPTY_ONLY && choice.preset !== CUSTOM) return { preset: choice.preset }
  const out = {}
  const life = choice.preset === CUSTOM ? minutes(choice.minutes) : 0
  const empty = minutes(choice.emptyMinutes)
  if (life) out.minutes = life
  if (empty) out.teardownWhenEmptyMinutes = empty
  return out
}

// changeRequest is the PUT /temporary/:id body for the same choice: presets
// pass through, custom values set the lifetime from now and the empty timeout
// (0 switches a part off)
export function changeRequest(choice = {}) {
  if (!temporaryValid(choice)) return null
  if (choice.preset !== EMPTY_ONLY && choice.preset !== CUSTOM) return { preset: choice.preset }
  return {
    durationMinutes: choice.preset === CUSTOM ? minutes(choice.minutes) : 0,
    emptyMinutes: minutes(choice.emptyMinutes)
  }
}

// choiceFromState starts the Change form from a member's current state
export function choiceFromState(state, now = Date.now()) {
  if (!state) return { preset: '', minutes: '', emptyMinutes: '' }
  const left = state.expiresAt ? Math.max(1, Math.round((Date.parse(state.expiresAt) - now) / 60000)) : 0
  if (!left && state.emptyMinutes) return { preset: EMPTY_ONLY, minutes: '', emptyMinutes: state.emptyMinutes }
  return { preset: CUSTOM, minutes: left || '', emptyMinutes: state.emptyMinutes || '' }
}

// countdown says when a temporary server goes, for the compact label:
//   { kind: 'tearing' }                 a teardown job deletes it now
//   { kind: 'paused' }                  teardown paused
//   { kind: 'at', minutes }             goes in N minutes (teardownAt)
//   { kind: 'empty', minutes }          goes once empty for N minutes
// null for servers that are not temporary
export function countdown(member, now = Date.now()) {
  const s = member?.temporary
  if (!s) return null
  if (s.tearingDown) return { kind: 'tearing' }
  if (s.paused) return { kind: 'paused' }
  if (s.teardownAt) return { kind: 'at', minutes: Math.max(0, Math.ceil((Date.parse(s.teardownAt) - now) / 60000)) }
  if (s.emptyMinutes) return { kind: 'empty', minutes: s.emptyMinutes }
  if (s.expiresAt) return { kind: 'at', minutes: Math.max(0, Math.ceil((Date.parse(s.expiresAt) - now) / 60000)) }
  return null
}

// duration splits minutes for display: [[count, unit], ...] with at most two
// parts (5 → 5 min, 90 → 1 h 30 min, 1500 → 1 d 1 h)
export function duration(total) {
  const n = Math.max(0, Math.round(total || 0))
  if (n < 60) return [[n, 'minute']]
  if (n < 1440) {
    const h = Math.floor(n / 60),
      m = n % 60
    return m && h < 6 ? [[h, 'hour'], [m, 'minute']] : [[Math.round(n / 60), 'hour']]
  }
  const d = Math.floor(n / 1440),
    h = Math.round((n % 1440) / 60)
  return h && d < 3 ? [[d, 'day'], [h, 'hour']] : [[Math.round(n / 1440), 'day']]
}

// durationText formats minutes with Intl: "8 min", "1 hr 30 min", "2 days".
// The app's locales are written en_US; Intl wants en-US.
export function durationText(total, locale = 'en') {
  const tag = String(locale || 'en').replace(/_/g, '-')
  const format = (n, unit) => {
    const options = { style: 'unit', unit, unitDisplay: unit === 'day' ? 'long' : 'short' }
    try {
      return new Intl.NumberFormat(tag, options).format(n)
    } catch {
      return new Intl.NumberFormat('en', options).format(n)
    }
  }
  return duration(total)
    .map(([n, unit]) => format(n, unit))
    .join(' ')
}

// EXTEND lists the quick extensions in minutes
export const EXTEND = [30, 60, 240, 1440]

// temporaryActions lists the menu entries that apply to a state
export function temporaryActions(state) {
  if (!state || state.tearingDown) return []
  const out = ['extend', 'change']
  out.push(state.paused ? 'rearm' : 'pause')
  out.push('permanent', 'teardown')
  return out
}

// soonest sorts temporary members by teardown, paused and unknown last
export function soonest(members = [], now = Date.now()) {
  const at = (m) => {
    const c = countdown(m, now)
    return c?.kind === 'at' ? c.minutes : c?.kind === 'tearing' ? -1 : Infinity
  }
  return [...members].sort((a, b) => at(a) - at(b) || String(a.name).localeCompare(String(b.name)))
}
