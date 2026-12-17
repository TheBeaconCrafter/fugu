import { describe, expect, it } from 'vitest'
import { ACCESS_CHOICES, accessChoices, accessEnd, accessRequest, endsSoon, localInputValue } from './serverAccess'

const now = Date.UTC(2026, 11, 17, 12, 0, 0)
const iso = (ms) => new Date(ms).toISOString()

describe('accessEnd', () => {
  it('turns a duration into an end', () => {
    expect(accessEnd('1h', '', { now })).toBe(iso(now + 3600e3))
    expect(accessEnd('7d', '', { now })).toBe(iso(now + 7 * 86400e3))
  })
  it('has no end for permanent access', () => {
    expect(accessEnd('permanent', '', { now })).toBeNull()
  })
  it('takes a future custom date only', () => {
    expect(accessEnd('custom', iso(now + 5000), { now })).toBe(iso(now + 5000))
    expect(accessEnd('custom', iso(now - 5000), { now })).toBeUndefined()
    expect(accessEnd('custom', '', { now })).toBeUndefined()
    expect(accessEnd('nonsense', '', { now })).toBeUndefined()
  })
  it('never outlasts the viewer’s own access', () => {
    const own = iso(now + 86400e3 / 2)
    expect(accessEnd('7d', '', { now, own })).toBe(own)
    expect(accessEnd('permanent', '', { now, own })).toBe(own)
    expect(accessEnd('1h', '', { now, own })).toBe(iso(now + 3600e3))
  })
})

describe('accessChoices', () => {
  it('offers everything with permanent access', () => {
    expect(accessChoices(null, now)).toEqual(ACCESS_CHOICES)
  })
  it('leaves out what would outlast the viewer’s own access', () => {
    expect(accessChoices(iso(now + 2 * 86400e3), now)).toEqual(['1h', '1d', 'custom'])
  })
})

describe('accessRequest', () => {
  it('asks for permanent access, an end or neither', () => {
    expect(accessRequest('a@b.c', ['server.view'], null)).toEqual({ email: 'a@b.c', scopes: ['server.view'], permanent: true })
    expect(accessRequest('a@b.c', ['server.view'], 'X')).toEqual({ email: 'a@b.c', scopes: ['server.view'], expiresAt: 'X' })
    expect(accessRequest('a@b.c', undefined)).toEqual({ email: 'a@b.c', scopes: [] })
  })
})

describe('helpers', () => {
  it('formats a local date-time input value', () => {
    const d = new Date(2026, 0, 2, 3, 4)
    expect(localInputValue(d)).toBe('2026-01-02T03:04')
    expect(localInputValue('nope')).toBe('')
  })
  it('flags access that ends within a day', () => {
    expect(endsSoon(iso(now + 3600e3), now)).toBe(true)
    expect(endsSoon(iso(now + 3 * 86400e3), now)).toBe(false)
    expect(endsSoon(null, now)).toBe(false)
  })
})
