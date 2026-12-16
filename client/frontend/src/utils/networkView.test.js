import { describe, expect, it } from 'vitest'
import {
  proxyLabels,
  versionSpread,
  attention,
  firstLine,
  isTemporary,
  minutesLeft,
  serverRows,
  activeFilters,
  filterOptions,
  commonVersions
} from './networkView'

describe('proxyLabels', () => {
  it('uses the BeaconLabs proxy id when there is one', () => {
    const labels = proxyLabels([
      { serverId: 'a', name: '[MC] Velocity Proxy EU (latest)', proxyId: 'eu' },
      { serverId: 'b', name: '[MC] Velocity Proxy NA (latest)', proxyId: 'na' }
    ])
    expect([...labels.values()]).toEqual(['EU', 'NA'])
  })

  it('keeps the words that tell the names apart', () => {
    const labels = proxyLabels([
      { serverId: 'a', name: '[MC] Velocity Proxy EU (latest)' },
      { serverId: 'b', name: '[MC] Velocity Proxy NA (latest)' }
    ])
    expect(labels.get('a')).toBe('EU')
    expect(labels.get('b')).toBe('NA')
  })

  it('falls back to the last word for a single proxy and shortens long labels', () => {
    expect(proxyLabels([{ serverId: 'a', name: 'Gateway' }]).get('a')).toBe('Gateway')
    expect(proxyLabels([{ serverId: 'a', name: 'x' }, { serverId: 'b', name: 'Averyveryverylongname' }]).get('b')).toBe('Averyveryve…')
  })
})

describe('versionSpread', () => {
  const members = [
    { software: 'paper', version: '26.3' },
    { software: 'paper', version: '26.3' },
    { software: 'paper', version: '1.21.4' },
    { software: 'velocity', version: '3.4.0' },
    { software: '', version: '1' }
  ]
  it('counts versions per software, newest first, and flags drift', () => {
    expect(versionSpread(members)).toEqual([
      { software: 'paper', total: 3, versions: [{ version: '26.3', count: 2 }, { version: '1.21.4', count: 1 }], drift: true },
      { software: 'velocity', total: 1, versions: [{ version: '3.4.0', count: 1 }], drift: false }
    ])
  })
})

describe('attention', () => {
  it('sorts warnings into errors, drift and the rest', () => {
    const a = attention([
      { kind: 'proxy-error', severity: 'error', message: 'x' },
      { kind: 'version-drift', severity: 'warning' },
      { kind: 'plugin-drift', severity: 'info' },
      { kind: 'plugin-drift', severity: 'info' },
      { kind: 'not-on-proxy', severity: 'warning' }
    ])
    expect([a.errors.length, a.versionDrift.length, a.pluginDrift.length, a.other.length]).toEqual([1, 1, 2, 1])
    expect(attention(null).errors).toEqual([])
  })
})

describe('firstLine', () => {
  it('cuts a long error at its technical cause', () => {
    expect(firstLine('could not read LuckPerms groups from MariaDB database luckperms on 1.2.3.4:3306: dial tcp 1.2.3.4:3306: i/o timeout')).toBe(
      'could not read LuckPerms groups from MariaDB database luckperms on 1.2.3.4:3306'
    )
    expect(firstLine('short')).toBe('short')
    expect(firstLine('a'.repeat(200), 10)).toBe('aaaaaaaaa…')
  })
})

describe('temporary servers', () => {
  it('recognises the temporary field and the inventory deadline', () => {
    expect(isTemporary({ temporary: { until: 'x' } })).toBe(true)
    expect(isTemporary({ temporaryUntil: '2026-01-01T00:00:00Z' })).toBe(true)
    expect(isTemporary({ teardownWhenEmptyMinutes: 5 })).toBe(true)
    expect(isTemporary({ name: 'x' })).toBe(false)
  })
  it('counts minutes left', () => {
    const now = Date.parse('2026-01-01T00:00:00Z')
    expect(minutesLeft({ temporaryUntil: '2026-01-01T00:10:30Z' }, now)).toBe(11)
    expect(minutesLeft({ temporary: { until: '2025-12-31T00:00:00Z' } }, now)).toBe(0)
    expect(minutesLeft({}, now)).toBe(null)
  })
})

describe('serverRows', () => {
  const rows = [
    { serverId: '1', name: 'lobby', software: 'paper', onProxies: ['eu', 'na'], running: true },
    { serverId: '2', name: 'event', software: 'paper', onProxies: ['eu'], temporaryUntil: '2030-01-01T00:00:00Z' },
    { serverId: '3', name: 'solo', software: 'fabric', onProxies: [] }
  ]
  const names = (f) => serverRows(rows, f).map((r) => r.name)
  it('filters by proxy, status and temporary', () => {
    expect(names({ proxy: 'na' })).toEqual(['lobby'])
    expect(names({ proxy: 'none' })).toEqual(['solo'])
    expect(names({ status: 'online' })).toEqual(['lobby'])
    expect(names({ status: 'offline' })).toEqual(['event', 'solo'])
    expect(names({ temporary: true })).toEqual(['event'])
    expect(names({ software: 'paper', search: 'lob' })).toEqual(['lobby'])
  })
  it('counts active filters without the search', () => {
    expect(activeFilters({ search: 'x', software: 'paper', temporary: false, proxy: 'eu' })).toBe(2)
  })
  it('lists filter options with counts', () => {
    expect(filterOptions(rows, 'software')).toEqual([{ value: 'fabric', count: 1 }, { value: 'paper', count: 2 }])
    expect(filterOptions([{ groups: ['a', 'b'] }, { groups: ['a'] }], 'groups')).toEqual([{ value: 'a', count: 2 }, { value: 'b', count: 1 }])
  })
})

describe('commonVersions', () => {
  it('picks the version most servers of a software run', () => {
    const map = commonVersions([
      { software: 'paper', version: '26.3' },
      { software: 'paper', version: '26.3' },
      { software: 'paper', version: '1.21.4' },
      { software: 'fabric', version: '1.20.1' },
      { software: 'fabric', version: '1.21.11' }
    ])
    expect(map.get('paper')).toBe('26.3')
    expect(map.get('fabric')).toBe('1.21.11')
  })
})
