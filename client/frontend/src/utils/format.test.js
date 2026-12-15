import { describe, expect, it } from 'vitest'
import { clamp, formatBytes, formatCount, formatDateTime, formatPercent, formatRelativeTime, normalizeLocale, serverAddress, setDateTimePrefs } from './format'

describe('formatBytes', () => {
  it.each([
    [0, '0 B'],
    [undefined, '0 B'],
    [-5, '0 B'],
    ['abc', '0 B'],
    [512, '512 B'],
    [1024, '1 KiB'],
    [1536, '1.5 KiB'],
    [1048576, '1 MiB'],
    [5 * 1024 ** 3, '5 GiB'],
    [1024 ** 4 * 2.25, '2.25 TiB'],
    [1024 ** 6, '1,024 PiB']
  ])('%s -> %s', (input, expected) => {
    expect(formatBytes(input)).toBe(expected)
  })

  it('uses the locale decimal separator', () => {
    expect(formatBytes(1536, 'de_DE')).toBe('1,5 KiB')
  })

  it('falls back on invalid locales', () => {
    expect(formatBytes(2048, 'not a locale!!')).toBe('2 KiB')
  })
})

describe('formatPercent', () => {
  it.each([
    [0, '0 %'],
    [12.345, '12.3 %'],
    [150, '150 %'],
    [NaN, '0 %']
  ])('%s -> %s', (input, expected) => {
    expect(formatPercent(input)).toBe(expected)
  })
})

describe('clamp', () => {
  it.each([
    [5, 0, 10, 5],
    [-1, 0, 10, 0],
    [11, 0, 10, 10],
    [NaN, 0, 10, 0]
  ])('clamp(%s, %s, %s) = %s', (v, min, max, expected) => {
    expect(clamp(v, min, max)).toBe(expected)
  })
})

describe('normalizeLocale', () => {
  it.each([
    ['en_US', 'en-US'],
    ['', 'en'],
    [undefined, 'en'],
    ['de', 'de']
  ])('%s -> %s', (input, expected) => {
    expect(normalizeLocale(input)).toBe(expected)
  })
})

describe('serverAddress', () => {
  const node = { publicHost: 'node.example.com' }
  it.each([
    ['ip set', { ip: '10.0.0.5', port: 25565, node }, '10.0.0.5:25565'],
    ['wildcard ip uses node host', { ip: '0.0.0.0', port: 25565, node }, 'node.example.com:25565'],
    ['no ip uses node host', { port: 80, node }, 'node.example.com:80'],
    ['no port', { ip: '1.2.3.4', node }, '1.2.3.4'],
    ['nothing known', { port: 7 }, '7'],
    ['null server', null, '']
  ])('%s', (_, server, expected) => {
    expect(serverAddress(server)).toBe(expected)
  })
})

describe('formatRelativeTime', () => {
  const now = Date.UTC(2026, 0, 10, 12, 0, 0)
  it.each([
    [now - 30 * 1000, '30 seconds ago'],
    [now - 5 * 60 * 1000, '5 minutes ago'],
    [now - 3 * 3600 * 1000, '3 hours ago'],
    [now - 24 * 3600 * 1000, 'yesterday'],
    [now - 14 * 24 * 3600 * 1000, '2 weeks ago'],
    [now + 2 * 3600 * 1000, 'in 2 hours']
  ])('%s', (input, expected) => {
    expect(formatRelativeTime(input, 'en', now)).toBe(expected)
  })

  it('returns empty text for invalid dates', () => {
    expect(formatRelativeTime('nope', 'en', now)).toBe('')
  })
})

describe('formatDateTime', () => {
  it('formats valid dates and rejects invalid ones', () => {
    expect(formatDateTime('2026-01-10T12:00:00Z')).toMatch(/2026/)
    expect(formatDateTime('nope')).toBe('')
  })

  it('uses the preferences set by the preferences store', () => {
    setDateTimePrefs({ timezone: 'UTC', dateFormat: 'iso' })
    expect(formatDateTime('2026-01-10T12:00:00Z', 'de_DE')).toBe('2026-01-10 12:00')
    setDateTimePrefs({ timezone: 'Asia/Tokyo', dateFormat: 'dmy' })
    expect(formatDateTime('2026-01-10T12:00:00Z')).toBe('10.01.2026 21:00')
    setDateTimePrefs({})
    expect(formatDateTime('2026-01-10T12:00:00Z', 'en', { timezone: 'UTC', dateFormat: 'mdy' })).toBe('01/10/2026 12:00 PM')
  })
})

describe('formatCount', () => {
  it.each([
    [12345, 'en', '12,345'],
    [0, 'en_US', '0'],
    ['7', 'de_DE', '7'],
    [1234.6, 'de_DE', '1.235'],
    [undefined, 'en', '0']
  ])('%s %s', (value, locale, expected) => {
    expect(formatCount(value, locale)).toBe(expected)
  })
})
