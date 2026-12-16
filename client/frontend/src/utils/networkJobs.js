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
