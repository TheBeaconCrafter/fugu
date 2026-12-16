import { describe, expect, it } from 'vitest'
import {
  ACCOUNT_SECTIONS,
  accountSections,
  activeSectionId,
  groupAccountSections,
  normalizeSidebarMode,
  SERVER_SECTIONS,
  serverSections,
  sidebarContextFor
} from './contextNav'

const scopes = list => s => list.indexOf(s) !== -1

describe('normalizeSidebarMode', () => {
  it.each([
    ['contextual', 'contextual'],
    ['classic', 'classic'],
    [undefined, 'contextual'],
    ['', 'contextual'],
    ['CLASSIC', 'contextual'],
    [null, 'contextual']
  ])('%s -> %s', (input, expected) => {
    expect(normalizeSidebarMode(input)).toBe(expected)
  })
})

describe('sidebarContextFor', () => {
  it.each([
    [{ name: 'ServerView' }, 'contextual', 'server'],
    [{ name: 'Self' }, 'contextual', 'account'],
    [{ name: 'ServerList' }, 'contextual', 'main'],
    [{ name: 'NodeView' }, 'contextual', 'main'],
    [{ name: 'ServerView' }, 'classic', 'main'],
    [{ name: 'Self' }, 'classic', 'main'],
    [{ name: 'ServerView' }, undefined, 'server'],
    [undefined, 'contextual', 'main']
  ])('%o in %s mode -> %s', (route, mode, expected) => {
    expect(sidebarContextFor(route, mode)).toBe(expected)
  })
})

describe('serverSections', () => {
  it('shows every enabled section to a user with all scopes', () => {
    expect(serverSections(() => true).map(s => s.id))
      .toEqual(['console', 'files', 'stats', 'backups', 'settings', 'users', 'sftp', 'admin'])
  })

  it('shows the software section only for eligible servers', () => {
    expect(serverSections(() => true, { software: true }).map(s => s.id))
      .toEqual(['console', 'files', 'stats', 'backups', 'software', 'settings', 'users', 'sftp', 'admin'])
    expect(serverSections(scopes(['server.software.view']), { software: true }).map(s => s.id)).toEqual(['software'])
    expect(serverSections(scopes(['server.console']), { software: true }).map(s => s.id)).toEqual(['console'])
    expect(serverSections(scopes(['server.software.view']), null)).toEqual([])
  })

  it('never shows the disabled tasks section', () => {
    expect(serverSections(() => true).find(s => s.id === 'tasks')).toBeUndefined()
  })

  it.each([
    [['server.console'], ['console']],
    [['server.console.send'], ['console']],
    [['server.files.view', 'server.sftp'], ['files', 'sftp']],
    [['server.flags.view'], ['settings']],
    [['server.data.view'], ['settings']],
    [['server.delete'], ['admin']],
    [['server.definition.view'], ['admin']],
    [['server.backup.view', 'server.users.view', 'server.stats'], ['stats', 'backups', 'users']],
    [[], []]
  ])('scopes %o -> %o', (granted, expected) => {
    expect(serverSections(scopes(granted)).map(s => s.id)).toEqual(expected)
  })

  it('does not leak the visibility predicate', () => {
    for (const s of serverSections(() => true)) expect(s.visible).toBeUndefined()
  })

  it('treats a missing scope check as no access', () => {
    expect(serverSections(undefined)).toEqual([])
  })

  it('has unique ids and hotkeys', () => {
    const ids = SERVER_SECTIONS.map(s => s.id)
    const keys = SERVER_SECTIONS.map(s => s.hotkey)
    expect(new Set(ids).size).toBe(ids.length)
    expect(new Set(keys).size).toBe(keys.length)
  })
})

describe('accountSections', () => {
  it('shows the personal sections to everyone who can log in', () => {
    expect(accountSections(scopes([])).map(s => s.id))
      .toEqual(['account', 'preferences', 'appearance', 'console', 'notifications'])
  })

  it('adds sessions with login, matching the tab on the account page', () => {
    expect(accountSections(scopes(['login'])).map(s => s.id)).toContain('sessions')
    expect(accountSections(scopes([])).map(s => s.id)).not.toContain('sessions')
  })

  it('adds password and security with self.edit, oauth with self.clients', () => {
    expect(accountSections(scopes(['self.edit'])).map(s => s.id)).toContain('security')
    expect(accountSections(scopes(['self.edit'])).map(s => s.id)).not.toContain('oauth')
    expect(accountSections(scopes(['self.clients'])).map(s => s.id)).toEqual([
      'account', 'preferences', 'appearance', 'console', 'notifications', 'oauth'
    ])
  })

  it('keeps the ids the old account page used for its anchors', () => {
    const ids = ACCOUNT_SECTIONS.map(s => s.id)
    for (const old of ['preferences', 'account', 'changepassword', 'security', 'oauth']) {
      expect(ids).toContain(old)
    }
  })

  it('groups personal before security and drops empty groups', () => {
    const all = groupAccountSections(accountSections(() => true))
    expect(all.map(g => g.id)).toEqual(['personal', 'security'])
    expect(all[1].sections.map(s => s.id)).toEqual(['changepassword', 'security', 'sessions', 'oauth'])
    expect(groupAccountSections(accountSections(scopes([]))).map(g => g.id)).toEqual(['personal'])
  })
})

describe('activeSectionId', () => {
  const sections = [{ id: 'console' }, { id: 'files' }]
  it.each([
    ['#files', 'files'],
    ['files', 'files'],
    ['#console', 'console'],
    ['', 'console'],
    ['#nope', 'console'],
    [undefined, 'console']
  ])('%s -> %s', (hash, expected) => {
    expect(activeSectionId(hash, sections)).toBe(expected)
  })

  it('returns an empty id without sections', () => {
    expect(activeSectionId('#files', [])).toBe('')
    expect(activeSectionId('#files', undefined)).toBe('')
  })
})
