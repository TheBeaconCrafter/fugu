import { describe, expect, it } from 'vitest'
import {
  formatDuration,
  hasRunningJob,
  policyChangeCount,
  targetChoices,
  weekdayChoices,
  policyForm,
  policyPayload,
  scheduleFromPolicy,
  scheduleToPolicy,
  targetForm,
  targetLocation,
  targetPayload,
  validatePolicyForm,
  validateSchedule,
  validateTargetForm
} from './backupSettings.js'

const webdav = {
  id: 1, name: 'NAS', type: 'webdav',
  config: { url: 'https://nas.example.com/dav/', username: 'fugu', basePath: 'fugu-backups', insecureSkipVerify: false },
  hasPassword: true, verifyChecksum: true
}

describe('targetForm', () => {
  it('flattens a target', () => {
    expect(targetForm(webdav)).toMatchObject({ name: 'NAS', type: 'webdav', url: 'https://nas.example.com/dav/', basePath: 'fugu-backups', hasPassword: true, verifyChecksum: true })
  })
  it('defaults to a local target', () => {
    expect(targetForm()).toMatchObject({ type: 'local', name: '', path: '', hasPassword: false })
  })
})

describe('validateTargetForm', () => {
  const base = { ...targetForm(), name: 'Disk' }
  it.each([
    [{ ...base, path: '/srv/backups' }, {}],
    [{ ...base, name: ' ', path: '/srv' }, { name: 'Required' }],
    [{ ...base, path: 'srv' }, { path: 'AbsolutePath' }],
    [{ ...base, path: '/' }, { path: 'NotRoot' }],
    [{ ...base, path: '' }, { path: 'Required' }],
    [{ ...base, type: 'webdav', url: 'https://nas/dav' }, {}],
    [{ ...base, type: 'webdav', url: 'ftp://nas' }, { url: 'Url' }],
    [{ ...base, type: 'webdav', url: 'https://u:p@nas' }, { url: 'NoCredentialsInUrl' }],
    [{ ...base, type: 'webdav', url: 'https://nas/?a=1' }, { url: 'NoQuery' }],
    [{ ...base, type: 'webdav', url: 'https://nas', basePath: 'a/../b' }, { basePath: 'BasePath' }],
    [{ ...base, type: 'webdav', url: 'https://nas', basePath: '/fugu/backups/' }, {}],
    [{ ...base, type: 'webdav', url: 'https://nas', basePath: 'with space' }, { basePath: 'BasePath' }],
    [{ ...base, type: 's3', path: '' }, { type: 'Option' }]
  ])('%o', (form, want) => expect(validateTargetForm(form)).toEqual(want))
})

describe('targetPayload', () => {
  it('creates a local target', () => {
    expect(targetPayload({ ...targetForm(), name: ' Disk ', path: ' /srv/b ' })).toEqual({ name: 'Disk', type: 'local', verifyChecksum: false, config: { path: '/srv/b' } })
  })
  it('updates webdav without type and keeps the password', () => {
    const body = targetPayload({ ...targetForm(webdav), basePath: '/x/' }, null, true)
    expect(body).toEqual({ name: 'NAS', verifyChecksum: true, config: { url: 'https://nas.example.com/dav/', username: 'fugu', basePath: 'x', insecureSkipVerify: false } })
  })
  it.each([
    [{ mode: 'set', value: 'pw' }, 'pw'],
    [{ mode: 'set', value: '' }, undefined],
    [{ mode: 'clear' }, '']
  ])('password edit %o', (edit, want) => {
    expect(targetPayload(targetForm(webdav), edit, true).password).toBe(want)
  })
})

describe('targetLocation', () => {
  it.each([
    [webdav, 'https://nas.example.com/dav/fugu-backups'],
    [{ type: 'local', config: { path: '/srv/b' } }, '/srv/b'],
    [{ type: 'webdav', config: { url: 'https://x' } }, 'https://x'],
    [null, '']
  ])('%o', (t, want) => expect(targetLocation(t)).toBe(want))
})

describe('schedules', () => {
  it.each([
    [{ schedule: '@hourly' }, { preset: 'hourly' }],
    [{ schedule: '', intervalMinutes: 360 }, { preset: 'every6h' }],
    [{ schedule: '@every 6h' }, { preset: 'every6h' }],
    [{ schedule: '30 4 * * *' }, { preset: 'daily', time: '04:30' }],
    [{ schedule: '0 3 * * 1' }, { preset: 'weekly', time: '03:00', weekday: 1 }],
    [{ schedule: '*/5 * * * *' }, { preset: 'custom', cron: '*/5 * * * *' }],
    [{ schedule: '', intervalMinutes: 90 }, { preset: 'custom', cron: '@every 90m' }],
    [{}, { preset: 'daily', time: '04:00' }]
  ])('reads %o', (policy, want) => expect(scheduleFromPolicy(policy)).toMatchObject(want))

  it.each([
    [{ preset: 'hourly' }, { schedule: '@hourly', intervalMinutes: 0 }],
    [{ preset: 'every6h' }, { schedule: '', intervalMinutes: 360 }],
    [{ preset: 'daily', time: '04:30' }, { schedule: '30 4 * * *', intervalMinutes: 0 }],
    [{ preset: 'weekly', time: '23:05', weekday: 6 }, { schedule: '5 23 * * 6', intervalMinutes: 0 }],
    [{ preset: 'custom', cron: ' @every 90m ' }, { schedule: '', intervalMinutes: 90 }],
    [{ preset: 'custom', cron: '0 */2 * * *' }, { schedule: '0 */2 * * *', intervalMinutes: 0 }]
  ])('writes %o', (s, want) => expect(scheduleToPolicy(s)).toEqual(want))

  it('round trips the presets', () => {
    for (const s of [{ preset: 'daily', time: '01:15' }, { preset: 'weekly', time: '06:00', weekday: 3 }, { preset: 'hourly' }]) {
      expect(scheduleFromPolicy(scheduleToPolicy(s))).toMatchObject(s)
    }
  })

  it.each([
    [{ preset: 'daily', time: '25:00' }, 'Time'],
    [{ preset: 'daily', time: '04:00' }, null],
    [{ preset: 'custom', cron: '' }, 'Required'],
    [{ preset: 'custom', cron: '* * *' }, 'Cron'],
    [{ preset: 'custom', cron: '@every 1m' }, 'Interval'],
    [{ preset: 'custom', cron: '@every 2h' }, null],
    [{ preset: 'custom', cron: '@weekly' }, null],
    [{ preset: 'hourly' }, null]
  ])('validates %o', (s, want) => expect(validateSchedule(s)).toBe(want))
})

describe('panel policy', () => {
  const policy = { enabled: true, schedule: '0 4 * * *', intervalMinutes: 0, timezone: '', keepLast: 7, maxAgeDays: 30, targetId: 1 }

  it('builds a form and finds changes', () => {
    const initial = policyForm(policy)
    expect(policyPayload(initial, { ...initial })).toEqual({})
    expect(policyPayload(initial, { ...initial, keepLast: '10', targetId: null })).toEqual({ keepLast: 10, targetId: null })
    expect(policyPayload(initial, { ...initial, preset: 'every6h' })).toEqual({ schedule: '', intervalMinutes: 360 })
  })

  it('defaults for a missing policy', () => {
    expect(policyForm(null)).toMatchObject({ enabled: false, keepLast: 7, maxAgeDays: 0, targetId: null, preset: 'daily' })
  })

  it('validates retention', () => {
    const f = policyForm(policy)
    expect(validatePolicyForm(f)).toEqual({})
    expect(validatePolicyForm({ ...f, keepLast: -1, maxAgeDays: 4000 })).toEqual({ keepLast: 'KeepLast', maxAgeDays: 'MaxAge' })
    expect(validatePolicyForm({ ...f, keepLast: '' })).toEqual({ keepLast: 'KeepLast' })
  })
})

describe('formatDuration', () => {
  it.each([
    [450, '450ms'], [3200, '3.2s'], [42000, '42s'], [81234, '1m 21s'], [120000, '2m'], [3720000, '1h 2m'], [NaN, ''], [-1, '']
  ])('%d', (ms, want) => expect(formatDuration(ms)).toBe(want))
})

describe('policyChangeCount', () => {
  const a = policyForm({ enabled: false, schedule: '0 4 * * *', keepLast: 7 })
  it('counts nothing for an unchanged form', () => {
    expect(policyChangeCount(a, { ...a })).toBe(0)
  })
  it('counts schedule and interval once', () => {
    expect(policyChangeCount(a, { ...a, preset: 'every6h' })).toBe(1)
    expect(policyChangeCount(a, { ...a, preset: 'every6h', enabled: true, keepLast: 3 })).toBe(3)
  })
})

describe('weekdayChoices', () => {
  it('starts on Sunday like cron', () => {
    const days = weekdayChoices('en_US')
    expect(days).toHaveLength(7)
    expect(days[0]).toEqual({ value: 0, label: 'Sunday' })
    expect(days[6].label).toBe('Saturday')
  })
  it('falls back to English for unknown locales', () => {
    expect(weekdayChoices('not a locale!')[1].label).toBe('Monday')
  })
})

describe('targetChoices', () => {
  it('puts none first and sorts targets by name', () => {
    expect(targetChoices([{ id: 2, name: 'NAS' }, { id: 1, name: 'Disk' }], 'Panel folder')).toEqual([
      { value: '', label: 'Panel folder' }, { value: 1, label: 'Disk' }, { value: 2, label: 'NAS' }
    ])
  })
})

describe('hasRunningJob', () => {
  it('finds running jobs', () => {
    expect(hasRunningJob([{ status: 'success' }, { status: 'running' }])).toBe(true)
    expect(hasRunningJob([{ status: 'failed' }])).toBe(false)
    expect(hasRunningJob()).toBe(false)
  })
})

describe('policyPayload without a stored schedule', () => {
  it('sends the shown daily preset with the first change', () => {
    const a = policyForm({ enabled: false, schedule: '', intervalMinutes: 0, keepLast: 0 })
    expect(a.hasSchedule).toBe(false)
    expect(policyPayload(a, { ...a, enabled: true })).toEqual({ enabled: true, schedule: '0 4 * * *', intervalMinutes: 0 })
    // the preset alone is not an unsaved change
    expect(policyChangeCount(a, { ...a })).toBe(0)
  })
})
