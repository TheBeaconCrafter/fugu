import { describe, expect, it, vi } from 'vitest'
import {
  normalizeUpdates,
  fallbackUpdates,
  loadUpdates,
  resolvePlugin,
  updateRequest,
  updateAllRequest,
  sourceLabel
} from './networkPluginUpdates'
import { pluginList } from './networkPlugins'

const live = {
  checkedAt: '2026-12-16T10:00:00Z',
  updates: [
    {
      plugin: 'tab',
      name: 'TAB-Bridge',
      source: 'github',
      project: 'NEZNAMY/TAB-Bridge',
      latest: '6.0.2',
      servers: [{ serverId: 'a', from: '6.0.1' }]
    },
    {
      plugin: 'luckperms',
      name: 'LuckPerms',
      source: 'modrinth',
      project: 'luckperms',
      latest: '5.4.146',
      servers: [
        { serverId: 'a', from: '5.4.141' },
        { serverId: 'p', from: '5.4.145' }
      ],
      held: [{ serverId: 'b', from: '5.4.102', to: '5.4.146', reason: 'no-build' }],
      variants: [{ platform: 'paper' }, { platform: 'velocity' }]
    },
    { plugin: 'none', name: 'Nothing', servers: [] }
  ]
}

describe('normalizeUpdates', () => {
  it('keeps updates with servers or held ones, most servers first', () => {
    const list = normalizeUpdates(live)
    expect(list.map((u) => u.plugin)).toEqual(['luckperms', 'tab'])
    expect(list[0].servers[0].to).toBe('5.4.146')
    expect(list[0].live).toBe(true)
    expect(normalizeUpdates([{ id: 'x', name: 'X', held: [{}] }])[0].plugin).toBe('x')
  })
})

describe('fallbackUpdates', () => {
  it('derives updates per software from the newest installed version', () => {
    const plugins = pluginList(
      {
        plugins: [
          {
            id: 'lp',
            name: 'LuckPerms',
            installs: [
              { serverId: 's1', version: '5.4.141', file: 'LuckPerms-Bukkit-5.4.141.jar' },
              { serverId: 's2', version: '5.4.145', file: 'LuckPerms-Bukkit-5.4.145.jar' },
              { serverId: 'p1', version: '5.4.100', file: 'LuckPerms-Velocity-5.4.100.jar' }
            ]
          }
        ]
      },
      [
        { serverId: 's1', software: 'paper' },
        { serverId: 's2', software: 'paper' },
        { serverId: 'p1', software: 'velocity' }
      ]
    )
    const updates = fallbackUpdates(plugins)
    expect(updates).toHaveLength(1)
    expect(updates[0]).toMatchObject({ plugin: 'lp', software: 'paper', latest: '5.4.145', live: false, source: '' })
    expect(updates[0].servers).toEqual([{ serverId: 's1', from: '5.4.141', to: '5.4.145' }])
  })
})

describe('loadUpdates', () => {
  it('uses the endpoint when the panel has it', async () => {
    const api = { get: vi.fn(async () => ({ data: live })) }
    const res = await loadUpdates(api, [])
    expect(res.live).toBe(true)
    expect(res.checkedAt).toBe(live.checkedAt)
    expect(api.get.mock.calls[0][0]).toBe('/api/network/plugins/updates')
  })
  it('falls back to the plugin list when the endpoint is missing', async () => {
    const api = { get: vi.fn(async (url, p, h, options) => options.onError({ response: { status: 404 } })) }
    const res = await loadUpdates(api, [])
    expect(res).toEqual({ live: false, updates: [] })
  })
})

describe('resolvePlugin', () => {
  const plugin = { id: 'luckperms', name: 'LuckPerms' }
  it('returns the panel candidates', async () => {
    const api = { post: vi.fn(async () => ({ data: { candidates: [{ source: 'modrinth', id: 'luckperms' }] } })) }
    const net = { searchPlugins: vi.fn() }
    expect(await resolvePlugin(api, net, plugin)).toEqual({ candidates: [{ source: 'modrinth', id: 'luckperms' }], resolved: true })
    expect(net.searchPlugins).not.toHaveBeenCalled()
  })
  it('searches the catalog by name without the endpoint', async () => {
    const api = { post: vi.fn(async (u, d, p, h, options) => options.onError({ response: { status: 404 } })) }
    const net = { searchPlugins: vi.fn(async () => [{ id: 'a' }, { id: 'b' }]) }
    expect(await resolvePlugin(api, net, plugin)).toEqual({ candidates: [{ id: 'a' }, { id: 'b' }], resolved: false })
    expect(net.searchPlugins).toHaveBeenCalledWith({ source: 'modrinth', q: 'LuckPerms' })
  })
})

describe('update requests', () => {
  const [lp, tab] = normalizeUpdates(live)
  it('names the catalog project for a single software plugin', () => {
    expect(updateRequest(tab)).toEqual({
      selector: { servers: ['a'] },
      plugin: 'tab',
      restart: 'none',
      source: { type: 'github', id: 'NEZNAMY/TAB-Bridge', version: '6.0.2' }
    })
  })
  it('leaves the jar per software to the panel for variants', () => {
    expect(updateRequest(lp, { servers: ['a'], restart: 'when-empty' })).toEqual({
      selector: { servers: ['a'] },
      plugin: 'luckperms',
      restart: 'when-empty'
    })
  })
  it('bundles live updates and refuses fallback ones', () => {
    expect(updateAllRequest([lp, tab])).toEqual({
      selector: { servers: ['a', 'p'] },
      plugins: [
        { plugin: 'luckperms', servers: ['a', 'p'] },
        { plugin: 'tab', servers: ['a'] }
      ],
      restart: 'none'
    })
    expect(updateAllRequest([{ ...tab, live: false }])).toBe(null)
    expect(updateAllRequest([])).toBe(null)
  })
  it('labels sources', () => {
    expect(sourceLabel('modrinth')).toBe('Modrinth')
    expect(sourceLabel('other')).toBe('other')
  })
})
