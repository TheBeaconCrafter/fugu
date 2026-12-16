// The access screen: one editable row per proxy server name, edits collected
// into a single access-apply plan.
import { accessRow } from './network'

// what a row looked like when loaded, to tell edited rows apart
const snapshot = (r) => JSON.stringify([r.rule, (r.override || '').trim(), [...(r.groups || [])].sort()])

// accessRows prepares the entries of GET /api/network/access for editing
export function accessRows(entries = []) {
  return entries.map((e) => {
    const row = accessRow(e)
    return { ...row, original: snapshot(row) }
  })
}

export const isEdited = (r) => snapshot(r) !== r.original

// accessBatch is one access-apply request with every edited row
export function accessBatch(rows = []) {
  const entries = rows.filter(isEdited).map(({ name, rule, override, groupsKnown, groups }) => {
    const entry = { name, mode: rule }
    if (rule === 'permission') {
      if (override?.trim()) entry.permission = override.trim()
      if (groupsKnown) Object.assign(entry, { exactGroups: true, groups: [...groups] })
    }
    return entry
  })
  return entries.length ? { entries } : null
}

// resetRow puts an edited row back the way it was loaded
export function resetRow(r) {
  const [rule, override, groups] = JSON.parse(r.original)
  r.rule = rule
  r.override = override
  r.groups = groups
}

// proxyHealth summarises one proxy of the access view for the status strip:
// level ok, warn (stopped) or error (could not read), and a one line text key
export function proxyHealth(p) {
  if (p.error) return { level: 'error', key: p.luckperms && !p.luckpermsReadable ? 'lpUnreadable' : 'proxyError' }
  if (!p.running) return { level: 'warn', key: 'stoppedProxy' }
  if (p.luckperms && !p.luckpermsReadable) return { level: 'warn', key: 'lpUnreadable' }
  return { level: 'ok', key: p.guardDefault === 'BLOCK' ? 'blockDefault' : p.guardDefault ? 'allowDefault' : 'running' }
}

// errorCause pulls the readable reason out of a long proxy error:
// "... dial tcp 1.2.3.4:3306: i/o timeout (are the tables there?)" → "i/o timeout"
export function errorCause(message = '') {
  const m = String(message).match(/:\s*([^:()]+?)\s*(?:\([^)]*\))?\s*$/)
  return (m ? m[1] : String(message)).trim()
}
