import { describe, expect, it } from 'vitest'
import { CRON_PRESETS, describeCron, expandField, nextCronRuns, parseCron } from './cron'

describe('parseCron', () => {
  it.each([
    ['0 4 * * *', true],
    ['*/15 * * * *', true],
    ['0 4 * * mon-fri', true],
    ['0 0 1 jan *', true],
    ['5,10,15 1-3 * * 0,7', true],
    ['@daily', true],
    ['@hourly', true],
    ['', false],
    ['0 4 * *', false],
    ['0 4 * * * *', false],
    ['60 * * * *', false],
    ['* 24 * * *', false],
    ['* * 0 * *', false],
    ['* * * 13 *', false],
    ['*/0 * * * *', false],
    ['5-1 * * * *', false],
    ['a * * * *', false],
    ['TZ=Europe/Berlin 0 4 * * *', false],
    ['1,,2 * * * *', false]
  ])('%s -> %s', (expr, valid) => {
    expect(parseCron(expr).valid).toBe(valid)
  })

  it('names the failing field', () => {
    expect(parseCron('* 99 * * *').error).toBe('hour')
    expect(parseCron('* *').error).toBe('fields')
    expect(parseCron(' ').error).toBe('empty')
    expect(parseCron('TZ=UTC * * * * *').error).toBe('tz')
  })

  it('accepts every preset', () => {
    for (const p of CRON_PRESETS) expect(parseCron(p.cron).valid).toBe(true)
  })
})

describe('expandField', () => {
  const minute = { name: 'minute', min: 0, max: 59 }
  const dow = { name: 'dayOfWeek', min: 0, max: 7, names: ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'], offset: 0 }
  it.each([
    ['*/20', minute, [0, 20, 40]],
    ['10-12', minute, [10, 11, 12]],
    ['5/30', minute, [5, 35]],
    ['1,1,2', minute, [1, 2]],
    ['7', dow, [0]],
    ['sat,sun', dow, [0, 6]],
    ['mon-wed', dow, [1, 2, 3]]
  ])('%s', (text, field, expected) => {
    expect(expandField(text, field)).toEqual(expected)
  })
})

describe('describeCron', () => {
  it.each([
    ['* * * * *', 'everyMinute', {}],
    ['*/15 * * * *', 'everyNMinutes', { n: 15 }],
    ['30 * * * *', 'hourlyAt', { minute: 30 }],
    ['0 */6 * * *', 'everyNHours', { n: 6, minute: 0 }],
    ['0 4 * * *', 'dailyAt', { time: '04:00' }],
    ['@daily', 'dailyAt', { time: '00:00' }],
    ['5 18 * * 1-5', 'weekdaysAt', { time: '18:05' }],
    ['0 10 * * sat,sun', 'weekendsAt', { time: '10:00' }],
    ['0 4 * * 1', 'weeklyAt', { time: '04:00', days: ['mon'] }],
    ['0 4 1 * *', 'monthlyAt', { time: '04:00', day: 1 }],
    ['0 4 1 1 *', 'custom', { expr: '0 4 1 1 *' }],
    ['nope', 'invalid', {}]
  ])('%s', (expr, key, params) => {
    expect(describeCron(expr)).toEqual({ key, params })
  })
})

describe('nextCronRuns', () => {
  const from = new Date(2026, 11, 15, 10, 30, 20) // Tue 15 Dec 2026 10:30:20 local

  it('daily', () => {
    const runs = nextCronRuns('0 4 * * *', from, 2)
    expect(runs.map(d => [d.getDate(), d.getHours(), d.getMinutes()])).toEqual([[16, 4, 0], [17, 4, 0]])
  })

  it('every 15 minutes starts after now', () => {
    const runs = nextCronRuns('*/15 * * * *', from, 3)
    expect(runs.map(d => d.getMinutes())).toEqual([45, 0, 15])
  })

  it('weekly on monday', () => {
    const [d] = nextCronRuns('0 4 * * mon', from, 1)
    expect(d.getDay()).toBe(1)
    expect(d.getDate()).toBe(21)
  })

  it('either day field matches when both are restricted', () => {
    const runs = nextCronRuns('0 0 20 * fri', from, 2)
    // Fri 18 Dec, then Sun 20 Dec
    expect(runs.map(d => d.getDate())).toEqual([18, 20])
  })

  it('rare dates and invalid input', () => {
    const [d] = nextCronRuns('0 0 29 2 *', from, 1)
    expect([d.getFullYear(), d.getMonth(), d.getDate()]).toEqual([2028, 1, 29])
    expect(nextCronRuns('bad', from)).toEqual([])
  })
})
