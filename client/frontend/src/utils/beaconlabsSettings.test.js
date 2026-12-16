import { describe, expect, it } from 'vitest'
import { applyImport, blChangeCount, blForm, blNeedsPassword, blPayload, proxyCandidates, tableSummary, validateBlForm } from './beaconlabsSettings.js'

const settings = {
  enabled: true, readOnly: true, proxyServers: ['a1b2c3d4'],
  pluginDir: 'plugins/BeaconLabsVelocity', logFile: 'logs/latest.log',
  database: { driver: 'mysql', host: 'db', port: 3306, name: 'beacon', user: 'beacon', tls: 'false', passwordSet: true }
}

describe('blForm', () => {
  it('flattens the settings', () => {
    expect(blForm(settings)).toEqual({
      enabled: true, readOnly: true, proxyServers: ['a1b2c3d4'], pluginDir: 'plugins/BeaconLabsVelocity', logFile: 'logs/latest.log',
      host: 'db', port: 3306, name: 'beacon', user: 'beacon', tls: 'false', passwordSet: true
    })
  })
  it('uses safe defaults', () => {
    expect(blForm(undefined)).toMatchObject({ enabled: false, readOnly: true, port: 3306, tls: 'false', proxyServers: [] })
    expect(blForm({ database: { tls: 'weird', port: 0 } })).toMatchObject({ tls: 'false', port: 3306 })
  })
})

describe('validateBlForm', () => {
  const f = blForm(settings)
  it.each([
    [f, {}],
    [{ ...f, port: 0 }, { port: 'Port' }],
    [{ ...f, port: '' }, { port: 'Port' }],
    [{ ...f, port: 70000 }, { port: 'Port' }],
    [{ ...f, pluginDir: '/etc' }, { pluginDir: 'RelativePath' }],
    [{ ...f, pluginDir: 'plugins/../../x' }, { pluginDir: 'RelativePath' }],
    [{ ...f, logFile: 'C:\\x.log' }, { logFile: 'RelativePath' }],
    [{ ...f, logFile: '' }, { logFile: 'RelativePath' }],
    [{ ...f, proxyServers: [] }, { proxyServers: 'ProxyRequired' }],
    [{ ...f, enabled: false, proxyServers: [] }, {}],
    [{ ...f, proxyServers: Array.from({ length: 33 }, (_, i) => 's' + i) }, { proxyServers: 'TooMany' }],
    [{ ...f, tls: 'maybe' }, { tls: 'Option' }]
  ])('%#', (form, want) => expect(validateBlForm(form)).toEqual(want))
})

describe('blPayload', () => {
  const initial = blForm(settings)
  it('is empty without changes', () => {
    expect(blPayload(initial, { ...initial })).toEqual({})
    expect(blChangeCount(initial, { ...initial })).toBe(0)
  })
  it('sends changed fields only, nested for the database', () => {
    const form = { ...initial, readOnly: false, port: '3307', host: ' db2 ', proxyServers: ['a1b2c3d4', 'e5f6'] }
    expect(blPayload(initial, form)).toEqual({ readOnly: false, proxyServers: ['a1b2c3d4', 'e5f6'], database: { host: 'db2', port: 3307 } })
    expect(blChangeCount(initial, form)).toBe(4)
  })
  it.each([
    [{ mode: 'set', value: 'pw' }, { database: { password: 'pw' } }],
    [{ mode: 'set', value: '' }, {}],
    [{ mode: 'clear' }, { database: { clearPassword: true } }]
  ])('password %o', (edit, want) => expect(blPayload(initial, { ...initial }, edit)).toEqual(want))
})

describe('tableSummary', () => {
  it('counts and lists missing tables', () => {
    expect(tableSummary({ punishments: true, reports: false, friends: false })).toEqual({ found: 1, total: 3, missing: ['friends', 'reports'] })
    expect(tableSummary(undefined)).toEqual({ found: 0, total: 0, missing: [] })
  })
})

describe('applyImport', () => {
  it('copies what was found and keeps the rest', () => {
    const f = blForm({})
    expect(applyImport(f, { host: 'mariadb', port: 3307, database: 'bl', username: 'velocity' })).toMatchObject({ host: 'mariadb', port: 3307, name: 'bl', user: 'velocity' })
    expect(applyImport({ ...f, host: 'keep' }, { host: '', port: 0 })).toMatchObject({ host: 'keep', port: 3306 })
    expect(applyImport(f, null)).toBe(f)
  })
})

describe('proxyCandidates', () => {
  const servers = [
    { id: 'b', name: 'Survival', type: 'minecraft-java', node: { name: 'LocalNode' } },
    { id: 'a', name: 'Lobby', type: 'paper' },
    { id: 'v', name: 'Network', type: 'velocity' }
  ]
  it('puts selected, then proxies, then the rest', () => {
    expect(proxyCandidates(servers, ['b']).map(s => s.id)).toEqual(['b', 'v', 'a'])
    expect(proxyCandidates(servers, [])[2]).toMatchObject({ id: 'b', node: 'LocalNode' })
  })
  it('keeps configured servers that no longer exist', () => {
    expect(proxyCandidates(servers, ['gone'])[0]).toEqual({ id: 'gone', name: 'gone', type: '', node: '', missing: true })
  })
})

describe('blNeedsPassword', () => {
  const initial = blForm({ ...settings, database: { ...settings.database, tls: 'true' } })
  it.each([
    [{}, null, false],
    [{ name: 'other', user: 'u' }, null, false],
    [{ host: 'DB' }, null, false],
    [{ host: 'attacker.example' }, null, true],
    [{ port: 13306 }, null, true],
    [{ tls: 'skip-verify' }, null, true],
    [{ tls: 'false' }, null, true],
    [{ host: 'attacker.example' }, { mode: 'set', value: '' }, true],
    [{ host: 'attacker.example' }, { mode: 'set', value: 'pw' }, false],
    [{ host: 'attacker.example' }, { mode: 'clear' }, false]
  ])('%o %o -> %s', (change, edit, want) => {
    expect(blNeedsPassword(initial, { ...initial, ...change }, edit)).toBe(want)
    expect(validateBlForm({ ...initial, ...change }, initial, edit).password === 'PasswordAgain').toBe(want)
  })
  it('skip-verify and preferred rank the same', () => {
    const sv = blForm({ ...settings, database: { ...settings.database, tls: 'skip-verify' } })
    expect(blNeedsPassword(sv, { ...sv, tls: 'preferred' })).toBe(false)
  })
  it('does not ask without a stored password or host', () => {
    expect(blNeedsPassword({ ...initial, passwordSet: false }, { ...initial, host: 'x' })).toBe(false)
    expect(blNeedsPassword({ ...initial, host: '' }, { ...initial, host: 'x' })).toBe(false)
  })
})
