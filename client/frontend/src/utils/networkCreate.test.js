import { describe, expect, it } from 'vitest'
import { LIFETIMES, lifetimeUnit } from './networkCreate'

describe('lifetimeUnit', () => {
  it('uses the largest whole unit', () => {
    expect(lifetimeUnit(60)).toEqual(['lifetimeHours', 1])
    expect(lifetimeUnit(720)).toEqual(['lifetimeHours', 12])
    expect(lifetimeUnit(4320)).toEqual(['lifetimeDays', 3])
    expect(lifetimeUnit(90)).toEqual(['lifetimeMinutes', 90])
  })
  it('has sorted presets', () => {
    expect([...LIFETIMES].sort((a, b) => a - b)).toEqual(LIFETIMES)
  })
})
