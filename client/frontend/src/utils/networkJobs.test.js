import { describe, expect, it } from 'vitest'
import { finalizable, finalizeOutcome, jobCounts, rollbackFiles, statusTone, undoable } from './networkJobs'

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

describe('finalize', () => {
  const steps = [
    { id: 1, serverId: 'a', name: 'lobby', rollbackAvailable: true, rollbackFiles: ['.fugu/previous/r1/paper.jar'] },
    { id: 2, serverId: 'a', name: 'lobby', rollbackAvailable: true, rollbackFiles: ['.fugu/previous/r1/plugins/LP.jar'] },
    { id: 3, serverId: 'b', name: 'games', rollbackAvailable: true },
    { id: 4, serverId: 'c', name: 'event', rollbackAvailable: false, rollbackFiles: ['.fugu/previous/r1/x.jar'] }
  ]
  it('lists the files per server, chosen or all', () => {
    expect(rollbackFiles(steps)).toEqual([
      { serverId: 'a', name: 'lobby', files: ['.fugu/previous/r1/paper.jar', '.fugu/previous/r1/plugins/LP.jar'] },
      { serverId: 'b', name: 'games', files: [] }
    ])
    expect(rollbackFiles(steps, ['b']).map((s) => s.serverId)).toEqual(['b'])
    expect(finalizable(steps).map((s) => s.id)).toEqual([1, 2, 3])
  })
  it('sums up the answer', () => {
    expect(
      finalizeOutcome({ servers: [{ serverId: 'a', deleted: ['x', 'y'] }, { serverId: 'b', deleted: [], error: 'permission denied' }] })
    ).toEqual({ deleted: 2, failed: [{ serverId: 'b', deleted: [], error: 'permission denied' }] })
    expect(finalizeOutcome(undefined)).toEqual({ deleted: 0, failed: [] })
  })
})
