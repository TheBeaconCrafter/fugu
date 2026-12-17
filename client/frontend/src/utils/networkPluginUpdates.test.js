import { describe, expect, it } from 'vitest'
import {
  allRequest,
  groupRequest,
  groupUpdates,
  majorRequest,
  mappingFor,
  mappingRequest,
  pluginUpdateRequest,
  registryVariant,
  sourceText,
  sourcesBySoftware,
  validMapping
} from './networkPluginUpdates'

const modrinth = { source: 'modrinth', id: 'luckperms' }
const item = (extra) => ({
  plugin: 'luckperms',
  name: 'LuckPerms',
  logical: 'luckperms',
  software: 'paper',
  source: modrinth,
  by: 'known',
  confidence: 'high',
  ...extra
})
const updates = {
  checkedAt: '2026-12-16T12:00:00Z',
  items: [
    item({ serverId: 'a', server: 'lobby', installed: '5.4.100', target: { version: '5.4.145' }, status: 'update' }),
    item({ serverId: 'b', server: 'games', installed: '5.4.120', target: { version: '5.4.145' }, status: 'update' }),
    item({ serverId: 'c', server: 'event', installed: '5.4.145', latest: { version: '6.0.0' }, major: true, status: 'held', message: '6.0.0 is a major update (allowMajor)' }),
    { serverId: 'a', server: 'lobby', plugin: 'tab', name: 'TAB', installed: '4.1', target: { version: '4.2' }, status: 'update', by: 'search', source: { source: 'modrinth', id: 'tab-was-taken' } },
    { serverId: 'a', server: 'lobby', plugin: 'customcore', name: 'CustomCore', installed: '1.0', status: 'unresolved', by: 'none' },
    { serverId: 'b', server: 'games', plugin: 'customcore', name: 'CustomCore', installed: '1.0', status: 'unresolved', by: 'none' },
    { serverId: 'b', server: 'games', plugin: 'old', name: 'Old', installed: 'dev', status: 'unknown' },
    { serverId: 'a', server: 'lobby', plugin: 'spark', name: 'spark', status: 'none', message: 'spark has no known build for paper' },
    item({ serverId: 'd', status: 'current', installed: '5.4.145' })
  ]
}

describe('groupUpdates', () => {
  const g = groupUpdates(updates)
  it('groups ready updates per plugin with the versions involved', () => {
    expect(g.ready.map((r) => r.name)).toEqual(['LuckPerms', 'TAB'])
    expect(g.ready[0].from).toEqual(['5.4.120', '5.4.100'])
    expect(g.ready[0].to).toBe('5.4.145')
    expect(g.ready[0].items.map((i) => i.serverId)).toEqual(['a', 'b'])
    expect(g.servers).toBe(2)
  })
  it('marks name matches from a catalog search', () => {
    expect(g.ready[0].search).toBe(false)
    expect(g.ready[1].search).toBe(true)
  })
  it('keeps held, source-less and other items apart', () => {
    expect(g.held.map((h) => h.serverId)).toEqual(['c'])
    expect(g.sources.map((s) => [s.name, s.items.length])).toEqual([
      ['CustomCore', 2],
      ['Old', 1]
    ])
    expect(g.other.map((o) => o.plugin)).toEqual(['spark'])
  })
  it('shows one target for builds of the same release on different platforms', () => {
    const lp = groupUpdates({
      items: [
        { status: 'update', plugin: 'luckperms', serverId: 'proxy', installed: '5.4.145', target: { version: 'v5.5.95-velocity', number: '5.5.95' } },
        { status: 'update', plugin: 'luckperms', serverId: 'lobby', installed: '5.4.145', target: { version: 'v5.5.95-bukkit', number: '5.5.95' } }
      ]
    }).ready[0]
    expect(lp.to).toBe('5.5.95')
    expect(lp.mixedTargets).toBe(false)
  })
  it('copes with an empty answer', () => {
    expect(groupUpdates(undefined)).toEqual({ ready: [], held: [], sources: [], other: [], servers: 0 })
  })
})

describe('plugin-update requests', () => {
  const g = groupUpdates(updates)
  it('updates one plugin on its servers', () => {
    expect(groupRequest(g.ready[0], 'restart')).toEqual({ restart: 'restart', selector: { servers: ['a', 'b'] }, plugins: ['luckperms'] })
    expect(groupRequest(g.ready[1]).search).toBe(true)
  })
  it('updates everything with all', () => {
    expect(allRequest(g.ready)).toEqual({ restart: 'none', all: true, search: true })
    expect(allRequest([])).toEqual({ restart: 'none', all: true })
  })
  it('crosses a major only for the held item', () => {
    expect(majorRequest(g.held[0])).toEqual({ restart: 'none', selector: { servers: ['c'] }, plugins: ['luckperms'], allowMajor: true })
  })
  it('dedupes plugins and servers', () => {
    expect(pluginUpdateRequest({ plugins: ['a', 'a'], servers: ['y', 'x', 'y'] })).toEqual({ restart: 'none', selector: { servers: ['x', 'y'] }, plugins: ['a'] })
  })
})

const registry = [
  {
    key: 'tab-bridge',
    name: 'TAB-Bridge',
    ids: ['tab-bridge', 'tabbridge'],
    variants: [
      { platforms: ['paper', 'purpur', 'spigot', 'bukkit'], source: 'github', id: 'NEZNAMY/TAB-Bridge', asset: 'Bukkit.jar' },
      { platforms: ['fabric'], source: 'github', id: 'NEZNAMY/TAB-Bridge', asset: 'Fabric.jar' }
    ]
  },
  { key: 'spark', name: 'spark', ids: ['spark'], notes: 'Paper bundles spark', variants: [{ platforms: ['fabric'], source: 'modrinth', id: 'spark' }] }
]

describe('sources per software', () => {
  it('picks the registry variant in platform key order', () => {
    expect(registryVariant(registry[0], 'purpur').asset).toBe('Bukkit.jar')
    expect(registryVariant(registry[0], 'fabric').asset).toBe('Fabric.jar')
    expect(registryVariant(registry[0], 'velocity')).toBeNull()
  })
  it('prefers a remembered mapping, most specific platform first', () => {
    const mappings = [
      { plugin: 'tabbridge', platform: '', source: 'modrinth', id: 'any' },
      { plugin: 'tabbridge', platform: 'paper', source: 'hangar', id: 'TAB-Bridge' }
    ]
    expect(mappingFor(mappings, 'TabBridge', 'purpur').source).toBe('hangar')
    expect(mappingFor(mappings, 'tabbridge', 'fabric').id).toBe('any')
    expect(mappingFor(mappings, 'other', 'paper')).toBeNull()
  })
  it('lists each software with where it updates from', () => {
    const rows = sourcesBySoftware({
      plugin: 'tabbridge',
      softwares: ['paper', 'fabric', 'paper', 'velocity'],
      registry,
      mappings: [{ plugin: 'tabbridge', platform: 'fabric', source: 'modrinth', id: 'tab-bridge' }]
    })
    expect(rows).toEqual([
      { software: 'fabric', by: 'remembered', source: 'modrinth', id: 'tab-bridge', asset: '', platform: 'fabric' },
      { software: 'paper', by: 'known', source: 'github', id: 'NEZNAMY/TAB-Bridge', asset: 'Bukkit.jar' },
      { software: 'velocity', by: 'none', note: '' }
    ])
    expect(sourcesBySoftware({ plugin: 'spark', softwares: ['paper'], registry })[0]).toEqual({ software: 'paper', by: 'none', note: 'Paper bundles spark' })
  })
})

describe('mappings', () => {
  it('builds the PUT body from a candidate', () => {
    expect(mappingRequest({ source: 'github', id: 'o/r', asset: '^x\\.jar$', name: 'X', score: 100 }, 'paper')).toEqual({
      platform: 'paper',
      source: 'github',
      id: 'o/r',
      asset: '^x\\.jar$'
    })
    expect(mappingRequest({ source: 'modrinth', id: 'luckperms', prerelease: true })).toEqual({ platform: '', source: 'modrinth', id: 'luckperms', prerelease: true })
  })
  it.each([
    [{ source: 'modrinth', id: 'luckperms' }, true],
    [{ source: 'github', id: 'owner/repo', asset: '.*\\.jar' }, true],
    [{ source: 'github', id: 'repo' }, false],
    [{ source: 'github', id: 'o/r', asset: '(' }, false],
    [{ source: 'spigot', id: '123' }, false],
    [{ source: 'hangar', id: ' ' }, false]
  ])('validates %o', (m, ok) => expect(validMapping(m)).toBe(ok))
  it('names a source', () => {
    expect(sourceText(modrinth)).toBe('Modrinth luckperms')
    expect(sourceText(null)).toBe('')
  })
})
