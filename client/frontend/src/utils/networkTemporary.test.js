import { describe, expect, it } from 'vitest'
import {
  changeRequest,
  choiceFromState,
  countdown,
  duration,
  durationText,
  soonest,
  spinTemporary,
  temporaryActions,
  temporaryValid
} from './networkTemporary'

const now = Date.parse('2026-12-20T16:00:00Z')

describe('lifetime choice', () => {
  it.each([
    [{ preset: '' }, false, undefined, null],
    [{ preset: '4h' }, true, { preset: '4h' }, { preset: '4h' }],
    [{ preset: 'empty', emptyMinutes: 10 }, true, { teardownWhenEmptyMinutes: 10 }, { durationMinutes: 0, emptyMinutes: 10 }],
    [{ preset: 'empty', emptyMinutes: '' }, false, undefined, null],
    [{ preset: 'custom', minutes: 90 }, true, { minutes: 90 }, { durationMinutes: 90, emptyMinutes: 0 }],
    [{ preset: 'custom', minutes: '', emptyMinutes: 5 }, true, { teardownWhenEmptyMinutes: 5 }, { durationMinutes: 0, emptyMinutes: 5 }],
    [{ preset: 'custom', minutes: 60, emptyMinutes: 15 }, true, { minutes: 60, teardownWhenEmptyMinutes: 15 }, { durationMinutes: 60, emptyMinutes: 15 }],
    [{ preset: 'custom', minutes: 0, emptyMinutes: 0 }, false, undefined, null],
    [{ preset: 'custom', minutes: -5 }, false, undefined, null],
    [{ preset: 'custom', minutes: 1.5 }, false, undefined, null],
    [{ preset: 'custom', minutes: 600000 }, false, undefined, null]
  ])('%o', (choice, ok, spin, change) => {
    expect(temporaryValid(choice)).toBe(ok)
    expect(spinTemporary(choice)).toEqual(spin)
    expect(changeRequest(choice)).toEqual(change)
  })

  it('starts Change from the current state', () => {
    expect(choiceFromState({ expiresAt: '2026-12-20T17:30:00Z', emptyMinutes: 10 }, now)).toEqual({ preset: 'custom', minutes: 90, emptyMinutes: 10 })
    expect(choiceFromState({ emptyMinutes: 15 }, now)).toEqual({ preset: 'empty', minutes: '', emptyMinutes: 15 })
    expect(choiceFromState(null)).toEqual({ preset: '', minutes: '', emptyMinutes: '' })
  })
})

describe('countdown', () => {
  it.each([
    [{}, null],
    [{ temporary: { tearingDown: true, teardownAt: '2026-12-20T16:05:00Z' } }, { kind: 'tearing' }],
    [{ temporary: { paused: true, expiresAt: '2026-12-20T18:00:00Z' } }, { kind: 'paused' }],
    [{ temporary: { teardownAt: '2026-12-20T16:07:30Z', emptyMinutes: 10 } }, { kind: 'at', minutes: 8 }],
    [{ temporary: { emptyMinutes: 10 } }, { kind: 'empty', minutes: 10 }],
    [{ temporary: { expiresAt: '2026-12-20T15:00:00Z' } }, { kind: 'at', minutes: 0 }]
  ])('%o', (member, want) => expect(countdown(member, now)).toEqual(want))

  it('sorts the soonest first, paused last', () => {
    const list = [
      { name: 'paused', temporary: { paused: true } },
      { name: 'later', temporary: { teardownAt: '2026-12-20T18:00:00Z' } },
      { name: 'empty', temporary: { emptyMinutes: 5 } },
      { name: 'soon', temporary: { teardownAt: '2026-12-20T16:10:00Z' } }
    ]
    expect(soonest(list, now).map((m) => m.name)).toEqual(['soon', 'later', 'empty', 'paused'])
  })
})

describe('durations', () => {
  it.each([
    [8, [[8, 'minute']]],
    [90, [[1, 'hour'], [30, 'minute']]],
    [120, [[2, 'hour']]],
    [400, [[7, 'hour']]],
    [1500, [[1, 'day'], [1, 'hour']]],
    [10080, [[7, 'day']]]
  ])('%d minutes', (n, parts) => expect(duration(n)).toEqual(parts))
  it('formats with Intl', () => {
    expect(durationText(8, 'en')).toBe('8 min')
    expect(durationText(90, 'en')).toBe('1 hr 30 min')
    expect(durationText(2880, 'en')).toBe('2 days')
    // the app's locale ids use an underscore
    expect(durationText(8, 'en_US')).toBe('8 min')
    expect(durationText(8, 'not a locale!')).toBe('8 min')
  })
})

it('offers the actions that fit the state', () => {
  expect(temporaryActions({ expiresAt: 'x' })).toEqual(['extend', 'change', 'pause', 'permanent', 'teardown'])
  expect(temporaryActions({ paused: true })).toEqual(['extend', 'change', 'rearm', 'permanent', 'teardown'])
  expect(temporaryActions({ tearingDown: true })).toEqual([])
  expect(temporaryActions(null)).toEqual([])
})
