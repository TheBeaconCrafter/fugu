import { describe, expect, it } from 'vitest'
import {
  formatSize, isJobRunning, jobTone, retentionParts, scheduleError, scheduleForm, scheduleFromForm,
  targetBody, targetErrors, targetLocation, targetNeedsPassword, webdavEndpointChanged
} from './backups'

describe('schedule form', () => {
  it.each([
    [{ schedule: '@hourly' }, { mode: 'hourly' }],
    [{ schedule: '0 * * * *' }, { mode: 'hourly' }],
    [{ schedule: '', intervalMinutes: 360 }, { mode: 'every6h' }],
    [{ schedule: '', intervalMinutes: 90 }, { mode: 'interval', intervalMinutes: 90 }],
    [{ schedule: '30 4 * * *' }, { mode: 'daily', time: '04:30' }],
    [{ schedule: '@daily' }, { mode: 'daily', time: '00:00' }],
    [{ schedule: '0 3 * * 7' }, { mode: 'weekly', time: '03:00', day: 0 }],
    [{ schedule: '5 22 * * 5' }, { mode: 'weekly', time: '22:05', day: 5 }],
    [{ schedule: '@weekly' }, { mode: 'weekly', day: 0 }],
    [{ schedule: '0 4 1 * *' }, { mode: 'custom', cron: '0 4 1 * *' }],
    [{ schedule: '@every 6h' }, { mode: 'custom', cron: '@every 6h' }],
    [{ schedule: '0 4 * * 1-5' }, { mode: 'custom' }],
    [{}, { mode: 'daily', time: '04:00' }],
    [null, { mode: 'daily' }]
  ])('%j', (policy, expected) => {
    expect(scheduleForm(policy)).toMatchObject(expected)
  })

  it.each([
    [{ mode: 'hourly' }, { schedule: '@hourly', intervalMinutes: 0 }],
    [{ mode: 'every6h' }, { schedule: '', intervalMinutes: 360 }],
    [{ mode: 'daily', time: '04:30' }, { schedule: '30 4 * * *', intervalMinutes: 0 }],
    [{ mode: 'weekly', time: '22:05', day: 5 }, { schedule: '5 22 * * 5', intervalMinutes: 0 }],
    [{ mode: 'interval', intervalMinutes: '45' }, { schedule: '', intervalMinutes: 45 }],
    [{ mode: 'custom', cron: ' @every 2h ' }, { schedule: '@every 2h', intervalMinutes: 0 }]
  ])('to policy %j', (form, out) => {
    expect(scheduleFromForm(form)).toEqual(out)
  })

  it('round trips the presets', () => {
    for (const s of ['@hourly', '30 4 * * *', '5 22 * * 5', '0 4 1 * *']) {
      expect(scheduleFromForm(scheduleForm({ schedule: s })).schedule).toBe(s)
    }
  })

  it.each([
    [{ mode: 'interval', intervalMinutes: 4 }, 'interval'],
    [{ mode: 'interval', intervalMinutes: 5 }, ''],
    [{ mode: 'interval', intervalMinutes: 1.5 }, 'interval'],
    [{ mode: 'daily', time: '24:00' }, 'time'],
    [{ mode: 'weekly', time: '07:15' }, ''],
    [{ mode: 'custom', cron: '0 4 * * *' }, ''],
    [{ mode: 'custom', cron: '@every 6h' }, ''],
    [{ mode: 'custom', cron: '@every 10s' }, 'cron'],
    [{ mode: 'custom', cron: 'nope' }, 'cron'],
    [{ mode: 'hourly' }, '']
  ])('error %j', (form, err) => {
    expect(scheduleError(form)).toBe(err)
  })
})

describe('retention and jobs', () => {
  it('retention parts', () => {
    expect(retentionParts({ keepLast: 7, maxAgeDays: 30 })).toEqual([{ key: 'keepLast', n: 7 }, { key: 'maxAgeDays', n: 30 }])
    expect(retentionParts({ keepLast: 0, maxAgeDays: 0 })).toEqual([{ key: 'forever' }])
    expect(retentionParts(undefined)).toEqual([{ key: 'forever' }])
  })

  it.each([['success', 'success'], ['failed', 'error'], ['running', 'accent'], ['x', '']])('tone %s', (s, t) => {
    expect(jobTone(s)).toBe(t)
  })

  it('running', () => {
    expect(isJobRunning({ status: 'running' })).toBe(true)
    expect(isJobRunning({ status: 'success' })).toBe(false)
    expect(isJobRunning(null)).toBe(false)
  })

  it.each([[0, '0 B'], [1023, '1023 B'], [1536, '1.5 KiB'], [123456789, '118 MiB'], [5 * 1024 ** 3, '5.0 GiB'], [null, ''], ['x', '']])('size %s', (b, s) => {
    expect(formatSize(b)).toBe(s)
  })
})

describe('targets', () => {
  it.each([
    [{ name: '', type: 'local', config: { path: '/srv/b' } }, { name: 'required' }],
    [{ name: 'a', type: 'local', config: { path: '' } }, { path: 'required' }],
    [{ name: 'a', type: 'local', config: { path: 'rel/dir' } }, { path: 'absolutePath' }],
    [{ name: 'a', type: 'local', config: { path: '/' } }, { path: 'rootPath' }],
    [{ name: 'a', type: 'local', config: { path: '/srv/backups' } }, {}],
    [{ name: 'a', type: 'webdav', config: { url: 'ftp://x' } }, { url: 'url' }],
    [{ name: 'a', type: 'webdav', config: { url: 'not a url' } }, { url: 'url' }],
    [{ name: 'a', type: 'webdav', config: { url: 'https://u:p@nas/dav' } }, { url: 'urlCredentials' }],
    [{ name: 'a', type: 'webdav', config: { url: 'https://nas/dav?x=1' } }, { url: 'urlQuery' }],
    [{ name: 'a', type: 'webdav', config: { url: 'https://nas/dav', basePath: '../up' } }, { basePath: 'basePath' }],
    [{ name: 'a', type: 'webdav', config: { url: 'https://nas/dav', basePath: 'with space' } }, { basePath: 'basePath' }],
    [{ name: 'a', type: 'webdav', config: { url: 'https://nas/dav', basePath: 'fugu/backups' } }, {}]
  ])('%j', (form, errors) => {
    expect(targetErrors(form)).toEqual(errors)
  })

  it('builds request bodies', () => {
    expect(targetBody({ name: ' NAS ', type: 'webdav', config: { url: ' https://nas/dav ', username: 'f', basePath: '/a/b/', insecureSkipVerify: 1, junk: 1 }, password: 'pw' }))
      .toEqual({ name: 'NAS', type: 'webdav', verifyChecksum: false, config: { url: 'https://nas/dav', username: 'f', basePath: 'a/b', insecureSkipVerify: true }, password: 'pw' })
    expect(targetBody({ name: 'L', type: 'local', config: { path: '/srv' }, verifyChecksum: true }, { includeType: false }))
      .toEqual({ name: 'L', verifyChecksum: true, config: { path: '/srv' } })
    expect(targetBody({ name: 'L', type: 'webdav', config: {}, password: '' }).password).toBe('')
  })

  it('location line', () => {
    expect(targetLocation({ type: 'local', config: { path: '/srv/b' } })).toBe('/srv/b')
    expect(targetLocation({ type: 'webdav', config: { url: 'https://nas/dav', basePath: 'fugu' } })).toBe('https://nas/dav/fugu')
    expect(targetLocation({ type: 's3', config: {} })).toBe('')
    expect(targetLocation(null)).toBe('')
  })
})

describe('webdav password re-entry', () => {
  const stored = { hasPassword: true, type: 'webdav', config: { url: 'https://nas.lan/dav', username: 'f', basePath: 'b', insecureSkipVerify: false } }
  const form = config => ({ name: 'NAS', type: 'webdav', config: { ...stored.config, ...config } })

  it.each([
    [{}, false],
    [{ username: 'other', basePath: 'c' }, false],
    [{ url: 'https://NAS.lan/other/path' }, false],
    [{ url: 'https://evil.example/dav' }, true],
    [{ url: 'http://nas.lan/dav' }, true],
    [{ url: 'https://nas.lan:8443/dav' }, true],
    [{ insecureSkipVerify: true }, true]
  ])('%o -> %s', (config, want) => {
    expect(webdavEndpointChanged(stored.config, form(config).config)).toBe(want)
    expect(targetNeedsPassword(form(config), stored)).toBe(want)
  })

  it('only asks when a password is stored', () => {
    expect(targetNeedsPassword(form({ url: 'https://evil.example/dav' }), { ...stored, hasPassword: false })).toBe(false)
    expect(targetNeedsPassword(form({ url: 'https://evil.example/dav' }), null)).toBe(false)
  })

  it('reports a missing password until one is typed', () => {
    const f = form({ url: 'https://evil.example/dav' })
    expect(targetErrors(f, stored)).toEqual({ password: 'passwordAgain' })
    expect(targetErrors({ ...f, password: '' }, stored)).toEqual({ password: 'passwordAgain' })
    expect(targetErrors({ ...f, password: 'pw' }, stored)).toEqual({})
    expect(targetErrors(form({ basePath: 'x' }), stored)).toEqual({})
  })
})
