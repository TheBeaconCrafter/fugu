import { describe, expect, it } from 'vitest'
import { actionOptions, auditActor, auditDetails, auditQuery, auditTarget } from './auditLog.js'

describe('auditQuery', () => {
  it.each([
    [{}, { page: 1, limit: 25 }],
    [{ action: 'user.*', result: 'failed', page: 2 }, { page: 2, limit: 25, action: 'user.*', success: false }],
    [{ result: 'success' }, { page: 1, limit: 25, success: true }],
    [{ search: '192.0.2.4' }, { page: 1, limit: 25, ip: '192.0.2.4' }],
    [{ search: '2001:db8::1' }, { page: 1, limit: 25, ip: '2001:db8::1' }],
    [{ search: 'alice' }, { page: 1, limit: 25 }]
  ])('%o', (state, want) => expect(auditQuery(state)).toEqual(want))
})

describe('auditActor', () => {
  const t = k => k.split('.').pop()
  it.each([
    [{ actorType: 'system' }, 'System'],
    [{ actorType: 'anonymous' }, 'Anonymous'],
    [{ actorType: 'user', actorName: 'admin', actorId: 1 }, 'admin'],
    [{ actorType: 'client', actorClientId: 'abc' }, 'abc'],
    [{ actorType: 'user', actorId: 7 }, '#7'],
    [{ actorType: 'user' }, 'Anonymous'],
    [null, '']
  ])('%o', (entry, want) => expect(auditActor(entry, t)).toBe(want))
})

describe('auditTarget', () => {
  it.each([
    [{ targetType: 'user', targetName: 'alice', targetId: '4' }, 'user alice'],
    [{ targetType: 'server', targetId: 'ab12cd34' }, 'server ab12cd34'],
    [{ targetType: 'settings' }, 'settings'],
    [{}, '']
  ])('%o', (entry, want) => expect(auditTarget(entry)).toBe(want))
})

describe('actionOptions', () => {
  it('sorts, dedupes and adds family prefixes', () => {
    expect(actionOptions(['user.update', 'auth.login', 'user.create', 'user.update', '', null]).map(o => o.value))
      .toEqual(['auth.login', 'user.*', 'user.create', 'user.update'])
  })
})

describe('auditDetails', () => {
  it('summarises and truncates', () => {
    expect(auditDetails({ from: 'active', to: 'suspended', reason: '' })).toBe('from: active, to: suspended')
    expect(auditDetails({ keys: ['a', 'b'] })).toBe('keys: ["a","b"]')
    expect(auditDetails({ a: 'x'.repeat(200) }, 10)).toHaveLength(10)
    expect(auditDetails(null)).toBe('')
  })
})
