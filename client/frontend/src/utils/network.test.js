import { describe, expect, it, vi } from 'vitest'
import {
  latestCatalogVersion,
  splitPlan,
  transition,
  changeIcon,
  isRollbackCopy,
  uniformPlan,
  sentence,
  matchVersion,
  versionLines,
  inventoryGroups,
  resolve,
  filterRows,
  diff,
  groupSteps,
  active,
  poll,
  loadOverview,
  pollVisible,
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
it('loads the overview again while the panel refreshes it', async () => {
  vi.useFakeTimers()
  try {
    const load = vi
      .fn()
      .mockResolvedValueOnce({ members: [], refreshing: true })
      .mockResolvedValueOnce({ members: [], refreshing: true })
      .mockResolvedValue({ members: [{ serverId: 'a' }] })
    const seen = []
    loadOverview(load, (o) => seen.push(o), vi.fn(), 3000)
    await vi.advanceTimersByTimeAsync(20000)
    expect(load).toHaveBeenCalledTimes(3)
    expect(seen.map((o) => o.members.length)).toEqual([0, 0, 1])

    // gives up after `tries` and can be stopped
    const always = vi.fn().mockResolvedValue({ refreshing: true })
    loadOverview(always, () => {}, vi.fn(), 1000, 3)
    await vi.advanceTimersByTimeAsync(10000)
    expect(always).toHaveBeenCalledTimes(3)
    const stopped = vi.fn().mockResolvedValue({ refreshing: true })
    const stop = loadOverview(stopped, () => {}, vi.fn(), 1000)
    await vi.advanceTimersByTimeAsync(0)
    stop()
    await vi.advanceTimersByTimeAsync(10000)
    expect(stopped).toHaveBeenCalledTimes(1)

    const fail = vi.fn()
    loadOverview(vi.fn().mockRejectedValue(new Error('down')), () => {}, fail)
    await vi.advanceTimersByTimeAsync(0)
    expect(fail).toHaveBeenCalledTimes(1)
  } finally {
    vi.useRealTimers()
  }
})
it('gates network pages and preserves BeaconLabs links', () => {
  const flags = { network: true, beaconlabs: true }
  expect(visiblePages(flags, () => true)).toHaveLength(13)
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
      temporary: { preset: 'custom', minutes: 60, emptyMinutes: '' },
      access: { mode: 'open' }
    },
    true
  )
  expect(data.spec.software.type).toBe('paper')
  expect(data.node).toBe('2')
  expect(data.temporary).toEqual({ minutes: 60 })
  expect(data.inputs).toBeUndefined()
  expect(data.variables).toBeUndefined()
  // no proxy chosen registers nowhere instead of falling back to every proxy
  expect(data.proxies).toBeUndefined()
  expect(data.register).toBe(false)
  const chosen = spinRequest(
    { name: 'x', proxies: ['p1'], groups: [], access: { mode: 'default', groups: [] }, blueprintId: 1 },
    false
  )
  expect(chosen.proxies).toEqual(['p1'])
  expect(chosen.register).toBeUndefined()
  expect(accessRequest({ name: 'new', rule: 'open', proxies: ['eu'] })).toEqual({
    entries: [{ name: 'new', mode: 'open' }]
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

it('shows shared backends under each proxy and preserves unassigned rows', () => {
  const shared = { onProxies: ['na', 'eu'] }
  expect(inventoryGroups([shared, {}], 'onProxies')).toEqual([
    ['na', [shared]],
    ['eu', [shared]],
    ['', [{}]]
  ])
})

it.each([
  ['26.2', '26.2', true],
  ['26.2', '26.2.1', true],
  ['26.2', '26.20', false],
  ['26.2', '26.3', false],
  ['26', '26.3.1', true],
  ['1.21', '1.21.4', true],
  ['1.21.4', '1.21.4', true],
  ['1.21.4', '1.21.40', false],
  ['1.21.x', '1.21.11', true],
  ['1.21.*', '1.20.1', false],
  ['26.0+', '26.0', true],
  ['26.0+', '26.3', true],
  ['26.0+', '1.21.4', false],
  ['26.0+', '26.1-rc1', true],
  ['>=26.0', '26.2', true],
  ['>=26.0', '1.21.11', false],
  ['>=26.0', '26.1-snapshot-2', true],
  ['>=1.21, <26', '1.21.4', true],
  ['>=1.21, <26', '26.1', false],
  ['<26.2', '26.1.3', true],
  ['!=26.2', '26.3', true],
  ['26.0 - 26.2', '26.2.3', true],
  ['26.0 - 26.2', '26.3', false],
  ['26.0 - 26.2', '25.9', false],
  ['26.0 - 26.2', '26.1', true],
  [' 26.2 ', '26.2.1', true],
  ['26.0+', '', false],
  ['>=1', '', false],
  ['26.2', 'b3eebddf', false],
  ['latest', '26.2', false],
  ['>=foo', '26.2', false],
  ['', '26.2', false]
])('matches %s against %s', (expr, version, expected) => {
  expect(matchVersion(expr, version)).toBe(expected)
})

it('groups patches by software and intersects version alternatives with explicit targets', () => {
  const rows = ['26.2', '26.2.1', '1.21.4', '26.3', ''].map((version, i) => ({
    serverId: String(i),
    software: i === 3 ? 'fabric' : 'paper',
    version,
    name: 'test'
  }))
  expect(versionLines(rows)[0].lines).toEqual([
    ['1.21', 1],
    ['26.2', 2]
  ])
  expect(resolve(rows, { match: { version: ['26.0+'] } })).toEqual(['0', '1', '3'])
  expect(
    resolve(rows, {
      servers: ['1', '2', '3'],
      match: { software: ['paper'], version: ['26.2', '1.21.x'] }
    })
  ).toEqual(['1', '2'])
})

it('splits a plan into changed and skipped servers', () => {
  const { changed, skipped } = splitPlan([
    { serverId: 'a', name: 'Lobby', changes: [{ kind: 'backup' }, { kind: 'jar' }], notes: ['n1'] },
    { serverId: 'b', name: 'Proxy', skip: true, notes: ['proxies do not take paper'], changes: [] },
    { serverId: 'c', changes: [{ kind: 'jar' }] }
  ])
  expect(changed.map((s) => s.name)).toEqual(['Lobby', 'c'])
  expect(changed[0].changes.map((c) => c.kind)).toEqual(['backup', 'jar'])
  expect(skipped).toEqual([{ serverId: 'b', name: 'Proxy', changes: [], notes: ['proxies do not take paper'], commands: [] }])
  expect(splitPlan(undefined)).toEqual({ changed: [], skipped: [] })
})

it('reads transitions and change kinds', () => {
  expect(transition('paper 26.0 → paper 26.3')).toEqual({ from: 'paper 26.0', to: 'paper 26.3' })
  expect(transition('variable version: 26.0 -> 26.3')).toEqual({ from: 'variable version: 26.0', to: '26.3' })
  expect(transition('back up the server first')).toBeNull()
  expect(changeIcon('backup')).toBe('backup')
  expect(changeIcon('something-new')).toBe('edit')
  expect(isRollbackCopy({ kind: 'file', path: '.fugu/previous/<time>/server.jar' })).toBe(true)
  expect(isRollbackCopy({ kind: 'file', path: 'server.properties' })).toBe(false)
})

it('collapses a bulk plan where every server does the same', () => {
  const step = (id, from) => ({
    serverId: id,
    name: id.toUpperCase(),
    notes: id === 'b' ? ['low confidence'] : [],
    changes: [
      { kind: 'backup', summary: 'back up the server first (kept on the node)' },
      { kind: 'jar', path: 'server.jar', summary: `paper ${from} → paper 26.3` },
      { kind: 'file', path: '.fugu/previous/<time>/server.jar', summary: 'kept' },
      { kind: 'definition', summary: `variable version: ${from} → 26.3` }
    ]
  })
  const u = uniformPlan([step('a', '26.0'), step('b', '26.2')])
  expect(u.steps.map((s) => [s.kind, s.summary !== null])).toEqual([
    ['backup', true],
    ['jar', false],
    ['file', true],
    ['definition', false]
  ])
  expect(u.steps[2].rollback).toBe(true)
  expect(u.varyIndex).toBe(1)
  expect(u.to).toBe('paper 26.3')
  expect(u.rows).toEqual([
    { serverId: 'a', name: 'A', notes: [], from: 'paper 26.0', to: '' },
    { serverId: 'b', name: 'B', notes: ['low confidence'], from: 'paper 26.2', to: '' }
  ])
  // different kinds of changes, or a single server: shown per server
  const other = step('c', '26.1')
  other.changes = other.changes.slice(1)
  expect(uniformPlan([step('a', '26.0'), other])).toBeNull()
  expect(uniformPlan([step('a', '26.0')])).toBeNull()
  expect(sentence('back up')).toBe('Back up')
})

it('replaces only direct grants on all proxies and keeps the configured permission', async () => {
  const { accessRequest, accessRow } = await import('./network')
  const row = accessRow({
    name: 'hub', rule: 'permission', permission: 'custom.hub', proxies: ['one'],
    groupsKnown: true, groups: ['vip'], inheritedGroups: ['admin']
  })
  const before = accessRequest(row)
  row.groups.pop()
  expect(before.entries[0].groups).toEqual(['vip'])
  expect(accessRequest(row)).toStrictEqual({
    entries: [{ name: 'hub', mode: 'permission', exactGroups: true, groups: [] }]
  })
  row.groupsKnown = false
  row.override = ' custom.new '
  expect(accessRequest(row).entries[0]).toStrictEqual({ name: 'hub', mode: 'permission', permission: 'custom.new' })
  expect(accessRow({ rule: 'always-allowed' }).rule).toBe('open')
})

it('preserves address preference, allows clearing and identifies guessed routes', async () => {
  const { addressRequest, guessedAddress } = await import('./network')
  expect(addressRequest(' 10.1.1.1\n\n host.local ')).toEqual({ addresses: ['10.1.1.1', 'host.local'] })
  expect(addressRequest('')).toEqual({ addresses: [] })
  expect(guessedAddress('10.0.0.1 is a guess; set an address')).toBe(true)
  expect(guessedAddress('missing plugin')).toBe(false)
})

it('starts with the blueprint proxies, else every proxy', async () => {
  const { defaultProxies } = await import('./network')
  const proxies = [
    { serverId: 'aa11', name: 'Proxy EU', proxyId: 'eu' },
    { serverId: 'bb22', name: 'Proxy NA', proxyId: 'na' }
  ]
  expect(defaultProxies(proxies, undefined)).toEqual(['aa11', 'bb22'])
  expect(defaultProxies(proxies, { spec: { proxy: {} } })).toEqual(['aa11', 'bb22'])
  expect(defaultProxies(proxies, { spec: { proxy: { register: ['na'] } } })).toEqual(['bb22'])
  expect(defaultProxies(proxies, { spec: { proxy: { register: ['aa11'] } } })).toEqual(['aa11'])
  expect(defaultProxies(undefined, undefined)).toEqual([])
})

const form = (extra = {}) => ({
  name: 'bw1',
  blueprintId: 3,
  proxies: [],
  groups: [],
  access: { mode: 'default', groups: [] },
  temporary: { preset: '', minutes: '', emptyMinutes: '' },
  inputs: {},
  variables: [],
  ...extra
})
const inputs = [
  { name: 'paperVersion', type: 'version', default: 'latest', versionOf: 'software' },
  { name: 'difficulty', type: 'select', options: ['peaceful', 'easy', 'hard'], default: 'easy' },
  { name: 'pvp', type: 'bool', default: true },
  { name: 'viewDistance', type: 'number', default: 10, min: 2, max: 32 }
]

it('sends a temporary preset, or a lifetime and/or an empty timeout', async () => {
  const { spinRequest } = await import('./network')
  expect(spinRequest(form({ temporary: { preset: '4h-or-empty-30m' } }), true).temporary).toEqual({ preset: '4h-or-empty-30m' })
  expect(spinRequest(form({ temporary: { preset: 'empty', emptyMinutes: 10 } }), true).temporary).toEqual({ teardownWhenEmptyMinutes: 10 })
  expect(spinRequest(form({ temporary: { preset: 'custom', minutes: 90, emptyMinutes: 15 } }), true).temporary).toEqual({
    minutes: 90,
    teardownWhenEmptyMinutes: 15
  })
  // the toggle off sends nothing even with a choice made
  expect(spinRequest(form({ temporary: { preset: '1h' } }), false).temporary).toBeUndefined()
})

it('sends changed blueprint inputs and the extra variables', async () => {
  const { spinRequest } = await import('./network')
  const data = spinRequest(
    form({
      inputs: { paperVersion: '1.21.4', difficulty: 'easy', pvp: false, viewDistance: 10 },
      variables: [{ name: 'greeting', value: 'Hi' }, { name: '', value: 'dropped' }]
    }),
    false,
    inputs
  )
  expect(data.inputs).toEqual({ paperVersion: '1.21.4', pvp: false })
  expect(data.variables).toEqual({ greeting: 'Hi' })
  // inputs belong to a blueprint: custom software sends none
  expect(spinRequest(form({ blueprintId: '', software: 'paper', version: '1', inputs: { pvp: false } }), false, inputs).inputs).toBeUndefined()
})

it.each([
  ['a valid blueprint form', {}, false, true],
  ['a bad name', { name: 'Bad Name' }, false, false],
  ['custom software without a version', { blueprintId: '', version: '' }, false, false],
  ['custom software with a version', { blueprintId: '', version: '1.21' }, false, true],
  ['temporary without a choice', {}, true, false],
  ['temporary with a preset', { temporary: { preset: '1h' } }, true, true],
  ['only when empty without minutes', { temporary: { preset: 'empty', emptyMinutes: '' } }, true, false],
  ['only when empty with minutes', { temporary: { preset: 'empty', emptyMinutes: 10 } }, true, true],
  ['custom with only a lifetime', { temporary: { preset: 'custom', minutes: 30 } }, true, true],
  ['custom with only an empty timeout', { temporary: { preset: 'custom', minutes: '', emptyMinutes: 5 } }, true, true],
  ['custom with neither', { temporary: { preset: 'custom', minutes: 0, emptyMinutes: 0 } }, true, false],
  ['a number input out of range', { inputs: { viewDistance: 64 } }, false, false],
  ['a select value not offered', { inputs: { difficulty: 'brutal', viewDistance: 10 } }, false, false],
  ['a duplicate variable', { variables: [{ name: 'a', value: '1' }, { name: 'a', value: '2' }] }, false, false],
  ['a bad variable name', { variables: [{ name: '1a', value: '' }] }, false, false]
])('readiness: %s', async (_, extra, temporary, ok) => {
  const { spinReady } = await import('./network')
  const { initialValues } = await import('./networkBlueprintInputs')
  const f = form(extra)
  f.inputs = { ...initialValues(inputs), ...(extra.inputs || {}) }
  expect(spinReady(f, temporary, inputs)).toBe(ok)
})

it('latestCatalogVersion prefers the version the backend marks as latest', () => {
  const list = [{ version: '26.4', stable: true }, { version: '26.3', stable: true, latest: true }, { version: '26.2' }]
  expect(latestCatalogVersion(list)).toEqual(list[1])
  expect(latestCatalogVersion([{ version: '1.21.4' }, { version: '1.21.3' }])).toEqual({ version: '1.21.4' })
  expect(latestCatalogVersion([])).toBeUndefined()
  expect(latestCatalogVersion(null)).toBeUndefined()
})

describe('pollVisible', () => {
  const fakeDocument = () => {
    const doc = new EventTarget()
    doc.visibilityState = 'visible'
    doc.show = (state) => {
      doc.visibilityState = state
      doc.dispatchEvent(new Event('visibilitychange'))
    }
    return doc
  }
  const flush = () => new Promise((resolve) => setTimeout(resolve, 0))

  it('polls while visible, pauses while hidden and loads at once when shown again', async () => {
    vi.useFakeTimers()
    try {
      const doc = fakeDocument()
      const load = vi.fn(async () => 'jobs')
      const receive = vi.fn(() => true)
      const stop = pollVisible(load, receive, vi.fn(), 5000, doc)
      await vi.advanceTimersByTimeAsync(0)
      expect(load).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(5000)
      expect(load).toHaveBeenCalledTimes(2)
      doc.show('hidden')
      await vi.advanceTimersByTimeAsync(60000)
      expect(load).toHaveBeenCalledTimes(2)
      doc.show('visible')
      await vi.advanceTimersByTimeAsync(0)
      expect(load).toHaveBeenCalledTimes(3)
      await vi.advanceTimersByTimeAsync(5000)
      expect(load).toHaveBeenCalledTimes(4)
      stop()
      doc.show('hidden')
      doc.show('visible')
      await vi.advanceTimersByTimeAsync(60000)
      expect(load).toHaveBeenCalledTimes(4)
      expect(receive).toHaveBeenCalledWith('jobs')
    } finally {
      vi.useRealTimers()
    }
  })

  it('loads once when started hidden and stops on errors like poll', async () => {
    const doc = fakeDocument()
    doc.visibilityState = 'hidden'
    const fail = vi.fn()
    const load = vi.fn(async () => {
      throw new Error('down')
    })
    pollVisible(load, () => true, fail, 10, doc)
    await flush()
    expect(load).toHaveBeenCalledTimes(1)
    expect(fail).toHaveBeenCalledTimes(1)
    doc.show('visible')
    await flush()
    expect(load).toHaveBeenCalledTimes(1)
  })

  it('works without a document', async () => {
    const load = vi.fn(async () => 1)
    const stop = pollVisible(load, () => false, vi.fn(), 10, undefined)
    await flush()
    expect(load).toHaveBeenCalledTimes(1)
    stop()
  })
})
