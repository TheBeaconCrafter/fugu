import { describe, expect, it } from 'vitest'
import { countByStatus, filterServers, matchesNode, matchesQuery, meterLevel, nodesOf, normalizeQuery } from './serverList'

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
    expect(nodesOf(servers)).toEqual([{ id: 2, name: 'Berlin' }, { id: 1, name: 'Local' }])
    expect(nodesOf([{ id: 'x' }])).toEqual([])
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
