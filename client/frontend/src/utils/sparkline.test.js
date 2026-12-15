import { describe, expect, it } from 'vitest'
import { pushSample, sparklinePaths } from './sparkline'

describe('sparklinePaths', () => {
  it('returns empty paths without data', () => {
    expect(sparklinePaths([])).toEqual({ line: '', area: '' })
    expect(sparklinePaths(undefined)).toEqual({ line: '', area: '' })
  })

  it('scales values into the box', () => {
    const { line, area } = sparklinePaths([0, 50, 100], 100, 20, { padding: 0 })
    expect(line).toBe('M0 20 L50 10 L100 0')
    expect(area).toBe('M0 20 L50 10 L100 0 L100 20 L0 20 Z')
  })

  it('respects suggestedMax so small values stay small', () => {
    const { line } = sparklinePaths([0, 10], 100, 20, { padding: 0, suggestedMax: 100 })
    expect(line).toBe('M0 20 L100 18')
  })

  it('draws a flat line for a single sample', () => {
    const { line } = sparklinePaths([5], 100, 20, { padding: 0 })
    expect(line).toBe('M0 0 L100 0')
  })

  it('treats invalid values as 0 and handles flat series', () => {
    const { line } = sparklinePaths([NaN, 'x', 0], 10, 10, { padding: 0 })
    expect(line).toBe('M0 10 L5 10 L10 10')
  })
})

describe('pushSample', () => {
  it('appends without mutating and keeps the last n', () => {
    const a = [1, 2, 3]
    const b = pushSample(a, 4, 3)
    expect(a).toEqual([1, 2, 3])
    expect(b).toEqual([2, 3, 4])
    expect(pushSample([], 1, 3)).toEqual([1])
  })
})
