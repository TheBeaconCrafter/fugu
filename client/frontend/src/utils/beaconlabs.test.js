import { describe, expect, it } from 'vitest'
import {
  buildAction, cleanParams, describeError, diffWords, errorKind, filterLogEntries, formatDuration, formatHours,
  isFeatureVisible, isUUID, isValidDuration, isValidIPv4, isValidPlayer, isValidText, levelRank, levelTone,
  mergeLogEntries, metricRows, normalizeWords, pageInfo, playerLabel, punishmentState, remaining, serverGuardRules,
  setupState, stripAnsi, tabOrDefault, visibleTabs
} from './beaconlabs'

describe('setupState', () => {
  it.each([
    [undefined, 'disabled', []],
    [{ enabled: false, proxyConfigured: true, dbConfigured: true }, 'disabled', []],
    [{ enabled: true, proxyConfigured: false, dbConfigured: false }, 'setup', ['proxy', 'database']],
    [{ enabled: true, proxyConfigured: true, dbConfigured: false }, 'setup', ['database']],
    [{ enabled: true, proxyConfigured: false, dbConfigured: true }, 'setup', ['proxy']],
    [{ enabled: true, proxyConfigured: true, dbConfigured: true }, 'ready', []]
  ])('%j', (status, state, missing) => {
    expect(setupState(status)).toEqual({ state, missing })
  })
})

describe('isFeatureVisible', () => {
  it.each([
    [{}, {}, true],
    [undefined, {}, true],
    [{ feature: 'beaconlabs' }, { beaconlabs: false }, false],
    [{ feature: 'beaconlabs' }, { beaconlabs: true }, true],
    [{ feature: 'beaconlabs' }, undefined, false]
  ])('%j %j', (meta, flags, expected) => {
    expect(isFeatureVisible(meta, flags)).toBe(expected)
  })
})

describe('visibleTabs', () => {
  it('keeps all tabs without table info', () => {
    expect(visibleTabs(undefined)).toContain('antiabuse')
    expect(visibleTabs({})).toHaveLength(9)
  })
  it('hides tabs whose table is missing', () => {
    const tabs = visibleTabs({ antibot_ip_cache: false, legal_acceptance: false, punishments: true })
    expect(tabs).not.toContain('antiabuse')
    expect(tabs).not.toContain('legal')
    expect(tabs).toContain('punishments')
    expect(tabs[0]).toBe('overview')
  })
  it('tabOrDefault', () => {
    expect(tabOrDefault('logs', ['overview', 'logs'])).toBe('logs')
    expect(tabOrDefault('legal', ['overview', 'logs'])).toBe('overview')
    expect(tabOrDefault(undefined, [])).toBe('overview')
  })
})

describe('errors', () => {
  it('describeError', () => {
    expect(describeError({ response: { status: 409, data: { error: { code: 'ErrBeaconLabsDisabled', msg: 'off' } } } }))
      .toEqual({ status: 409, code: 'ErrBeaconLabsDisabled', msg: 'off' })
    expect(describeError({ response: { status: 500, data: '' } })).toEqual({ status: 500, code: 'ErrUnknownError', msg: '' })
    expect(describeError(new Error('net'))).toEqual({ status: 0, code: 'ErrNetwork', msg: '' })
  })
  it.each([
    [{ status: 409, code: 'ErrBeaconLabsDisabled' }, 'setup'],
    [{ status: 409, code: 'ErrBeaconLabsDatabaseNotConfigured' }, 'setup'],
    [{ status: 409, code: 'ErrBeaconLabsNoProxyServer' }, 'setup'],
    [{ status: 404, code: 'ErrBeaconLabsTableMissing' }, 'missing'],
    [{ status: 403, code: 'ErrBeaconLabsReadOnly' }, 'readonly'],
    [{ status: 403, code: 'ErrScopeMissing' }, 'forbidden'],
    [{ status: 400, code: 'ErrBeaconLabsInvalidYAML' }, 'invalid'],
    [{ status: 404, code: 'ErrBeaconLabsNotFound' }, 'notfound'],
    [{ status: 502, code: 'ErrBeaconLabsDaemon' }, 'down'],
    [undefined, 'down']
  ])('errorKind %j', (err, kind) => {
    expect(errorKind(err)).toBe(kind)
  })
  it('cleanParams drops empty values', () => {
    expect(cleanParams({ a: '', b: 0, c: null, d: 'x', e: false, f: true })).toEqual({ b: 0, d: 'x', f: true })
  })
})

describe('pageInfo', () => {
  it.each([
    [0, 50, 0, { page: 1, pages: 1, from: 0, to: 0, offset: 0, hasPrev: false, hasNext: false }],
    [120, 50, 0, { page: 1, pages: 3, from: 1, to: 50, offset: 0, hasPrev: false, hasNext: true }],
    [120, 50, 50, { page: 2, pages: 3, from: 51, to: 100, offset: 50, hasPrev: true, hasNext: true }],
    [120, 50, 100, { page: 3, pages: 3, from: 101, to: 120, offset: 100, hasPrev: true, hasNext: false }],
    [120, 50, 500, { page: 3, pages: 3, from: 101, to: 120, offset: 100, hasPrev: true, hasNext: false }],
    [10, 0, -5, { page: 1, pages: 1, from: 1, to: 10, offset: 0, hasPrev: false, hasNext: false }]
  ])('%i/%i/%i', (total, limit, offset, expected) => {
    expect(pageInfo(total, limit, offset)).toEqual(expected)
  })
})

describe('validation', () => {
  it.each([['Alice', true], ['a_b_9', true], ['.BedrockGuy', true], ['*Steve', true], ['', false], ['way_too_long_name_x', false], ['bad name', false], ['x;stop', false]])('player %s', (v, ok) => {
    expect(isValidPlayer(v)).toBe(ok)
  })
  it.each([['', true], ['permanent', true], ['30s', true], ['10m', true], ['2h', true], ['7d', true], ['1mo', true], ['1y', true], ['0d', false], ['7w', false], ['d7', false], ['1 d', false], [undefined, true]])('duration %s', (v, ok) => {
    expect(isValidDuration(v)).toBe(ok)
  })
  it.each([['1.2.3.4', true], ['255.255.255.255', true], ['256.1.1.1', false], ['01.2.3.4', false], ['1.2.3', false], ['::1', false], [5, false]])('ip %s', (v, ok) => {
    expect(isValidIPv4(v)).toBe(ok)
  })
  it('uuid', () => {
    expect(isUUID('0f9a8e00-1111-2222-3333-444455556666')).toBe(true)
    expect(isUUID('nope')).toBe(false)
  })
  it('text', () => {
    expect(isValidText('griefing')).toBe(true)
    expect(isValidText('')).toBe(true)
    expect(isValidText(' ', true)).toBe(false)
    expect(isValidText('a\nb')).toBe(false)
    expect(isValidText('x'.repeat(256))).toBe(false)
  })
})

describe('buildAction', () => {
  it.each([
    ['ban', { player: ' Alice ', duration: '7D', reason: 'griefing' }, { payload: { action: 'ban', player: 'Alice', duration: '7d', reason: 'griefing' } }],
    ['ban', { player: 'Alice', duration: 'permanent' }, { payload: { action: 'ban', player: 'Alice' } }],
    ['ban', { player: 'Alice', duration: '7w' }, { error: 'duration' }],
    ['mute', { player: 'bad name' }, { error: 'player' }],
    ['kick', { player: 'Bob', reason: 'afk' }, { payload: { action: 'kick', player: 'Bob', reason: 'afk' } }],
    ['warn', { player: 'Bob', reasonKey: '' }, { error: 'reasonKey' }],
    ['warn', { player: 'Bob', reasonKey: 'spam' }, { payload: { action: 'warn', player: 'Bob', reasonKey: 'spam' } }],
    ['broadcast', { reason: '' }, { error: 'reason' }],
    ['broadcast', { reason: 'Restart in 5 minutes' }, { payload: { action: 'broadcast', reason: 'Restart in 5 minutes' } }],
    ['send', { player: '*', server: 'lobby' }, { payload: { action: 'send', player: '*', server: 'lobby' } }],
    ['kick', { player: '*' }, { error: 'player' }],
    ['send', { player: 'Bob', server: 'lob by' }, { error: 'server' }],
    ['reportStatus', { reportId: '12', status: 'RESOLVED', reason: 'banned' }, { payload: { action: 'reportStatus', reportId: 12, status: 'RESOLVED', reason: 'banned' } }],
    ['reportStatus', { reportId: '12', status: 'DONE' }, { error: 'status' }],
    ['reportStatus', { reportId: 'x', status: 'OPEN' }, { error: 'reportId' }],
    ['antiAbuseBlacklist', { target: '1.2.3.4' }, { payload: { action: 'antiAbuseBlacklist', ip: '1.2.3.4', enabled: true } }],
    ['antiAbuseWhitelist', { target: 'Alice', enabled: false }, { payload: { action: 'antiAbuseWhitelist', player: 'Alice', enabled: false } }],
    ['screenClean', { target: '1.2.3' }, { error: 'target' }],
    ['antiAbuseMode', { mode: 'attack' }, { payload: { action: 'antiAbuseMode', mode: 'attack' } }],
    ['antiAbuseMode', { mode: 'panic' }, { error: 'mode' }],
    ['maintenance', { enabled: false, proxyServer: 'abcd' }, { payload: { action: 'maintenance', enabled: false, proxyServer: 'abcd' } }],
    ['reloadProxy', {}, { payload: { action: 'reloadProxy' } }],
    ['nuke', {}, { error: 'action' }]
  ])('%s %j', (action, form, expected) => {
    expect(buildAction(action, form)).toEqual(expected)
  })
})

describe('formatting', () => {
  it.each([[0, '0m'], [45000, '45s'], [60000, '1m'], [3723000, '1h 2m'], [3600000, '1h'], [90061000, '1d 1h'], [86400000 * 3, '3d']])('duration %i', (ms, s) => {
    expect(formatDuration(ms)).toBe(s)
  })
  it.each([[0, '0 h'], [5400000, '1.5 h'], [3600000 * 128.4, '128 h'], [3600000 * 1500, '1,500 h']])('hours %i', (ms, s) => {
    expect(formatHours(ms)).toBe(s)
  })
  it('playerLabel', () => {
    expect(playerLabel({ playerName: 'A' })).toBe('A')
    expect(playerLabel({ name: 'B', playerName: 'A' })).toBe('B')
    expect(playerLabel({ uuid: 'u' })).toBe('u')
    expect(playerLabel(null)).toBe('')
  })
})

describe('punishments', () => {
  const now = 1_000_000_000
  it.each([
    [{ type: 'kick', active: false }, 'issued'],
    [{ type: 'warn', active: true }, 'issued'],
    [{ type: 'ban', active: true, permanent: true }, 'permanent'],
    [{ type: 'mute', active: true, permanent: false, endTime: now + 1000 }, 'active'],
    [{ type: 'ban', active: false, storedActive: true, endTime: now - 1 }, 'expired'],
    [{ type: 'ban', active: false, storedActive: false, startTime: now - 10000, durationMs: 5000, endTime: now - 5000 }, 'expired'],
    [{ type: 'ban', active: false, storedActive: false, startTime: now - 10000, durationMs: 9000, endTime: now - 8000 }, 'revoked'],
    [{ type: 'ban', active: false, storedActive: false, permanent: true, endTime: now }, 'revoked']
  ])('%j', (p, state) => {
    expect(punishmentState(p, now)).toBe(state)
  })
  it('remaining', () => {
    expect(remaining({ active: true, permanent: true }, now)).toBe(Infinity)
    expect(remaining({ active: true, endTime: now + 500 }, now)).toBe(500)
    expect(remaining({ active: false, endTime: now + 500 }, now)).toBe(0)
  })
})

describe('logs', () => {
  it('levels', () => {
    expect(levelRank('warning')).toBe(3)
    expect(levelRank('SEVERE')).toBe(4)
    expect(levelRank('weird')).toBe(2)
    expect(levelTone('ERROR')).toBe('error')
    expect(levelTone('WARN')).toBe('warning')
    expect(levelTone('INFO')).toBe('')
    expect(levelTone('DEBUG')).toBe('subtle')
  })
  it('mergeLogEntries keeps the newest', () => {
    expect(mergeLogEntries([1, 2], [3, 4], 3)).toEqual([2, 3, 4])
    expect(mergeLogEntries(undefined, [1])).toEqual([1])
  })
  it('filterLogEntries', () => {
    const entries = [
      { level: 'INFO', logger: 'beaconlabsvelocity', message: 'Alice joined' },
      { level: 'WARN', logger: 'beaconlabsvelocity', message: 'Slow query' },
      { level: 'ERROR', logger: 'beaconlabsvelocity', message: 'DB down' }
    ]
    expect(filterLogEntries(entries, { level: 'WARN' })).toHaveLength(2)
    expect(filterLogEntries(entries, { search: 'alice' })).toHaveLength(1)
    expect(filterLogEntries(entries, {})).toHaveLength(3)
  })
  it('stripAnsi', () => {
    expect(stripAnsi('\u001b[32mBanned\u001b[0m Alice')).toBe('Banned Alice')
    expect(stripAnsi(null)).toBe('')
  })
})

describe('words', () => {
  it('normalizeWords', () => {
    expect(normalizeWords('foo\n Bar ,foo\n\nbar, baz')).toEqual(['foo', 'Bar', 'baz'])
    expect(normalizeWords(['a', 'A', ' b '])).toEqual(['a', 'b'])
  })
  it('diffWords', () => {
    expect(diffWords(['a', 'b'], ['B', 'c'])).toEqual({ added: ['c'], removed: ['a'] })
  })
})

describe('metricRows', () => {
  it('maps metrics and sums open reports', () => {
    const rows = metricRows({ players: 10, uniqueLogins24h: 3, newPlayers7d: 0, activeBans: 2, reports: { OPEN: 1, IN_PROGRESS: 2, RESOLVED: 9 } })
    expect(rows.map(r => r.key)).toEqual(['players', 'uniqueLogins24h', 'newPlayers7d', 'openReports', 'activeBans', 'activeMutes'])
    expect(rows.find(r => r.key === 'openReports').value).toBe(3)
    expect(rows.find(r => r.key === 'newPlayers7d').value).toBe(0)
    expect(rows.find(r => r.key === 'activeMutes').value).toBe(null)
  })
  it('handles nothing', () => {
    expect(metricRows(null)).toEqual([])
  })
})

describe('serverGuardRules', () => {
  it('parses servers.yml', () => {
    expect(serverGuardRules({ 'default-action': 'block', 'always-allowed': ['lobby'], servers: { survival: 'beaconlabs.server.survival', admin: null } }))
      .toEqual({ defaultAction: 'BLOCK', alwaysAllowed: ['lobby'], rules: [{ server: 'admin', permission: '' }, { server: 'survival', permission: 'beaconlabs.server.survival' }] })
  })
  it('defaults', () => {
    expect(serverGuardRules(undefined)).toEqual({ defaultAction: 'ALLOW', alwaysAllowed: [], rules: [] })
  })
})

describe('config lint', async () => {
  const { lintYaml, errorLine } = await import('./beaconlabs')
  it('finds tab indentation and empty files', () => {
    expect(lintYaml('a: 1\n\tb: 2\n  c: 3')).toEqual([{ line: 2, kind: 'tab' }])
    expect(lintYaml('  ')).toEqual([{ line: 0, kind: 'empty' }])
    expect(lintYaml('motd:\n  title: "<red>Hi</red>"')).toEqual([])
    expect(lintYaml('x'.repeat(1024 * 1024 + 1))).toEqual([{ line: 0, kind: 'tooLarge' }])
  })
  it('errorLine', () => {
    expect(errorLine('invalid YAML: yaml: line 12: did not find expected key')).toBe(12)
    expect(errorLine('nope')).toBe(0)
  })
})

describe('highlightParts', async () => {
  const { highlightParts } = await import('./beaconlabs')
  it.each([
    ['Alice was banned', '', [{ text: 'Alice was banned', hit: false }]],
    ['Alice was banned', 'BAN', [{ text: 'Alice was ', hit: false }, { text: 'ban', hit: true }, { text: 'ned', hit: false }]],
    ['aa', 'a', [{ text: 'a', hit: true }, { text: 'a', hit: true }]],
    [null, 'x', []]
  ])('%s / %s', (text, q, expected) => {
    expect(highlightParts(text, q)).toEqual(expected)
  })
})

describe('settingsChanges', async () => {
  const { settingsChanges } = await import('./beaconlabs')
  const saved = { enabled: false, readOnly: true, proxyServers: ['a1'], pluginDir: 'plugins/BeaconLabsVelocity', logFile: 'logs/latest.log', database: { host: 'db', port: 3306, name: 'beacon', user: 'beacon', tls: 'false', passwordSet: true } }
  const same = () => JSON.parse(JSON.stringify(saved))
  it('nothing changed', () => {
    expect(settingsChanges(saved, same())).toEqual({})
  })
  it('only changed fields', () => {
    const f = same()
    f.enabled = true
    f.proxyServers = ['a1', 'b2']
    f.database.port = '3307'
    f.database.host = 'mariadb'
    expect(settingsChanges(saved, f)).toEqual({ enabled: true, proxyServers: ['a1', 'b2'], database: { host: 'mariadb', port: 3307 } })
  })
  it('password is write-only', () => {
    expect(settingsChanges(saved, same(), 'secret')).toEqual({ database: { password: 'secret' } })
    expect(settingsChanges(saved, same(), '', true)).toEqual({ database: { clearPassword: true } })
    expect(settingsChanges(saved, same(), 'new', true)).toEqual({ database: { password: 'new' } })
  })
  it('works without saved settings', () => {
    expect(settingsChanges(null, { enabled: true, readOnly: false, proxyServers: [], database: {} })).toEqual({ enabled: true })
  })
})
