import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createVisibleInterval,
  filterStatusServers,
  formatDuration,
  nextSort,
  nodeStateClass,
  nodeUsage,
  percentOf,
  secondsSince,
  serverStateClass,
  sortStatusServers,
  attentionItems,
  recordHistory
} from './status'

const nodesById = { 0: { id: 0, name: 'LocalNode', isLocal: true }, 2: { id: 2, name: 'berlin', nickname: 'Berlin' } }
const now = Date.parse('2026-12-15T12:00:00Z')
const servers = [
  { id: 'a', name: 'Survival', type: 'minecraft-java', nodeId: 0, state: 'running', cpu: 40, memory: 2e9, players: 3, maxPlayers: 20, startedAt: '2026-12-15T10:00:00Z' },
  { id: 'b', name: 'creative', type: 'minecraft-java', nodeId: 0, state: 'stopped' },
  { id: 'c', name: 'Valheim', type: 'valheim', nodeId: 2, state: 'crashed' },
  { id: 'd', name: 'Lobby', type: 'velocity', nodeId: 2, state: 'running', cpu: 5, memory: 3e8, startedAt: '2026-12-14T12:00:00Z' },
  { id: 'e', name: 'Ark', type: 'ark', nodeId: 2, state: 'unknown' }
]

describe('state classes', () => {
  it.each([['running', 'badge-success'], ['installing', 'badge-warning'], ['crashed', 'badge-error'], ['stopped', ''], ['unknown', 'badge-unknown'], [undefined, 'badge-unknown']])('server %s', (s, want) => {
    expect(serverStateClass(s)).toBe(want)
  })
  it.each([['online', 'badge-success'], ['limited', 'badge-warning'], ['offline', 'badge-error']])('node %s', (s, want) => {
    expect(nodeStateClass(s)).toBe(want)
  })
})

describe('percentOf / nodeUsage', () => {
  it('computes and clamps', () => {
    expect(percentOf(1, 4)).toBe(25)
    expect(percentOf(5, 4)).toBe(100)
    expect(percentOf(1, 0)).toBeNull()
    expect(percentOf(undefined, 4)).toBeNull()
  })
  it('is null without host stats', () => {
    expect(nodeUsage({ state: 'limited' })).toEqual({ cpu: null, memory: null, disk: null })
  })
  it('reads host stats', () => {
    expect(nodeUsage({ host: { cpuPercent: 12.5, cpuCores: 4, memoryUsed: 2, memoryTotal: 8, diskUsed: 0, diskTotal: 0 } })).toEqual({ cpu: 12.5, memory: 25, disk: null })
  })
})

describe('formatDuration', () => {
  it.each([[0, '0s'], [42, '42s'], [60, '1m'], [3600, '1h'], [3720, '1h 2m'], [86400, '1d'], [90000, '1d 1h'], [-1, ''], [undefined, ''], ['x', '']])('%s', (s, want) => {
    expect(formatDuration(s)).toBe(want)
  })
})

describe('secondsSince', () => {
  it('counts from a timestamp', () => {
    expect(secondsSince('2026-12-15T11:59:00Z', now)).toBe(60)
    expect(secondsSince(undefined, now)).toBeNull()
    expect(secondsSince('nope', now)).toBeNull()
    expect(secondsSince('2027-01-01T00:00:00Z', now)).toBe(0)
  })
})

describe('filterStatusServers', () => {
  it('filters by state', () => {
    expect(filterStatusServers(servers, { state: 'running' }).map(s => s.id)).toEqual(['a', 'd'])
    expect(filterStatusServers(servers, { state: 'stopped' }).map(s => s.id)).toEqual(['b'])
    expect(filterStatusServers(servers, { state: 'problems' }).map(s => s.id)).toEqual(['c', 'e'])
    expect(filterStatusServers([{ id: 'h', state: 'running', cpu: 95 }, { id: 'i', state: 'installing' }], { state: 'problems' }).map(s => s.id)).toEqual(['h', 'i'])
    expect(filterStatusServers(servers, {}).length).toBe(5)
  })
  it('matches name, type, id and node name', () => {
    expect(filterStatusServers(servers, { query: 'VALHEIM' }, nodesById).map(s => s.id)).toEqual(['c'])
    expect(filterStatusServers(servers, { query: 'berlin' }, nodesById).map(s => s.id)).toEqual(['c', 'd', 'e'])
    expect(filterStatusServers(servers, { query: 'berlin', state: 'running' }, nodesById).map(s => s.id)).toEqual(['d'])
  })
})

describe('sortStatusServers', () => {
  const ids = (key, dir) => sortStatusServers(servers, key, dir, nodesById, now).map(s => s.id)
  it('sorts names case-insensitively', () => {
    expect(ids('name', 'asc')).toEqual(['e', 'b', 'd', 'a', 'c'])
    expect(ids('name', 'desc')).toEqual(['c', 'a', 'd', 'b', 'e'])
  })
  it('puts missing numbers last in both directions', () => {
    expect(ids('cpu', 'desc')).toEqual(['a', 'd', 'e', 'b', 'c'])
    expect(ids('cpu', 'asc')).toEqual(['d', 'a', 'e', 'b', 'c'])
    expect(ids('players', 'desc')[0]).toBe('a')
  })
  it('sorts states by urgency', () => {
    expect(ids('state', 'asc')).toEqual(['c', 'e', 'd', 'a', 'b'])
  })
  it('sorts by node name and uptime', () => {
    expect(ids('node', 'asc').slice(0, 3)).toEqual(['e', 'd', 'c'])
    expect(ids('uptime', 'desc').slice(0, 2)).toEqual(['d', 'a'])
  })
  it('does not mutate its input', () => {
    const copy = [...servers]
    sortStatusServers(servers, 'cpu', 'desc', nodesById, now)
    expect(servers).toEqual(copy)
  })
})

describe('nextSort', () => {
  it('flips the same column and picks a natural order for a new one', () => {
    expect(nextSort({ key: 'name', dir: 'asc' }, 'name')).toEqual({ key: 'name', dir: 'desc' })
    expect(nextSort({ key: 'name', dir: 'asc' }, 'cpu')).toEqual({ key: 'cpu', dir: 'desc' })
    expect(nextSort({ key: 'cpu', dir: 'desc' }, 'node')).toEqual({ key: 'node', dir: 'asc' })
  })
})

describe('attentionItems', () => {
  it('is empty when all is well', () => {
    expect(attentionItems(null)).toEqual([])
    expect(attentionItems({ nodes: [{ id: 0, name: 'a', state: 'online', host: { cpuPercent: 5, cpuCores: 2, memoryUsed: 1, memoryTotal: 4, diskUsed: 1, diskTotal: 4 } }], servers: [{ id: 's', state: 'running', cpu: 10 }] })).toEqual([])
  })
  it('lists problems, most urgent first', () => {
    const status = {
      nodes: [
        { id: 1, name: 'fra', nickname: 'Frankfurt', state: 'online', host: { cpuPercent: 50, cpuCores: 4, memoryUsed: 97, memoryTotal: 100, diskUsed: 92, diskTotal: 100 } },
        { id: 2, name: 'old', state: 'limited', version: '3.0.0' },
        { id: 3, name: 'hel', state: 'offline', error: 'connection refused' }
      ],
      servers: [
        { id: 'x', name: 'Modded', nodeId: 1, state: 'crashed' },
        { id: 'y', name: 'Sky', nodeId: 1, state: 'running', cpu: 95 },
        { id: 'z', name: 'Calm', nodeId: 1, state: 'running', cpu: 20 }
      ]
    }
    const items = attentionItems(status)
    expect(items.map(i => i.kind)).toEqual(['NodeOffline', 'ServerCrashed', 'DiskFull', 'MemoryFull', 'ServerCpu', 'NodeLimited'])
    expect(items[0]).toMatchObject({ severity: 'error', name: 'hel', detail: 'connection refused' })
    expect(items[1]).toMatchObject({ severity: 'error', name: 'Modded', detail: 'Frankfurt', serverId: 'x' })
    expect(items[2]).toMatchObject({ severity: 'warning', value: 92 })
    expect(items[4]).toMatchObject({ serverId: 'y', value: 95 })
  })
  it('marks an almost full disk as an error', () => {
    const items = attentionItems({ nodes: [{ id: 1, name: 'n', state: 'online', host: { cpuPercent: 1, cpuCores: 1, diskUsed: 99, diskTotal: 100 } }], servers: [] })
    expect(items[0]).toMatchObject({ kind: 'DiskFull', severity: 'error' })
  })
})

describe('recordHistory', () => {
  const snap = (cpu, players, ids = [0]) => ({
    nodes: ids.map(id => ({ id, host: { cpuPercent: cpu, cpuCores: 2 } })),
    totals: { playersOnline: players, playersKnown: players !== null }
  })
  it('appends samples per node and for players, capped', () => {
    let h = recordHistory(undefined, snap(10, 3))
    h = recordHistory(h, snap(20, 5))
    h = recordHistory(h, snap(30, 4), 2)
    expect(h.nodes[0]).toEqual([20, 30])
    expect(h.players).toEqual([5, 4])
  })
  it('drops nodes that are gone and skips unknown players', () => {
    let h = recordHistory(undefined, snap(10, 3, [0, 7]))
    h = recordHistory(h, snap(10, null, [0]))
    expect(Object.keys(h.nodes)).toEqual(['0'])
    expect(h.players).toEqual([3])
  })
  it('does not change its input', () => {
    const h = recordHistory(undefined, snap(10, 3))
    const copy = JSON.parse(JSON.stringify(h))
    recordHistory(h, snap(50, 9))
    expect(h).toEqual(copy)
  })
})

describe('createVisibleInterval', () => {
  let doc
  beforeEach(() => {
    vi.useFakeTimers()
    const listeners = new Set()
    doc = {
      visibilityState: 'visible',
      addEventListener: (_, fn) => listeners.add(fn),
      removeEventListener: (_, fn) => listeners.delete(fn),
      set(state) {
        this.visibilityState = state
        listeners.forEach(fn => fn())
      },
      listeners
    }
  })
  afterEach(() => vi.useRealTimers())

  it('polls only while visible and catches up when shown again', () => {
    const fn = vi.fn()
    const stop = createVisibleInterval(fn, 1000, doc)
    vi.advanceTimersByTime(3000)
    expect(fn).toHaveBeenCalledTimes(3)

    doc.set('hidden')
    vi.advanceTimersByTime(10000)
    expect(fn).toHaveBeenCalledTimes(3)

    doc.set('visible')
    expect(fn).toHaveBeenCalledTimes(4) // stale: refreshed at once
    vi.advanceTimersByTime(1000)
    expect(fn).toHaveBeenCalledTimes(5)

    stop()
    vi.advanceTimersByTime(5000)
    expect(fn).toHaveBeenCalledTimes(5)
    expect(doc.listeners.size).toBe(0)
  })

  it('does not refresh at once when shown again before the interval', () => {
    const fn = vi.fn()
    const stop = createVisibleInterval(fn, 1000, doc)
    vi.advanceTimersByTime(300)
    doc.set('hidden')
    doc.set('visible')
    expect(fn).not.toHaveBeenCalled()
    stop()
  })

  it('starts paused in a hidden tab', () => {
    doc.visibilityState = 'hidden'
    const fn = vi.fn()
    const stop = createVisibleInterval(fn, 1000, doc)
    vi.advanceTimersByTime(5000)
    expect(fn).not.toHaveBeenCalled()
    stop()
  })
})
