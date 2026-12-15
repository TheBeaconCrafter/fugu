import { describe, expect, it } from 'vitest'
import {
  DEFAULTS,
  formatDateTimeWith,
  isValidAvatar,
  isValidTimeZone,
  LOCAL_PREFIX,
  MAX_DISPLAY_NAME,
  normalizeConsole,
  normalizeDisplayName,
  normalizeNotifications,
  normalizePref,
  notificationFor,
  PREF_KEYS,
  resolvePrefs,
  serializePref
} from './preferences'

function fakeStorage(values) {
  return { getItem: k => (k in values ? values[k] : null) }
}

describe('normalizeDisplayName', () => {
  it.each([
    ['  Ada  Lovelace ', 'Ada Lovelace'],
    ['tab\tand\nnewline', 'tab and newline'],
    ['bell\u0007', 'bell'],
    [undefined, ''],
    [42, ''],
    ['Kraken 🐙', 'Kraken 🐙']
  ])('%j -> %j', (input, expected) => {
    expect(normalizeDisplayName(input)).toBe(expected)
  })

  it('caps the length by characters, not UTF-16 units', () => {
    const name = '🐡'.repeat(MAX_DISPLAY_NAME + 10)
    expect(Array.from(normalizeDisplayName(name))).toHaveLength(MAX_DISPLAY_NAME)
  })
})

describe('isValidTimeZone', () => {
  it.each([
    ['Europe/Berlin', true],
    ['UTC', true],
    ['America/New_York', true],
    ['Mars/Olympus', false],
    ['', false],
    [undefined, false]
  ])('%s -> %s', (tz, expected) => {
    expect(isValidTimeZone(tz)).toBe(expected)
  })
})

describe('normalizeConsole', () => {
  it.each([
    [undefined, { fontSize: 'md', wrap: true, scrollback: 2000 }],
    ['not json', { fontSize: 'md', wrap: true, scrollback: 2000 }],
    ['[1,2]', { fontSize: 'md', wrap: true, scrollback: 2000 }],
    ['{"fontSize":"lg","wrap":false,"scrollback":5000}', { fontSize: 'lg', wrap: false, scrollback: 5000 }],
    ['{"fontSize":"xxl","wrap":"no","scrollback":3}', { fontSize: 'md', wrap: true, scrollback: 2000 }],
    [{ fontSize: 'sm', scrollback: '10000' }, { fontSize: 'sm', wrap: true, scrollback: 10000 }]
  ])('%j', (input, expected) => {
    expect(normalizeConsole(input)).toEqual(expected)
  })
})

describe('normalizeNotifications', () => {
  it.each([
    [undefined, { serverStopped: false, installFinished: false }],
    ['{"serverStopped":true}', { serverStopped: true, installFinished: false }],
    ['{"serverStopped":"yes","installFinished":true}', { serverStopped: false, installFinished: true }]
  ])('%j', (input, expected) => {
    expect(normalizeNotifications(input)).toEqual(expected)
  })
})

describe('isValidAvatar', () => {
  it.each([
    ['data:image/webp;base64,UklGRg==', true],
    ['data:image/jpeg;base64,/9j/4AAQ', true],
    ['data:image/png;base64,iVBORw0KGgo=', true],
    ['data:image/svg+xml;base64,PHN2Zz4=', false],
    ['https://example.com/a.png', false],
    ['data:image/png;base64,<script>', false],
    ['data:image/png;base64,' + 'A'.repeat(4000), false], // too long
    [undefined, false]
  ])('%s -> %s', (input, expected) => {
    expect(isValidAvatar(input)).toBe(expected)
  })
})

describe('normalizePref', () => {
  it.each([
    ['sidebarMode', 'classic', 'classic'],
    ['sidebarMode', 'weird', 'contextual'],
    ['locale', 'de_DE', 'de_DE'],
    ['locale', 'de-DE', ''],
    ['locale', '../x', ''],
    ['timezone', 'Asia/Tokyo', 'Asia/Tokyo'],
    ['timezone', 'nope', ''],
    ['dateFormat', 'iso', 'iso'],
    ['dateFormat', 'yyyy', 'auto'],
    ['timeFormat', '12h', '12h'],
    ['timeFormat', '13h', 'auto'],
    ['avatarSource', 'upload', 'upload'],
    ['avatarSource', 'gravatar', 'auto']
  ])('%s %j -> %j', (name, input, expected) => {
    expect(normalizePref(name, input)).toBe(expected)
  })

  it('rejects unknown preferences', () => {
    expect(() => normalizePref('nope', 'x')).toThrow()
  })
})

describe('serializePref', () => {
  it('stores objects as JSON and scalars as strings', () => {
    expect(serializePref('console', { fontSize: 'lg', wrap: false, scrollback: 1000 }))
      .toBe('{"fontSize":"lg","wrap":false,"scrollback":1000}')
    expect(serializePref('sidebarMode', 'classic')).toBe('classic')
    expect(serializePref('displayName', '  Ada ')).toBe('Ada')
  })

  it('round trips through resolvePrefs', () => {
    const remote = {
      [PREF_KEYS.console]: serializePref('console', { fontSize: 'sm', wrap: false, scrollback: 10000 }),
      [PREF_KEYS.notifications]: serializePref('notifications', { serverStopped: true })
    }
    const prefs = resolvePrefs(remote, null)
    expect(prefs.console).toEqual({ fontSize: 'sm', wrap: false, scrollback: 10000 })
    expect(prefs.notifications).toEqual({ serverStopped: true, installFinished: false })
  })
})

describe('resolvePrefs', () => {
  it('returns defaults when nothing is stored', () => {
    expect(resolvePrefs({}, fakeStorage({}))).toEqual(DEFAULTS)
    expect(resolvePrefs(undefined, undefined)).toEqual(DEFAULTS)
  })

  it('prefers the backend value over localStorage', () => {
    const prefs = resolvePrefs(
      { [PREF_KEYS.sidebarMode]: 'classic' },
      fakeStorage({ [LOCAL_PREFIX + 'sidebarMode']: 'contextual' })
    )
    expect(prefs.sidebarMode).toBe('classic')
  })

  it('falls back to localStorage when the backend key is absent', () => {
    const prefs = resolvePrefs({}, fakeStorage({ [LOCAL_PREFIX + 'sidebarMode']: 'classic' }))
    expect(prefs.sidebarMode).toBe('classic')
  })

  it('never reads personal data from localStorage', () => {
    const prefs = resolvePrefs({}, fakeStorage({
      [LOCAL_PREFIX + 'displayName']: 'Previous User',
      [LOCAL_PREFIX + 'avatar']: 'data:image/png;base64,iVBORw0KGgo=',
      [LOCAL_PREFIX + 'notifications']: '{"serverStopped":true}'
    }))
    expect(prefs.displayName).toBe('')
    expect(prefs.avatar).toBe('')
    expect(prefs.notifications.serverStopped).toBe(false)
  })

  it('normalizes broken stored values', () => {
    const prefs = resolvePrefs({ [PREF_KEYS.dateFormat]: 'garbage', [PREF_KEYS.avatar]: 'javascript:alert(1)' }, null)
    expect(prefs.dateFormat).toBe('auto')
    expect(prefs.avatar).toBe('')
  })
})

describe('formatDateTimeWith', () => {
  // 2026-12-15 13:05:00 UTC
  const date = Date.UTC(2026, 11, 15, 13, 5)

  it.each([
    [{ timezone: 'UTC', dateFormat: 'iso' }, '2026-12-15 13:05'],
    [{ timezone: 'UTC', dateFormat: 'dmy' }, '15.12.2026 13:05'],
    [{ timezone: 'UTC', dateFormat: 'mdy' }, '12/15/2026 1:05 PM'],
    [{ timezone: 'UTC', dateFormat: 'iso', timeFormat: '12h' }, '2026-12-15 1:05 PM'],
    [{ timezone: 'UTC', dateFormat: 'mdy', timeFormat: '24h' }, '12/15/2026 13:05'],
    [{ timezone: 'Asia/Tokyo', dateFormat: 'iso' }, '2026-12-15 22:05'],
    [{ timezone: 'America/New_York', dateFormat: 'dmy' }, '15.12.2026 08:05']
  ])('%o -> %s', (prefs, expected) => {
    expect(formatDateTimeWith(date, 'en_US', prefs)).toBe(expected)
  })

  it('formats midnight as 00 in 24h mode', () => {
    expect(formatDateTimeWith(Date.UTC(2026, 0, 2, 0, 7), 'en', { timezone: 'UTC', dateFormat: 'iso' })).toBe('2026-01-02 00:07')
  })

  it('follows the language in auto mode and applies the time zone', () => {
    const s = formatDateTimeWith(date, 'en_US', { timezone: 'UTC' })
    expect(s).toContain('2026')
    expect(s).toContain('1:05')
    expect(formatDateTimeWith(date, 'de_DE', { timezone: 'UTC', timeFormat: '24h' })).toContain('13:05')
  })

  it('returns an empty string for invalid dates', () => {
    expect(formatDateTimeWith('nope', 'en', {})).toBe('')
  })
})

describe('notificationFor', () => {
  const all = { serverStopped: true, installFinished: true }
  it.each([
    ['online', 'offline', all, 'stopped'],
    ['online', 'offline', { serverStopped: false }, null],
    ['installing', 'offline', all, 'installed'],
    ['installing', 'online', all, 'installed'],
    ['installing', 'offline', { serverStopped: true }, null],
    ['offline', 'online', all, null],
    ['online', 'online', all, null],
    [null, 'offline', all, null],
    ['online', null, all, null],
    ['online', 'offline', undefined, null]
  ])('%s -> %s', (prev, next, prefs, expected) => {
    expect(notificationFor(prev, next, prefs)).toBe(expected)
  })
})
