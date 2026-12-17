// Time-limited access to a server (docs/features/server-access.md): the
// choices of the invite form and the server user rows, and their texts.

const HOUR = 3600 * 1000
const DAY = 24 * HOUR

// durations offered for new or changed access; 'permanent' has no end,
// 'custom' takes a date from the date field
export const ACCESS_CHOICES = ['permanent', '1h', '1d', '7d', '30d', 'custom']
const DURATIONS = { '1h': HOUR, '1d': DAY, '7d': 7 * DAY, '30d': 30 * DAY }

// the end of the access a choice gives, as an ISO string, null for
// permanent access and undefined when the custom date is missing or past.
// own is the end of the viewer's own access: shared access never outlasts it.
export function accessEnd(choice, custom = '', { now = Date.now(), own = null } = {}) {
  let end
  if (choice === 'permanent') end = null
  else if (DURATIONS[choice]) end = now + DURATIONS[choice]
  else if (choice === 'custom') {
    const t = custom ? new Date(custom).getTime() : NaN
    if (!Number.isFinite(t) || t <= now) return undefined
    end = t
  } else return undefined
  const ownEnd = own ? new Date(own).getTime() : NaN
  if (Number.isFinite(ownEnd) && (end === null || end > ownEnd)) end = ownEnd
  return end === null ? null : new Date(end).toISOString()
}

// the choices that make sense for a viewer whose own access ends at own:
// none that would last longer (they would be cut to the same end anyway)
export function accessChoices(own = null, now = Date.now()) {
  const ownEnd = own ? new Date(own).getTime() : NaN
  if (!Number.isFinite(ownEnd)) return ACCESS_CHOICES
  return ACCESS_CHOICES.filter((c) => c === 'custom' || (c !== 'permanent' && now + DURATIONS[c] < ownEnd))
}

// the request body for a server user: scopes plus the end ({permanent} to
// remove it, nothing to keep it as it is)
export function accessRequest(email, scopes, end) {
  const body = { email, scopes: scopes || [] }
  if (end === null) body.permanent = true
  else if (end) body.expiresAt = end
  return body
}

// value for <input type="datetime-local"> (local time, minutes)
export function localInputValue(date) {
  const d = new Date(date)
  if (!Number.isFinite(d.getTime())) return ''
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// true when the access ends within a day, to make the badge stand out a bit
export function endsSoon(expiresAt, now = Date.now()) {
  const t = expiresAt ? new Date(expiresAt).getTime() : NaN
  return Number.isFinite(t) && t - now < DAY
}
