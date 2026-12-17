import { describe, expect, it } from 'vitest'
import { countByStatus, filterServers, matchesNode, matchesQuery, meterLevel, nodeKey, nodesOf, normalizeQuery, temporaryBadge } from './serverList'

const servers = [
  { id: 'aa11', name: 'Survival', type: 'minecraft-java', online: 'online', ip: '0.0.0.0', port: 25565, node: { id: 1, name: 'Local', publicHost: 'mc.example.com' } },
  { id: 'bb22', name: 'Creative', type: 'minecraft-java', online: 'offline', port: 25566, node: { id: 1, name: 'Local', publicHost: 'mc.example.com' } },
  { id: 'cc33', name: 'Valheim', type: 'valheim', online: 'installing', port: 2456, node: { id: 2, name: 'Berlin', publicHost: 'de.example.com' } },
  { id: 'dd44', name: 'No status', type: 'generic', node: { id: 2, name: 'Berlin', publicHost: 'de.example.com' } }
]

describe('normalizeQuery', () => {
  it.each([[' Foo ', 'foo'], [undefined, ''], [3, '']])('%s', (input, expected) => {
    expect(normalizeQuery(input)).toBe(expected)
  })
})

describe('matchesQuery', () => {
  it.each([
    ['', true],
    ['surv', true],
    ['AA11', true],
    ['minecraft', true],
    ['local', true],
    ['mc.example.com:25565', true],
    ['surv local', true],
    ['surv berlin', false],
    ['zzz', false]
  ])('"%s" on Survival -> %s', (q, expected) => {
    expect(matchesQuery(servers[0], q)).toBe(expected)
  })
})

describe('matchesNode', () => {
  it.each([
    ['all', true],
    ['', true],
    [undefined, true],
    [1, true],
    ['1', true],
    [2, false]
  ])('%s', (node, expected) => {
    expect(matchesNode(servers[0], node)).toBe(expected)
  })

  it('falls back to nodeId', () => {
    expect(matchesNode({ nodeId: 3 }, '3')).toBe(true)
  })

  it('uses the node name when ids are scrubbed', () => {
    const scrubbed = { nodeId: 0, node: { id: 0, name: 'Berlin' } }
    expect(matchesNode(scrubbed, 'name:Berlin')).toBe(true)
    expect(matchesNode(scrubbed, 'name:Local')).toBe(false)
  })
})

describe('nodeKey', () => {
  it.each([
    [{ node: { id: 4, name: 'x' } }, '4'],
    [{ nodeId: 5, node: { id: 0, name: 'x' } }, '5'],
    [{ nodeId: 0, node: { id: 0, name: 'Local' } }, 'name:Local'],
    [{}, '']
  ])('%o -> %s', (server, expected) => {
    expect(nodeKey(server)).toBe(expected)
  })
})

describe('filterServers', () => {
  it.each([
    [{}, ['aa11', 'bb22', 'cc33', 'dd44']],
    [{ status: 'online' }, ['aa11']],
    [{ status: 'installing' }, ['cc33']],
    [{ node: 2 }, ['cc33', 'dd44']],
    [{ query: 'minecraft', status: 'offline' }, ['bb22']],
    [{ query: 'nothing' }, []]
  ])('%o', (filter, ids) => {
    expect(filterServers(servers, filter).map(s => s.id)).toEqual(ids)
  })
})

describe('nodesOf', () => {
  it('lists distinct nodes sorted by name', () => {
    expect(nodesOf(servers)).toEqual([{ key: '2', name: 'Berlin' }, { key: '1', name: 'Local' }])
    const scrubbed = servers.map(s => ({ ...s, nodeId: 0, node: { ...s.node, id: 0 } }))
    expect(nodesOf(scrubbed)).toEqual([{ key: 'name:Berlin', name: 'Berlin' }, { key: 'name:Local', name: 'Local' }])
    expect(nodesOf([{ id: 'x' }])).toEqual([])
  })

  it('labels nodes with their nickname', () => {
    const named = [{ id: 'a', node: { id: 3, name: 'node-3', nickname: 'Basement', displayName: 'Basement' } }]
    expect(nodesOf(named)).toEqual([{ key: '3', name: 'Basement' }])
  })
})

describe('matchesQuery identity fields', () => {
  it('finds servers by slug and node nickname', () => {
    const s = { id: 'ab12cd34', name: 'SMP', slug: 'survival-smp', node: { name: 'n1', nickname: 'Basement' } }
    expect(filterServers([s], { query: 'survival' })).toHaveLength(1)
    expect(filterServers([s], { query: 'basement' })).toHaveLength(1)
  })
})

describe('countByStatus', () => {
  it('counts known states', () => {
    expect(countByStatus(servers)).toEqual({ all: 4, online: 1, offline: 1, installing: 1 })
  })
})

describe('meterLevel', () => {
  it.each([[0, ''], [69.9, ''], [70, 'meter-warning'], [90, 'meter-error'], [250, 'meter-error']])('%s', (v, expected) => {
    expect(meterLevel(v)).toBe(expected)
  })
})

describe('temporaryBadge', () => {
  const now = Date.UTC(2026, 11, 17, 12)
  const iso = (ms) => new Date(ms).toISOString()
  it('is null for permanent servers', () => {
    expect(temporaryBadge({}, now)).toBeNull()
    expect(temporaryBadge({ temporary: {} }, now)).toBeNull()
  })
  it('shows the end of the lifetime', () => {
    const b = temporaryBadge({ temporary: { expiresAt: iso(now + 3 * 86400e3), emptyMinutes: 10 } }, now)
    expect(b).toEqual({ key: 'servers.TemporaryEnds', expiresAt: iso(now + 3 * 86400e3), emptyMinutes: 10, soon: false })
    expect(temporaryBadge({ temporary: { expiresAt: iso(now + 600e3) } }, now).soon).toBe(true)
  })
  it('shows the empty timeout when there is no lifetime', () => {
    expect(temporaryBadge({ temporary: { emptyMinutes: 15 } }, now)).toEqual({ key: 'servers.TemporaryWhenEmpty', emptyMinutes: 15, soon: false })
  })
  it('says when the teardown is paused', () => {
    expect(temporaryBadge({ temporary: { expiresAt: iso(now + 600e3), paused: true } }, now).key).toBe('servers.TemporaryPaused')
  })
})
