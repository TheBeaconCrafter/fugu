import { describe, expect, it } from 'vitest'
import {
  isPinned,
  missingSecrets,
  parseSpec,
  pickableServers,
  pluginAutoUpdate,
  pluginLabel,
  setPluginAutoUpdate,
  setSpecAutoUpdate,
  waitingCounts,
  waitingItems
} from './networkAutoUpdate'

describe('parseSpec', () => {
  it('answers objects only', () => {
    expect(parseSpec('{"a":1}')).toEqual({ a: 1 })
    expect(parseSpec('[1]')).toBeNull()
    expect(parseSpec('null')).toBeNull()
    expect(parseSpec('{')).toBeNull()
  })
})

describe('pluginAutoUpdate', () => {
  const on = { autoUpdate: { enabled: true, plugins: true } }
  it('follows the blueprint default for unpinned catalog plugins', () => {
    expect(pluginAutoUpdate(on, { source: 'modrinth', id: 'luckperms' })).toEqual({
      tracked: true,
      explicit: false,
      locked: false,
      reason: null
    })
    expect(pluginAutoUpdate({}, { source: 'hangar', id: 'x', version: 'latest' }).tracked).toBe(false)
  })
  it('lets the plugin override the default', () => {
    expect(pluginAutoUpdate(on, { source: 'github', id: 'a/b', autoUpdate: false })).toMatchObject({
      tracked: false,
      explicit: true
    })
    expect(pluginAutoUpdate({}, { source: 'modrinth', id: 'x', autoUpdate: true }).tracked).toBe(true)
  })
  it('never tracks pinned plugins by default and locks them off', () => {
    expect(pluginAutoUpdate(on, { source: 'modrinth', id: 'we', version: '7.3.10' })).toEqual({
      tracked: false,
      explicit: false,
      locked: true,
      reason: 'pinned'
    })
  })
  it('explains why copy and file plugins cannot update', () => {
    expect(pluginAutoUpdate(on, { source: 'copy', from: 'lobby', file: 'plugins/Foo.jar' })).toMatchObject({
      tracked: false,
      locked: true,
      reason: 'copy'
    })
    expect(pluginAutoUpdate(on, { source: 'url', url: 'https://x/y.jar', autoUpdate: true })).toMatchObject({
      tracked: false,
      reason: 'file'
    })
    expect(pluginAutoUpdate(on, { source: 'artifact', sha256: 'abc' }).reason).toBe('file')
  })
})

describe('setSpecAutoUpdate', () => {
  it('adds, changes and drops the block', () => {
    const spec = {}
    setSpecAutoUpdate(spec, 'enabled', true)
    expect(spec.autoUpdate).toEqual({ enabled: true, plugins: false })
    setSpecAutoUpdate(spec, 'plugins', true)
    expect(spec.autoUpdate).toEqual({ enabled: true, plugins: true })
    setSpecAutoUpdate(spec, 'enabled', false)
    setSpecAutoUpdate(spec, 'plugins', false)
    expect('autoUpdate' in spec).toBe(false)
  })
})

describe('setPluginAutoUpdate', () => {
  it('stores only values that differ from the default', () => {
    const spec = { autoUpdate: { enabled: true, plugins: true }, plugins: [{ source: 'modrinth', id: 'a' }] }
    expect(setPluginAutoUpdate(spec, 0, false)).toBe(true)
    expect(spec.plugins[0].autoUpdate).toBe(false)
    expect(setPluginAutoUpdate(spec, 0, true)).toBe(true)
    expect('autoUpdate' in spec.plugins[0]).toBe(false)
  })
  it('stores true when the default is off', () => {
    const spec = { plugins: [{ source: 'hangar', id: 'a' }] }
    setPluginAutoUpdate(spec, 0, true)
    expect(spec.plugins[0].autoUpdate).toBe(true)
  })
  it('refuses pinned, copy and missing plugins', () => {
    const spec = {
      autoUpdate: { plugins: true },
      plugins: [
        { source: 'modrinth', id: 'a', version: '1.0' },
        { source: 'copy', file: 'x.jar' }
      ]
    }
    expect(setPluginAutoUpdate(spec, 0, true)).toBe(false)
    expect(setPluginAutoUpdate(spec, 1, true)).toBe(false)
    expect(setPluginAutoUpdate(spec, 5, true)).toBe(false)
    // switching a pinned plugin off is allowed and equals its default
    expect(setPluginAutoUpdate(spec, 0, false)).toBe(true)
    expect('autoUpdate' in spec.plugins[0]).toBe(false)
  })
})

describe('isPinned and pluginLabel', () => {
  it('works on every source', () => {
    expect(isPinned({ version: '' })).toBe(false)
    expect(isPinned({ version: 'latest' })).toBe(false)
    expect(isPinned({ version: '2' })).toBe(true)
    expect(pluginLabel({ name: 'LP', id: 'luckperms' })).toBe('LP')
    expect(pluginLabel({ id: 'luckperms' })).toBe('luckperms')
    expect(pluginLabel({ file: 'plugins/Foo.jar' })).toBe('Foo.jar')
    expect(pluginLabel({ url: 'https://x/y/Bar.jar' })).toBe('Bar.jar')
    expect(pluginLabel({ sha256: '0123456789abcdef' })).toBe('0123456789ab')
  })
})

describe('waiting items', () => {
  const pending = [
    { name: 'b', plugin: 'X', status: 'held' },
    { name: 'a', plugin: 'Y', status: 'pending' },
    { name: 'c', plugin: 'Z', status: 'staged' },
    { name: 'a', plugin: 'A', status: 'pending' }
  ]
  it('sorts staged, pending, held', () => {
    expect(waitingItems(pending).map((i) => i.plugin)).toEqual(['Z', 'A', 'Y', 'X'])
    expect(waitingItems(null)).toEqual([])
  })
  it('counts per status', () => {
    expect(waitingCounts(pending)).toEqual({ held: 1, pending: 2, staged: 1 })
  })
})

describe('missingSecrets', () => {
  it('lists unset secrets', () => {
    const t = { secrets: ['a', 'b'] }
    expect(missingSecrets(t, [{ name: 'a' }])).toEqual(['b'])
    expect(missingSecrets({}, [])).toEqual([])
    expect(missingSecrets(t, null)).toEqual(['a', 'b'])
  })
})

describe('pickableServers', () => {
  const servers = [
    { id: '2', name: 'lobby', node: { name: 'nc1' } },
    { id: '1', name: 'Bungee', node: { name: 'nc2' } },
    { id: '3', name: 'survival' }
  ]
  it('hides excluded servers and sorts by name', () => {
    expect(pickableServers(servers, [{ serverId: '3' }]).map((s) => s.id)).toEqual(['1', '2'])
  })
  it('searches name, id and node', () => {
    expect(pickableServers(servers, [], 'bung').map((s) => s.id)).toEqual(['1'])
    expect(pickableServers(servers, [], 'nc1').map((s) => s.id)).toEqual(['2'])
    expect(pickableServers(servers, [], ' 3 ').map((s) => s.id)).toEqual(['3'])
  })
})
