// Fugu: helpers for the audit log list on the settings page
// (GET /api/audit, docs/features/users.md).

export const AUDIT_PAGE_SIZE = 25

// Query parameters for GET /api/audit from the toolbar state.
export function auditQuery({ action = '', result = 'all', search = '', page = 1, limit = AUDIT_PAGE_SIZE } = {}) {
  const q = { page, limit }
  if (action) q.action = action
  if (result === 'success') q.success = true
  if (result === 'failed') q.success = false
  const s = String(search || '').trim()
  // an IP address is the only free text filter the endpoint has
  if (s && /^[0-9a-f.:]+$/i.test(s) && /[.:]/.test(s)) q.ip = s
  return q
}

// Who did it: the user name, the OAuth2 client, "System" or "Anonymous".
export function auditActor(entry, t = k => k) {
  if (!entry) return ''
  if (entry.actorType === 'system') return t('settings.audit.System')
  if (entry.actorType === 'anonymous') return t('settings.audit.Anonymous')
  if (entry.actorName) return entry.actorName
  if (entry.actorClientId) return entry.actorClientId
  if (entry.actorId !== undefined && entry.actorId !== null) return '#' + entry.actorId
  return t('settings.audit.Anonymous')
}

// What it was done to: "user alice", "server ab12cd34" or ''.
export function auditTarget(entry) {
  if (!entry || !entry.targetType) return ''
  const name = entry.targetName || entry.targetId || ''
  return name ? `${entry.targetType} ${name}` : entry.targetType
}

// "user.status.change" -> groups for the action filter: [{ label, value }]
// with a prefix entry ("user.*") before each family of actions.
export function actionOptions(actions = []) {
  const sorted = [...new Set(actions.filter(a => typeof a === 'string' && a))].sort()
  const out = []
  let family = null
  for (const a of sorted) {
    const f = a.split('.')[0]
    if (f !== family) {
      family = f
      if (sorted.filter(e => e.split('.')[0] === f).length > 1) out.push({ value: f + '.*', label: f + '.*' })
    }
    out.push({ value: a, label: a })
  }
  return out
}

// Short one-line summary of the details object, never longer than max.
export function auditDetails(details, max = 120) {
  if (!details || typeof details !== 'object') return ''
  const parts = Object.entries(details)
    .filter(([, v]) => v !== null && v !== undefined && v !== '')
    .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : v}`)
  const s = parts.join(', ')
  return s.length > max ? s.slice(0, max - 1) + '…' : s
}
