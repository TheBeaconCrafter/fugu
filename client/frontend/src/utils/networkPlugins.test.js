import { describe, expect, it } from 'vitest'
import { fileBase, pluginList, variantsOf, filterPlugins, serverPlugins, targetsFor, pluginRequest } from './networkPlugins'

const members = [
  { serverId: 's1', name: 'Survival', software: 'paper' },
  { serverId: 's2', name: 'Lobby', software: 'paper' },
  { serverId: 'p1', name: 'Proxy', software: 'velocity' }
]
const matrix = {
  plugins: [
    {
      id: 'luckperms',
      name: 'LuckPerms',
      installs: [
        { serverId: 's1', version: '5.4.141', file: 'LuckPerms-Bukkit-5.4.141.jar', platform: 'paper' },
        { serverId: 's2', version: '5.4.145', file: 'LuckPerms-Bukkit-5.4.145.jar', platform: 'paper' },
        { serverId: 'p1', version: '5.4.145', file: 'LuckPerms-Velocity-5.4.145.jar', platform: 'velocity' }
      ]
    },
    { id: 'vault', name: 'Vault', installs: [{ serverId: 's1', version: '1.7.3', file: 'Vault.jar' }] }
  ]
}

describe('fileBase', () => {
  it('strips versions and extensions', () => {
    expect(fileBase('LuckPerms-Bukkit-5.4.145.jar')).toBe('LuckPerms-Bukkit')
    expect(fileBase('plugins/AxiomPaper-5.0.4+26.2.jar')).toBe('AxiomPaper')
    expect(fileBase('Vault.jar')).toBe('Vault')
    expect(fileBase('worldedit_v7.3.0-beta-01.jar')).toBe('worldedit')
  })
})

describe('pluginList', () => {
  const list = pluginList(matrix, members)
  it('makes one row per plugin with counts, versions and drift', () => {
    const lp = list.find((p) => p.id === 'luckperms')
    expect(lp.count).toBe(3)
    expect(lp.versions).toEqual([{ version: '5.4.145', count: 2 }, { version: '5.4.141', count: 1 }])
    expect(lp.newest).toBe('5.4.145')
    expect(lp.behind).toEqual(['s1'])
    expect(lp.drift).toBe(true)
    expect(list.find((p) => p.id === 'vault').drift).toBe(false)
    expect(list.map((p) => p.name)).toEqual(['LuckPerms', 'Vault'])
  })
  it('shows a different jar per software as variants', () => {
    expect(list[0].variants).toEqual([
      { software: 'paper', file: 'LuckPerms-Bukkit', versions: ['5.4.145', '5.4.141'], servers: ['s1', 's2'] },
      { software: 'velocity', file: 'LuckPerms-Velocity', versions: ['5.4.145'], servers: ['p1'] }
    ])
    expect(variantsOf([{ serverId: 'x', platform: 'fabric', file: 'a-1.jar', version: '1' }])[0].software).toBe('fabric')
  })
  it('copes with an empty matrix', () => {
    expect(pluginList(undefined)).toEqual([])
  })
})

describe('filterPlugins', () => {
  const list = pluginList(matrix, members)
  it('filters by text, drift and single server', () => {
    expect(filterPlugins(list, { search: 'luck' }).map((p) => p.id)).toEqual(['luckperms'])
    expect(filterPlugins(list, { show: 'drift' }).map((p) => p.id)).toEqual(['luckperms'])
    expect(filterPlugins(list, { show: 'single' }).map((p) => p.id)).toEqual(['vault'])
  })
  it('keeps the plugins on the selected servers', () => {
    expect(filterPlugins(list, { show: 'selected', servers: ['s1'] }).map((p) => p.id)).toEqual(['luckperms', 'vault'])
    expect(filterPlugins(list, { show: 'selected', servers: ['s2', 'p1'] }).map((p) => p.id)).toEqual(['luckperms'])
    expect(filterPlugins(list, { show: 'selected', servers: [] }).map((p) => p.id)).toEqual(['luckperms', 'vault'])
  })
})

describe('serverPlugins', () => {
  it('lists each server with its plugins and how many are behind', () => {
    const rows = serverPlugins(pluginList(matrix, members), members)
    const s1 = rows.find((r) => r.serverId === 's1')
    expect(s1.plugins.map((p) => [p.name, p.version, p.behind])).toEqual([
      ['LuckPerms', '5.4.141', true],
      ['Vault', '1.7.3', false]
    ])
    expect(s1.behind).toBe(1)
    expect(rows.map((r) => r.name)).toEqual(['Lobby', 'Proxy', 'Survival'])
  })
})

describe('targetsFor and pluginRequest', () => {
  const lp = pluginList(matrix, members)[0]
  it('starts an update with the servers that are behind', () => {
    expect(targetsFor(lp, 'plugin-upgrade')).toEqual(['s1'])
    expect(targetsFor({ ...lp, behind: [] }, 'plugin-upgrade')).toEqual(['s1', 's2', 'p1'])
    expect(targetsFor(lp, 'plugin-remove')).toEqual(['s1', 's2', 'p1'])
    expect(targetsFor(lp, 'plugin-install')).toEqual([])
    expect(targetsFor(null, 'plugin-remove')).toEqual([])
  })
  it('builds the plugin action requests', () => {
    const source = { type: 'modrinth', id: 'luckperms', version: 'v1' }
    expect(pluginRequest({ operation: 'plugin-upgrade', plugin: 'luckperms', servers: ['s1'], source })).toEqual({
      selector: { servers: ['s1'] },
      restart: 'none',
      plugin: 'luckperms',
      source: { type: 'modrinth', id: 'luckperms', version: 'v1' }
    })
    expect(pluginRequest({ operation: 'plugin-install', plugin: 'x', servers: ['s1'], source, artifact: 'abc', restart: 'restart' })).toEqual({
      selector: { servers: ['s1'] },
      restart: 'restart',
      source: { type: 'artifact', artifact: 'abc' }
    })
    expect(pluginRequest({ operation: 'plugin-remove', plugin: 'x', servers: ['s1'] })).toEqual({
      selector: { servers: ['s1'] },
      restart: 'none',
      plugin: 'x'
    })
  })
})
