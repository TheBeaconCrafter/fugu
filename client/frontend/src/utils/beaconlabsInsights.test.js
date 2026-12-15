import { describe, expect, it } from 'vitest'
import {
  activityTotals, barGeometry, busiestHour, categoryNames, dayTicks, headSources, ipOrigin, isOnlineUUID,
  namesToFetch, otherNames, punishmentBreakdown, scoreTone, seriesValues
} from './beaconlabsInsights'

const ONLINE = '069a79f4-44e9-4726-a5be-fca90e38aaf5'
// offline mode UUID (version 3, md5 of "OfflinePlayer:Steve")
const OFFLINE = 'b876ec32-e396-376b-9b1e-0d0d5b7c3b3e'

describe('isOnlineUUID', () => {
  it.each([
    [ONLINE, true],
    [ONLINE.replace(/-/g, ''), true],
    [ONLINE.toUpperCase(), true],
    [OFFLINE, false],
    ['', false],
    [null, false],
    ['not-a-uuid', false],
    ['069a79f4-44e9-4726-a5be-fca90e38aaf', false]
  ])('%s -> %s', (uuid, expected) => {
    expect(isOnlineUUID(uuid)).toBe(expected)
  })
})

describe('headSources', () => {
  it('mc-heads first, minotar as fallback, undashed', () => {
    expect(headSources(ONLINE, 32)).toEqual([
      'https://mc-heads.net/avatar/069a79f444e94726a5befca90e38aaf5/32',
      'https://minotar.net/helm/069a79f444e94726a5befca90e38aaf5/32'
    ])
  })
  it('clamps the size', () => {
    expect(headSources(ONLINE, 2)[0]).toMatch(/\/8$/)
    expect(headSources(ONLINE, 9999)[0]).toMatch(/\/512$/)
    expect(headSources(ONLINE, 'x')[0]).toMatch(/\/32$/)
  })
  it('nothing for offline or broken UUIDs', () => {
    expect(headSources(OFFLINE)).toEqual([])
    expect(headSources('')).toEqual([])
    expect(headSources(undefined)).toEqual([])
  })
})

describe('namesToFetch', () => {
  it('dedupes, lower cases and skips known, pending and invalid', () => {
    const a = ONLINE
    const b = OFFLINE
    const c = '11111111-2222-4333-8444-555555555555'
    expect(namesToFetch([a, a.toUpperCase(), b, 'x', null, c], { [b]: 'Steve' }, new Set([c]))).toEqual([[a]])
  })
  it('known with an empty name counts as known', () => {
    expect(namesToFetch([ONLINE], { [ONLINE]: '' })).toEqual([])
  })
  it('chunks by 100', () => {
    const list = Array.from({ length: 205 }, (_, i) => `00000000-0000-4000-8000-${String(i).padStart(12, '0')}`)
    const chunks = namesToFetch(list)
    expect(chunks.map(c => c.length)).toEqual([100, 100, 5])
  })
})

describe('ip info', () => {
  it('origin', () => {
    expect(ipOrigin({ countryCode: 'DE', isp: 'Hetzner Online GmbH', domain: 'hetzner.com' })).toBe('DE · Hetzner Online GmbH')
    expect(ipOrigin({ countryCode: 'US', isp: '', domain: 'example.net' })).toBe('US · example.net')
    expect(ipOrigin({})).toBe('')
    expect(ipOrigin(null)).toBe('')
  })
  it.each([
    [90, 75, 'error'],
    [75, 75, 'error'],
    [40, 75, 'warning'],
    [10, 75, ''],
    [30, 50, 'warning'],
    [undefined, undefined, '']
  ])('score %s min %s -> %s', (score, min, tone) => {
    expect(scoreTone(score, min)).toBe(tone)
  })
  it('category names skip unknown ids', () => {
    expect(categoryNames([18, 22, 999])).toEqual(['Brute-Force', 'SSH'])
    expect(categoryNames(null)).toEqual([])
  })
})

describe('player details', () => {
  it('punishment breakdown keeps type order', () => {
    expect(punishmentBreakdown({ warn: 3, ban: 1, kick: 0, custom: 2 })).toEqual([
      { type: 'ban', n: 1 }, { type: 'warn', n: 3 }, { type: 'custom', n: 2 }
    ])
    expect(punishmentBreakdown(null)).toEqual([])
  })
  it('other names, newest first, without the current one', () => {
    const known = [
      { name: 'Alice', lastSeen: 30 },
      { name: 'alice_old', lastSeen: 10 },
      { name: 'Ally', lastSeen: 20 },
      { name: '', lastSeen: 40 }
    ]
    expect(otherNames(known, 'alice').map(k => k.name)).toEqual(['Ally', 'alice_old'])
    expect(otherNames(null, 'x')).toEqual([])
  })
})

describe('charts', () => {
  it('series values clamp junk to zero', () => {
    expect(seriesValues([{ a: 2 }, { a: -1 }, {}, null], 'a')).toEqual([2, 0, 0, 0])
  })
  it('bar geometry', () => {
    const { bars, max } = barGeometry([0, 5, 10], 30, 20, 2)
    expect(max).toBe(10)
    expect(bars.map(b => b.h)).toEqual([1, 10, 20])
    expect(bars.map(b => b.y)).toEqual([19, 10, 0])
    expect(bars.map(b => b.x)).toEqual([1, 11, 21])
    expect(bars[0].w).toBe(8)
  })
  it('bar geometry: all zero and empty', () => {
    expect(barGeometry([0, 0], 10, 10).bars.map(b => b.h)).toEqual([1, 1])
    expect(barGeometry([], 10, 10)).toEqual({ bars: [], max: 0 })
  })
  it('tiny values stay visible', () => {
    const { bars } = barGeometry([1, 1000], 20, 50, 0)
    expect(bars[0].h).toBe(2)
  })
  it('activity totals', () => {
    const a = {
      series: [
        { logins: 4, uniquePlayers: 3, newPlayers: 1, playtimeMs: 1000, punishments: 2, reports: 1 },
        { logins: 6, uniquePlayers: 4, newPlayers: 0, playtimeMs: 500, punishments: 0, reports: 0 }
      ],
      peakOnline: 7,
      peakOnlineAt: 123
    }
    expect(activityTotals(a)).toEqual({ logins: 10, newPlayers: 1, playtimeMs: 1500, punishments: 2, reports: 1, avgPlayers: 3.5, peakOnline: 7, peakOnlineAt: 123 })
    expect(activityTotals(null).logins).toBe(0)
  })
  it('busiest hour', () => {
    expect(busiestHour([0, 3, 9, 9, 1])).toBe(2)
    expect(busiestHour(new Array(24).fill(0))).toBe(-1)
    expect(busiestHour(null)).toBe(-1)
  })
  it('day ticks', () => {
    expect(dayTicks(0)).toEqual([])
    expect(dayTicks(3)).toEqual([0, 1, 2])
    expect(dayTicks(30)).toEqual([0, 7, 15, 22, 29])
    expect(dayTicks(7, 5)).toEqual([0, 2, 3, 5, 6])
  })
})
