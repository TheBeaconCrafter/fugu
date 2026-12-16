import { expect, it, vi } from 'vitest'
import {
  pluginRow,
  inventoryGroups,
  resolve,
  filterRows,
  diff,
  groupSteps,
  active,
  poll,
  valid,
  visiblePages,
  legacyTarget
} from './network'
import { sidebarContextFor } from './contextNav'
const rows = [
  {
    serverId: 'b',
    name: 'Lobby 10',
    proxyName: 'hub',
    groups: ['eu'],
    software: 'paper',
    role: 'backend',
    nodeId: 2,
    players: 10,
    running: true
  },
  {
    serverId: 'a',
    name: 'Lobby 2',
    proxyName: 'two',
    groups: ['na'],
    software: 'forge',
    role: 'backend',
    players: 2,
    running: false
  }
]
it('unions explicit and group members before filtering and deduplicating', () => {
  expect(resolve(rows, {})).toEqual([])
  expect(
    resolve(rows, {
      servers: ['a', 'b'],
      groups: ['eu'],
      match: { name: 'H?b', node: ['2'], software: ['Paper'] }
    })
  ).toEqual(['b'])
  expect(resolve(rows, { match: { name: 'lobby*', role: ['backend'] } })).toEqual(['a', 'b'])
  expect(resolve(rows, { groups: ['na'], match: { software: ['paper'] } })).toEqual([])
})
it('filters by state, group and text and sorts numerically', () => {
  expect(filterRows(rows, { running: 'false', search: 'TWO', groups: 'na' })).toEqual([rows[1]])
  expect(filterRows(rows, {})).toEqual([rows[1], rows[0]])
  expect(filterRows(rows, {}, 'players', -1)).toEqual(rows)
})
it('groups steps and omits shared diff context', () => {
  expect(groupSteps([rows[0], ...rows]).b).toHaveLength(2)
  expect(diff({ before: 'one\nold\nend', after: 'one\nnew\nend' })).toBe('- old\n+ new')
  expect(diff({ before: 'same', after: 'same' })).toBe('')
})
it('polls until terminal and cancels outstanding timers', async () => {
  vi.useFakeTimers()
  try {
    const load = vi
      .fn()
      .mockResolvedValueOnce({ status: 'pending' })
      .mockResolvedValueOnce({ status: 'running' })
      .mockResolvedValue({ status: 'partial' })
    poll(load, active, vi.fn())
    await vi.advanceTimersByTimeAsync(8000)
    expect(load).toHaveBeenCalledTimes(3)
    const stop = poll(load, () => true, vi.fn())
    stop()
    await vi.advanceTimersByTimeAsync(5000)
    expect(load).toHaveBeenCalledTimes(4)
  } finally {
    vi.useRealTimers()
  }
})
it('gates network pages and preserves BeaconLabs links', () => {
  const flags = { network: true, beaconlabs: true }
  expect(visiblePages(flags, () => true)).toHaveLength(12)
  expect(visiblePages(flags, (s) => s === 'network.view')).not.toContain('spinup')
  expect(visiblePages(flags, (s) => s === 'network.view')).not.toContain('beaconlabs')
  expect(visiblePages(flags, () => false)).toEqual([])
  expect(visiblePages({}, () => true)).toEqual([])
  expect(sidebarContextFor({ name: 'Network' })).toBe('network')
  const to = { params: { tab: 'players' }, query: { proxy: 'na' }, hash: '#a' }
  expect(legacyTarget(to, flags)).toEqual({
    path: '/network/beaconlabs',
    query: { tab: 'players', proxy: 'na' },
    hash: '#a'
  })
  expect(legacyTarget(to, { beaconlabs: true })).toBeUndefined()
})
it('accepts automatic or valid ports and lowercase server names only', () => {
  for (const port of [undefined, '', 1, 65535]) expect(valid('eu_1-2', port)).toBe(true)
  for (const port of [0, -1, 65536, 1.1]) expect(valid('a', port)).toBe(false)
  for (const name of ['', 'Lobby', 'a b', 'a/b']) expect(valid(name)).toBe(false)
})
it('nests software and lifetime and sends only the edited access entry', async () => {
  const { spinRequest, accessRequest } = await import('./network')
  const data = spinRequest(
    {
      name: 'new',
      nodeId: 2,
      software: 'paper',
      version: '1.21',
      proxies: [],
      groups: [],
      durationMinutes: 60,
      access: { mode: 'open' }
    },
    true
  )
  expect(data.spec.software.type).toBe('paper')
  expect(data.node).toBe('2')
  expect(data.temporary.minutes).toBe(60)
  expect(accessRequest({ name: 'new', rule: 'open', proxies: ['eu'] })).toEqual({
    entries: [{ name: 'new', mode: 'open' }],
    proxies: ['eu']
  })
})
it('combines patches for one file and preserves templates', async () => {
  const { appendPatch } = await import('./network')
  const spec = { files: [{ path: 'keep.yml', template: 'hello' }] }
  expect(appendPatch(spec, false, 'keep.yml', 'key', 'value')).toBe(false)
  for (const key of ['motd', 'online-mode'])
    expect(appendPatch(spec, false, 'server.properties', key, 'value')).toBe(true)
  expect(spec.files).toHaveLength(2)
  expect(spec.files[1].patches).toHaveLength(2)
})

it('adds blueprint patches to spec.config', async () => {
  const { appendPatch } = await import('./network')
  const spec = { software: { type: 'paper' } }
  expect(appendPatch(spec, true, 'server.properties', 'motd', '{{ .Server.Name }}')).toBe(true)
  expect(spec.config).toEqual([{ path: 'server.properties', patches: [{ op: 'set', path: 'motd', value: '{{ .Server.Name }}' }] }])
  expect(spec.patches).toBeUndefined()
})

it('indexes plugin installs by member', () => {
  const install = { serverId: 'a', version: '2' }
  expect(pluginRow({ installs: [install] }).servers).toEqual({ a: install })
})
it('shows shared backends under each proxy and preserves unassigned rows', () => {
  const shared = { onProxies: ['na', 'eu'] }
  expect(inventoryGroups([shared, {}], 'onProxies')).toEqual([
    ['na', [shared]],
    ['eu', [shared]],
    ['', [{}]]
  ])
})
