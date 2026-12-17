import { describe, expect, it } from 'vitest'
import {
  auditSubline,
  DEFAULT_USER_FILTERS,
  activeFilterCount,
  allowedBulkActions,
  auditActionGroup,
  auditActor,
  auditActorValue,
  auditDetailRows,
  auditFiltersFromQuery,
  auditFiltersToParams,
  auditFiltersToQuery,
  auditTarget,
  auditTargetPatch,
  auditTargetRoute,
  auditTargetTypeKey,
  auditTargetValue,
  auditWhoPatch,
  auditWhoValue,
  describeUserAgent,
  groupAuditActions,
  groupAuditTargets,
  groupGlobalScopes,
  isBlocked,
  nextSort,
  pageRange,
  randomPassword,
  scopeGroup,
  scopeKey,
  summarizeBulk,
  userFiltersFromQuery,
  userFiltersToParams,
  userFiltersToQuery,
  userStatus,
  usernameFromEmail
} from './users'

const NOW = Date.parse('2026-12-15T12:00:00Z')

describe('userFiltersFromQuery', () => {
  it('returns the defaults for an empty query', () => {
    expect(userFiltersFromQuery({})).toEqual({ ...DEFAULT_USER_FILTERS })
  })

  it.each([
    [{ status: 'suspended' }, { status: 'suspended' }],
    [{ status: 'bogus' }, { status: '' }],
    [{ role: '3' }, { role: '3' }],
    [{ role: 'x' }, { role: '' }],
    [{ admin: 'true' }, { admin: 'true' }],
    [{ admin: 'yes' }, { admin: '' }],
    [{ lastLogin: 'never' }, { lastLogin: 'never' }],
    [{ lastLogin: '1y' }, { lastLogin: 'any' }],
    [{ sort: 'lastLogin', order: 'desc' }, { sort: 'lastLogin', order: 'desc' }],
    [{ sort: 'password', order: 'sideways' }, { sort: 'id', order: 'asc' }],
    [{ page: '3', limit: '50' }, { page: 3, limit: 50 }],
    [{ page: '-1', limit: '7' }, { page: 1, limit: 20 }],
    [{ q: ['alice', 'bob'] }, { q: 'alice' }]
  ])('%j', (query, expected) => {
    expect(userFiltersFromQuery(query)).toMatchObject(expected)
  })
})

describe('userFiltersToQuery', () => {
  it('drops defaults and round trips', () => {
    const f = { ...DEFAULT_USER_FILTERS, q: 'al', status: 'locked', page: 2, order: 'desc' }
    const q = userFiltersToQuery(f)
    expect(q).toEqual({ q: 'al', status: 'locked', page: '2', order: 'desc' })
    expect(userFiltersFromQuery(q)).toEqual(f)
  })

  it('is empty for the defaults', () => {
    expect(userFiltersToQuery(DEFAULT_USER_FILTERS)).toEqual({})
  })
})

describe('activeFilterCount', () => {
  it.each([
    [{}, 0],
    [{ q: 'x', lastLogin: 'any' }, 0],
    [{ status: 'active', role: '1', admin: 'false', lastLogin: '7d' }, 4]
  ])('%j -> %i', (f, n) => {
    expect(activeFilterCount(f)).toBe(n)
  })
})

describe('userFiltersToParams', () => {
  it('maps the basic fields', () => {
    expect(userFiltersToParams({ ...DEFAULT_USER_FILTERS, q: '  al ', status: 'active', role: '2', admin: 'true' }, NOW)).toEqual({
      q: 'al', status: 'active', role: '2', admin: 'true', sort: 'id', order: 'asc', page: 1, limit: 20
    })
  })

  it.each([
    ['7d', { lastLoginAfter: '2026-12-08T12:00:00.000Z' }],
    ['30d', { lastLoginAfter: '2026-11-15T12:00:00.000Z' }],
    ['90d', { lastLoginAfter: '2026-09-16T12:00:00.000Z' }],
    ['older', { lastLoginBefore: '2026-09-16T12:00:00.000Z', neverLoggedIn: 'false' }],
    ['never', { neverLoggedIn: 'true' }]
  ])('last login %s', (lastLogin, expected) => {
    const p = userFiltersToParams({ ...DEFAULT_USER_FILTERS, lastLogin }, NOW)
    expect(p).toMatchObject(expected)
  })

  it('sends no date filter for any', () => {
    const p = userFiltersToParams({ ...DEFAULT_USER_FILTERS }, NOW)
    expect(p.lastLoginAfter).toBeUndefined()
    expect(p.lastLoginBefore).toBeUndefined()
    expect(p.neverLoggedIn).toBeUndefined()
    expect(p.q).toBeUndefined()
  })
})

describe('nextSort', () => {
  it.each([
    [{ sort: 'username', order: 'asc' }, 'username', { sort: 'username', order: 'desc' }],
    [{ sort: 'username', order: 'desc' }, 'username', { sort: 'username', order: 'asc' }],
    [{ sort: 'id', order: 'asc' }, 'email', { sort: 'email', order: 'asc' }],
    [{ sort: 'id', order: 'asc' }, 'lastLogin', { sort: 'lastLogin', order: 'desc' }],
    [{ sort: 'id', order: 'asc' }, 'createdAt', { sort: 'createdAt', order: 'desc' }]
  ])('%j + %s', (f, col, expected) => {
    expect(nextSort(f, col)).toEqual(expected)
  })
})

describe('userStatus', () => {
  it.each([
    [{}, 'active', 'success'],
    [{ status: 'active', statusReason: 'old' }, 'active', 'success'],
    [{ status: 'suspended', statusReason: 'spam' }, 'suspended', 'error'],
    [{ status: 'locked' }, 'locked', 'warning'],
    [{ status: 'locked', lockedUntil: '2026-12-15T12:10:00Z' }, 'lockedAuto', 'warning'],
    [{ status: 'locked', lockedUntil: '2026-12-15T11:50:00Z' }, 'active', 'success']
  ])('%j', (user, key, badge) => {
    const s = userStatus(user, NOW)
    expect(s.key).toBe(key)
    expect(s.badge).toBe(badge)
  })

  it('keeps the reason and until', () => {
    expect(userStatus({ status: 'suspended', statusReason: 'spam' }, NOW).reason).toBe('spam')
    expect(userStatus({ status: 'locked', lockedUntil: '2026-12-15T12:10:00Z' }, NOW).until.toISOString()).toBe('2026-12-15T12:10:00.000Z')
    expect(userStatus({ status: 'active', statusReason: 'x' }, NOW).reason).toBe('')
  })

  it('isBlocked', () => {
    expect(isBlocked({ status: 'active' }, NOW)).toBe(false)
    expect(isBlocked({ status: 'suspended' }, NOW)).toBe(true)
    expect(isBlocked({ status: 'locked', lockedUntil: '2026-12-15T11:00:00Z' }, NOW)).toBe(false)
  })
})

describe('pageRange', () => {
  it.each([
    [{ page: 1, pageSize: 20, total: 0 }, 0, { from: 0, to: 0, total: 0, page: 1, pages: 1 }],
    [{ page: 1, pageSize: 20, total: 45 }, 20, { from: 1, to: 20, total: 45, page: 1, pages: 3 }],
    [{ page: 3, pageSize: 20, total: 45 }, 5, { from: 41, to: 45, total: 45, page: 3, pages: 3 }],
    [{ page: 2, size: 50, total: 51 }, 1, { from: 51, to: 51, total: 51, page: 2, pages: 2 }],
    [undefined, 0, { from: 0, to: 0, total: 0, page: 1, pages: 1 }]
  ])('%j', (paging, shown, expected) => {
    expect(pageRange(paging, shown)).toEqual(expected)
  })
})

describe('summarizeBulk', () => {
  it('groups errors by code, most frequent first', () => {
    const s = summarizeBulk({
      results: [
        { id: 1, ok: false, error: { code: 'ErrCannotModifySelf' } },
        { id: 2, ok: true },
        { id: 3, ok: false, error: { code: 'ErrLastAdmin' } },
        { id: 4, ok: false, error: { code: 'ErrLastAdmin' } },
        { id: 5, ok: false }
      ],
      succeeded: 1,
      failed: 4
    })
    expect(s.succeeded).toBe(1)
    expect(s.failed).toBe(4)
    expect(s.errors[0]).toEqual({ code: 'ErrLastAdmin', ids: [3, 4] })
    expect(s.errors.map(e => e.code)).toContain('ErrUnknownError')
  })

  it('counts itself when totals are missing', () => {
    expect(summarizeBulk({ results: [{ id: 1, ok: true }, { id: 2, ok: true }] })).toEqual({ succeeded: 2, failed: 0, errors: [] })
    expect(summarizeBulk(null)).toEqual({ succeeded: 0, failed: 0, errors: [] })
  })
})

describe('allowedBulkActions', () => {
  it('needs users.info.view', () => {
    expect(allowedBulkActions(() => false)).toEqual([])
    expect(allowedBulkActions(s => s === 'users.status.edit')).toEqual([])
  })

  it('filters by the action scope', () => {
    const scopes = ['users.info.view', 'users.status.edit']
    expect(allowedBulkActions(s => scopes.includes(s)).map(a => a.action)).toEqual(['activate', 'suspend', 'lock'])
  })

  it('offers everything to a caller with every scope', () => {
    expect(allowedBulkActions(() => true).length).toBe(7)
  })
})

describe('describeUserAgent', () => {
  it.each([
    ['Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15', 'Safari on macOS'],
    ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36', 'Chrome on Windows'],
    ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36 Edg/120.0', 'Edge on Windows'],
    ['Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0', 'Firefox on Linux'],
    ['Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1', 'Safari on iOS'],
    ['Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36', 'Chrome on Android'],
    ['curl/8.4.0', 'curl'],
    ['Go-http-client/1.1', 'Go-http-client'],
    ['', ''],
    [undefined, ''],
    ['something odd', '']
  ])('%s', (ua, expected) => {
    expect(describeUserAgent(ua)).toBe(expected)
  })
})

describe('scopes', () => {
  it.each([
    ['admin', 'general'],
    ['self.edit', 'general'],
    ['status.view', 'general'],
    ['server.create', 'servers'],
    ['nodes.view', 'nodes'],
    ['users.status.edit', 'users'],
    ['templates.view', 'templates'],
    ['audit.view', 'audit'],
    ['automations.edit', 'automations'],
    ['backups.targets.view', 'backups'],
    ['beaconlabs.ips.view', 'beaconlabs'],
    ['network.servers.create', 'network'],
    ['backups.restic', 'backups'],
    ['weird', 'other']
  ])('scopeGroup %s', (scope, group) => {
    expect(scopeGroup(scope)).toBe(group)
  })

  it('groups global scopes in a fixed order and skips server scopes', () => {
    const groups = groupGlobalScopes([
      { value: 'users.info.view', forServer: false },
      { value: 'server.console', forServer: true },
      { value: 'login', forServer: false },
      { value: 'admin', forServer: false },
      { value: 'audit.view', forServer: false },
      { value: 'nodes.view', forServer: false },
      { value: 'server.create', forServer: false },
      'users.info.edit',
      'users.info.edit',
      { value: 'oauth2.auth', forServer: false },
      'panel'
    ])
    expect(groups.map(g => g.key)).toEqual(['general', 'servers', 'nodes', 'users', 'audit'])
    expect(groups[0].scopes).toEqual(['admin', 'login'])
    expect(groups[3].scopes).toEqual(['users.info.edit', 'users.info.view'])
  })

  it('scopeKey', () => {
    expect(scopeKey('users.info.view')).toBe('users-info-view')
  })
})

describe('audit filters', () => {
  it('reads and writes the route query', () => {
    const f = auditFiltersFromQuery({ action: 'user.*', actor: '4', success: 'false', range: '24h', page: '2', limit: '500' })
    expect(f).toMatchObject({ action: 'user.*', actor: '4', success: 'false', range: '24h', page: 2, limit: 100 })
    expect(auditFiltersToQuery(f)).toEqual({ action: 'user.*', actor: '4', success: 'false', range: '24h', page: '2', limit: '100' })
  })

  it.each([
    [{ action: 'drop table;' }, { action: '' }],
    [{ actor: 'admin' }, { actor: '' }],
    [{ success: 'maybe' }, { success: '' }],
    [{ range: '1y' }, { range: 'any' }]
  ])('rejects %j', (query, expected) => {
    expect(auditFiltersFromQuery(query)).toMatchObject(expected)
  })

  it('builds params with a since for a range', () => {
    const p = auditFiltersToParams({ ...auditFiltersFromQuery({}), action: 'auth.*', targetType: 'user', targetId: '3', range: '24h' }, NOW)
    expect(p).toEqual({ page: 1, limit: 50, action: 'auth.*', targetType: 'user', targetId: '3', since: '2026-12-14T12:00:00.000Z' })
  })

  it('builds params without empty values', () => {
    expect(auditFiltersToParams(auditFiltersFromQuery({}), NOW)).toEqual({ page: 1, limit: 50 })
  })
})

describe('audit entries', () => {
  it.each([
    ['user.status.change', 'user'],
    ['auth.login', 'auth'],
    ['settings', 'settings'],
    [undefined, '']
  ])('auditActionGroup %s', (a, g) => {
    expect(auditActionGroup(a)).toBe(g)
  })

  it('groups actions', () => {
    expect(groupAuditActions(['user.delete', 'auth.login', 'user.create', 'auth.login'])).toEqual([
      { group: 'auth', actions: ['auth.login'] },
      { group: 'user', actions: ['user.create', 'user.delete'] }
    ])
  })

  it('flattens details', () => {
    expect(auditDetailRows({ to: 'suspended', from: 'active', extra: { a: 1 }, none: null })).toEqual([
      ['extra', '{"a":1}'], ['from', 'active'], ['none', '-'], ['to', 'suspended']
    ])
    expect(auditDetailRows(null)).toEqual([])
  })

  it.each([
    [{ actorType: 'user', actorId: 1, actorName: 'admin' }, 'admin'],
    [{ actorType: 'user', actorId: 7 }, '#7'],
    [{ actorType: 'client', actorClientId: 'abc' }, 'abc'],
    [{ actorType: 'system' }, 'system'],
    [null, '']
  ])('auditActor %j', (e, expected) => {
    expect(auditActor(e)).toBe(expected)
  })

  it('auditTarget', () => {
    expect(auditTarget({ targetType: 'user', targetId: '4', targetName: 'alice' })).toBe('alice')
    expect(auditTarget({ targetType: 'server', targetId: 'ab12' })).toBe('ab12')
    expect(auditTarget({})).toBe('')
  })

  it.each([
    [{ targetType: 'user', targetId: '4' }, { name: 'UserView', params: { id: '4' } }],
    [{ targetType: 'server', targetId: 'ab12' }, { name: 'ServerView', params: { id: 'ab12' } }],
    [{ targetType: 'node', targetId: '1' }, { name: 'NodeView', params: { id: '1' } }],
    [{ targetType: 'user', targetId: 'x' }, null],
    [{ targetType: 'role', targetId: '1' }, null],
    [{ targetType: 'user' }, null]
  ])('auditTargetRoute %j', (e, expected) => {
    expect(auditTargetRoute(e)).toEqual(expected)
  })
})

describe('randomPassword', () => {
  it('has the requested length and only safe characters', () => {
    const p = randomPassword(40)
    expect(p).toHaveLength(40)
    expect(p).toMatch(/^[A-Za-z0-9_-]+$/)
  })

  it('uses the given random source', () => {
    const fake = { getRandomValues: a => a.fill(0) }
    expect(randomPassword(4, fake)).toBe('AAAA')
  })

  it('differs between calls', () => {
    expect(randomPassword()).not.toBe(randomPassword())
  })
})

describe('usernameFromEmail', () => {
  it.each([
    ['jo.doe@example.com', 'jo.doe'],
    ['al@example.com', 'al_user'],
    ['we!rd+tag@example.com', 'werdtag'],
    ['', ''],
    [undefined, '']
  ])('%s', (email, expected) => {
    expect(usernameFromEmail(email)).toBe(expected)
  })
})

describe('audit log: search, who and on what', () => {
  it('reads the search, actor type and client from the query', () => {
    const f = auditFiltersFromQuery({ q: 'x'.repeat(300), actorType: 'system', client: 'ci-bot' })
    expect(f.q).toHaveLength(200)
    expect(f.actorType).toBe('system')
    expect(f.client).toBe('ci-bot')
    expect(auditFiltersFromQuery({ actorType: 'robot' }).actorType).toBe('')
  })

  it('sends them to the API and keeps them in the URL', () => {
    const f = { ...auditFiltersFromQuery({}), q: '  op steve ', actorType: 'client', client: 'ci-bot' }
    expect(auditFiltersToParams(f, 0)).toEqual({ page: 1, limit: 50, q: 'op steve', actorType: 'client', client: 'ci-bot' })
    expect(auditFiltersToQuery(f)).toEqual({ q: '  op steve ', actorType: 'client', client: 'ci-bot' })
  })

  it.each([
    [{ actor: '7' }, 'user:7'],
    [{ client: 'ci-bot' }, 'client:ci-bot'],
    [{ actorType: 'system' }, 'system'],
    [{}, '']
  ])('who value of %o is %s', (f, v) => {
    expect(auditWhoValue({ actor: '', client: '', actorType: '', ...f })).toBe(v)
  })

  it.each([
    ['user:7', { actor: '7', actorType: '', client: '' }],
    ['client:ci-bot', { actor: '', actorType: '', client: 'ci-bot' }],
    ['anonymous', { actor: '', actorType: 'anonymous', client: '' }],
    ['', { actor: '', actorType: '', client: '' }],
    ['robot', { actor: '', actorType: '', client: '' }]
  ])('who value %s filters %o', (v, patch) => {
    expect(auditWhoPatch(v)).toEqual(patch)
  })

  it('gives each actor from the API a select value that round-trips', () => {
    const actors = [
      { type: 'user', id: 7, name: 'alice' },
      { type: 'client', id: 7, clientId: 'ci-bot', name: 'alice' },
      { type: 'system', name: '' },
      { type: 'anonymous', name: '' }
    ]
    for (const a of actors) {
      const v = auditActorValue(a)
      expect(auditWhoValue({ actor: '', client: '', actorType: '', ...auditWhoPatch(v) })).toBe(v)
    }
    expect(actors.map(auditActorValue)).toEqual(['user:7', 'client:ci-bot', 'system', 'anonymous'])
  })

  it('encodes one target or every target of a type', () => {
    expect(auditTargetValue({ targetType: 'server', targetId: 'ab12' })).toBe('server|ab12')
    expect(auditTargetValue({ targetType: 'server', targetId: '' })).toBe('server|')
    expect(auditTargetValue({ targetType: '', targetId: '' })).toBe('')
    expect(auditTargetPatch('server|ab12')).toEqual({ targetType: 'server', targetId: 'ab12' })
    expect(auditTargetPatch('network.blueprint|')).toEqual({ targetType: 'network.blueprint', targetId: '' })
    expect(auditTargetPatch('a|b|c')).toEqual({ targetType: 'a', targetId: 'b|c' })
    expect(auditTargetPatch('')).toEqual({ targetType: '', targetId: '' })
  })

  it('groups targets by type in arrival order', () => {
    const groups = groupAuditTargets([
      { type: 'server', id: 's2', name: 'B' },
      { type: 'server', id: 's1', name: 'A' },
      { type: 'user', id: '1', name: 'alice' },
      { type: 'user', id: '', name: 'nobody' },
      null
    ])
    expect(groups.map(g => [g.type, g.items.map(i => i.id)])).toEqual([['server', ['s2', 's1']], ['user', ['1']]])
  })

  it('uses underscores in target type keys', () => {
    expect(auditTargetTypeKey('backup.target')).toBe('users.audit.targetType.backup_target')
    expect(auditTargetTypeKey('server')).toBe('users.audit.targetType.server')
  })
})

describe('auditSubline', () => {
  it('joins who, what and when', () => {
    expect(auditSubline('admin', 'Survival', '1 minute ago')).toBe('admin · Survival · 1 minute ago')
  })
  it('drops a target that is the actor', () => {
    expect(auditSubline('admin', 'admin', 'now')).toBe('admin · now')
  })
  it('skips empty parts', () => {
    expect(auditSubline('', 'Survival', 'now')).toBe('Survival · now')
    expect(auditSubline('admin', '', '')).toBe('admin')
  })
})
