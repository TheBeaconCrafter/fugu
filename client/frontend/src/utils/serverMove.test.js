import { describe, expect, it } from 'vitest'
import {
  activeMove,
  canForceRollback,
  copyPercent,
  formatBytes,
  formatDuration,
  moveActions,
  moveTargets,
  networkMoveRequest,
  sourceStateKey,
  startValue
} from './serverMove'

describe('moveTargets', () => {
  it('leaves out the current node and sorts by name', () => {
    const nodes = [
      { id: 0, name: 'LocalNode' },
      { id: 3, name: 'eu' },
      { id: 2, name: 'Asia' }
    ]
    expect(moveTargets(nodes, 0).map((n) => n.id)).toEqual([2, 3])
    expect(moveTargets(nodes, 3).map((n) => n.id)).toEqual([2, 0])
    expect(moveTargets(null, 0)).toEqual([])
  })
})

describe('activeMove', () => {
  it('finds the running move', () => {
    expect(activeMove([{ id: 2, status: 'success' }, { id: 1, status: 'running' }])).toEqual({ id: 1, status: 'running' })
    expect(activeMove([{ id: 2, status: 'failed' }])).toBeNull()
    expect(activeMove(undefined)).toBeNull()
  })
})

describe('copyPercent', () => {
  it('is the share of the archive sent', () => {
    expect(copyPercent({ archiveSize: 200, bytesSent: 50 })).toBe(25)
    expect(copyPercent({ archiveSize: 200, bytesSent: 500 })).toBe(100)
    expect(copyPercent({ archiveSize: 0, bytesSent: 5 })).toBeNull()
    expect(copyPercent(null)).toBeNull()
  })
})

describe('moveActions', () => {
  it('follows what the panel allows', () => {
    expect(moveActions({ status: 'success', canRollback: true, canCleanup: true })).toEqual({ rollback: true, cleanup: true })
    expect(moveActions({ status: 'success', canRollback: false, canCleanup: true })).toEqual({ rollback: false, cleanup: true })
    expect(moveActions({ status: 'running', canRollback: true, canCleanup: true })).toEqual({ rollback: false, cleanup: false })
    expect(moveActions(null)).toEqual({ rollback: false, cleanup: false })
  })
})

describe('canForceRollback', () => {
  it('only for an unreachable node', () => {
    expect(canForceRollback({ code: 'ErrMoveNodeUnreachable' })).toBe(true)
    expect(canForceRollback({ code: 'ErrMoveNotReversible' })).toBe(false)
    expect(canForceRollback(undefined)).toBe(false)
  })
})

describe('sourceStateKey', () => {
  it('names the old copy of a move', () => {
    expect(sourceStateKey({ kind: 'move', sourceState: 'parked' })).toBe('parked')
    expect(sourceStateKey({ kind: 'move', sourceState: 'removed' })).toBe('removed')
    expect(sourceStateKey({ kind: 'move', sourceState: '' })).toBe('')
    expect(sourceStateKey({ kind: 'move', sourceState: 'other' })).toBe('')
    expect(sourceStateKey({ kind: 'rollback', sourceState: 'parked' })).toBe('')
  })
})

describe('formatBytes / formatDuration', () => {
  it('formats', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(50 * 1024 * 1024)).toBe('50 MB')
    expect(formatDuration(4200)).toBe('4 s')
    expect(formatDuration(65000)).toBe('1 min 5 s')
    expect(formatDuration(120000)).toBe('2 min')
    expect(formatDuration(3720000)).toBe('1 h 2 min')
    expect(formatDuration(null)).toBe('')
  })
})

describe('startValue', () => {
  it('maps the form option', () => {
    expect(startValue('yes')).toBe(true)
    expect(startValue('no')).toBe(false)
    expect(startValue('auto')).toBeUndefined()
  })
})

describe('networkMoveRequest', () => {
  const member = { serverId: 'lobby001', nodeId: 0 }
  it('builds the move action request', () => {
    expect(networkMoveRequest(member, { nodeId: 3, start: 'auto', restart: 'none' })).toEqual({ server: 'lobby001', nodeId: 3 })
    expect(networkMoveRequest(member, { nodeId: '3', start: 'no', keepAddresses: true, restart: 'when-empty' })).toEqual({
      server: 'lobby001',
      nodeId: 3,
      start: false,
      keepAddresses: true,
      restartProxies: 'when-empty'
    })
  })
  it('is null until another node is picked', () => {
    expect(networkMoveRequest(member, { nodeId: null })).toBeNull()
    expect(networkMoveRequest(member, { nodeId: '' })).toBeNull()
    expect(networkMoveRequest(member, { nodeId: 0 })).toBeNull()
    expect(networkMoveRequest(member, { nodeId: '0' })).toBeNull()
    expect(networkMoveRequest(member, { nodeId: 'x' })).toBeNull()
    expect(networkMoveRequest(null, { nodeId: 3 })).toBeNull()
  })
})
