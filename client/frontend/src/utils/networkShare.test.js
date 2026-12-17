import { describe, expect, it } from 'vitest'
import { SHARE_ROLES, shareRequest } from './networkShare'

const now = Date.UTC(2026, 11, 17, 12)
const iso = (ms) => new Date(ms).toISOString()

describe('shareRequest', () => {
  it('refuses unusable input', () => {
    expect(shareRequest({ email: 'nope', role: 'play', duration: '1d' })).toBeNull()
    expect(shareRequest({ email: 'a@b.c', role: 'owner', duration: '1d' })).toBeNull()
    expect(shareRequest({ email: 'a@b.c', role: 'play', duration: 'forever' })).toBeNull()
  })
  it('gives access until the teardown without an end', () => {
    expect(shareRequest({ email: ' a@b.c ', role: 'view', duration: 'teardown' }, { now })).toEqual({ email: 'a@b.c', scopes: SHARE_ROLES.view })
  })
  it('ends the access after the chosen days', () => {
    expect(shareRequest({ email: 'a@b.c', role: 'play', duration: '1d' }, { now }).expiresAt).toBe(iso(now + 86400e3))
  })
  it('needs no end when the server goes first', () => {
    const body = shareRequest({ email: 'a@b.c', role: 'play', duration: '7d' }, { now, expiresAt: iso(now + 3600e3) })
    expect(body.expiresAt).toBeUndefined()
    expect(shareRequest({ email: 'a@b.c', role: 'play', duration: '1d' }, { now, expiresAt: iso(now + 3 * 86400e3) }).expiresAt).toBe(iso(now + 86400e3))
  })
  it('builds roles on each other', () => {
    for (const s of SHARE_ROLES.view) expect(SHARE_ROLES.play).toContain(s)
    for (const s of SHARE_ROLES.play) expect(SHARE_ROLES.manage).toContain(s)
    expect(SHARE_ROLES.manage).not.toContain('server.users.edit')
    expect(SHARE_ROLES.manage).not.toContain('server.delete')
  })
})
