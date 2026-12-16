import { describe, expect, it } from 'vitest'
import { jobCounts, statusTone, undoable } from './networkJobs'

describe('statusTone', () => {
  it('maps known and unknown statuses', () => {
    expect(statusTone('success')).toBe('ok')
    expect(statusTone('failed')).toBe('error')
    expect(statusTone('restore-failed')).toBe('error')
    expect(statusTone('running')).toBe('accent')
    expect(statusTone('rolled-back')).toBe('warn')
    expect(statusTone('queued')).toBe('')
    expect(statusTone()).toBe('')
  })
})

describe('undoable', () => {
  const steps = [
    { id: 1, canUndo: true },
    { id: 2, canUndo: false },
    { id: 3, canUndo: true }
  ]
  it('takes every undoable step when none are chosen', () => {
    expect(undoable(steps).map((s) => s.id)).toEqual([1, 3])
  })
  it('takes the chosen undoable steps', () => {
    expect(undoable(steps, [2, 3]).map((s) => s.id)).toEqual([3])
  })
})

describe('jobCounts', () => {
  it('counts outcomes', () => {
    expect(jobCounts([{ status: 'success' }, { status: 'failed' }, { status: 'running' }, { status: 'success' }])).toEqual({ ok: 2, error: 1, other: 1 })
  })
})
