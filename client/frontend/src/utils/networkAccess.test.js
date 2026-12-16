import { describe, expect, it } from 'vitest'
import { accessRows, isEdited, accessBatch, resetRow, proxyHealth, errorCause } from './networkAccess'

const entries = [
  { name: 'lobby', rule: 'always-allowed' },
  { name: 'survival', rule: 'permission', permission: 'beaconlabs.server.survival', groups: ['vip'], groupsKnown: true },
  { name: 'build', rule: 'default' }
]

describe('access rows', () => {
  it('starts unedited and notices changes', () => {
    const rows = accessRows(entries)
    expect(rows.map((r) => r.rule)).toEqual(['open', 'permission', 'default'])
    expect(rows.some(isEdited)).toBe(false)
    rows[1].groups.push('staff')
    expect(isEdited(rows[1])).toBe(true)
    rows[1].groups.pop()
    expect(isEdited(rows[1])).toBe(false)
  })

  it('collects every edited row into one request', () => {
    const rows = accessRows(entries)
    expect(accessBatch(rows)).toBe(null)
    rows[0].rule = 'permission'
    rows[0].override = ' lobby.join '
    rows[1].groups = ['vip', 'staff']
    expect(accessBatch(rows)).toEqual({
      entries: [
        { name: 'lobby', mode: 'permission', permission: 'lobby.join' },
        { name: 'survival', mode: 'permission', exactGroups: true, groups: ['vip', 'staff'] }
      ]
    })
  })

  it('resets a row', () => {
    const rows = accessRows(entries)
    rows[2].rule = 'open'
    resetRow(rows[2])
    expect(rows[2].rule).toBe('default')
    expect(isEdited(rows[2])).toBe(false)
  })
})

describe('proxyHealth', () => {
  it('ranks errors, stopped proxies and unreadable storage', () => {
    expect(proxyHealth({ error: 'x', luckperms: 'mariadb', luckpermsReadable: false })).toEqual({ level: 'error', key: 'lpUnreadable' })
    expect(proxyHealth({ error: 'x' })).toEqual({ level: 'error', key: 'proxyError' })
    expect(proxyHealth({ running: false })).toEqual({ level: 'warn', key: 'stoppedProxy' })
    expect(proxyHealth({ running: true, luckperms: 'h2' })).toEqual({ level: 'warn', key: 'lpUnreadable' })
    expect(proxyHealth({ running: true, guardDefault: 'BLOCK' })).toEqual({ level: 'ok', key: 'blockDefault' })
    expect(proxyHealth({ running: true, guardDefault: 'ALLOW' })).toEqual({ level: 'ok', key: 'allowDefault' })
  })
})

describe('errorCause', () => {
  it('keeps the last clause without the hint in brackets', () => {
    expect(errorCause('could not read LuckPerms groups: dial tcp 1.2.3.4:3306: i/o timeout (are the LuckPerms tables there?)')).toBe('i/o timeout')
    expect(errorCause('plain')).toBe('plain')
  })
})
