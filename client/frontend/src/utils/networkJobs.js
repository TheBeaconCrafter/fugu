// Job dialog and job list: status tones and the steps that can be rolled back.

const tones = {
  success: 'ok',
  done: 'ok',
  finalized: 'ok',
  failed: 'error',
  error: 'error',
  running: 'accent',
  pending: '',
  skipped: '',
  cancelled: 'warn',
  'rolled-back': 'warn',
  'rollback-failed': 'error'
}

// statusTone is the nw-badge modifier for a job or step status
export const statusTone = (status = '') => tones[status] ?? (/fail|error/.test(status) ? 'error' : '')

// undoable lists the steps a rollback would touch: the chosen ones, or all
export function undoable(steps = [], chosen = []) {
  return steps.filter((s) => s.canUndo && (!chosen.length || chosen.includes(s.id)))
}

// jobCounts summarises the steps by outcome for the dialog header
export function jobCounts(steps = []) {
  const counts = { ok: 0, error: 0, other: 0 }
  for (const s of steps) {
    const tone = statusTone(s.status)
    counts[tone === 'ok' ? 'ok' : tone === 'error' ? 'error' : 'other']++
  }
  return counts
}

// finalizable lists the steps "looks good" would confirm: those that still
// have a rollback, for the chosen servers or all
export function finalizable(steps = [], chosen = []) {
  return steps.filter((s) => s.rollbackAvailable && (!chosen.length || chosen.includes(s.serverId)))
}

// rollbackFiles groups the files finalize deletes per server:
// [{ serverId, name, files: [paths] }] (steps without files are listed too:
// they only lose their rollback)
export function rollbackFiles(steps = [], chosen = []) {
  const out = new Map()
  for (const s of finalizable(steps, chosen)) {
    const key = s.serverId || s.name
    if (!out.has(key)) out.set(key, { serverId: s.serverId, name: s.name, files: [] })
    out.get(key).files.push(...(s.rollbackFiles || []))
  }
  return [...out.values()]
}

// finalizeOutcome sums up POST /jobs/:id/finalize: files deleted and the
// servers that kept their rollback because deleting failed
export function finalizeOutcome(result) {
  const servers = result?.servers || []
  return {
    deleted: servers.reduce((n, s) => n + (s.deleted?.length || 0), 0),
    failed: servers.filter((s) => s.error)
  }
}
