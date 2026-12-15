import { describe, expect, it } from 'vitest'
import { isCompleteOtp, normalizeOtp, normalizeRecoveryCode } from './otp'

describe('normalizeOtp', () => {
  it.each([
    ['123456', '123456'],
    ['123 456', '123456'],
    [' 123-456 ', '123456'],
    ['12a3', '123'],
    ['1234567', '123456'],
    ['', ''],
    [null, ''],
    [undefined, ''],
    [123456, '123456']
  ])('%o -> %o', (value, expected) => {
    expect(normalizeOtp(value)).toBe(expected)
  })

  it('respects the digit count', () => {
    expect(normalizeOtp('12345678', 8)).toBe('12345678')
    expect(normalizeOtp('12345678', 4)).toBe('1234')
  })
})

describe('isCompleteOtp', () => {
  it.each([
    ['123456', true],
    ['12345', false],
    ['1234567', false],
    ['12345a', false],
    ['123 456', false],
    ['', false],
    [null, false]
  ])('%o -> %s', (value, expected) => {
    expect(isCompleteOtp(value)).toBe(expected)
  })

  it('respects the digit count', () => {
    expect(isCompleteOtp('12345678', 8)).toBe(true)
    expect(isCompleteOtp('123456', 8)).toBe(false)
  })
})

describe('normalizeRecoveryCode', () => {
  it('drops whitespace only', () => {
    expect(normalizeRecoveryCode(' ab12 CD34-ef ')).toBe('ab12CD34-ef')
    expect(normalizeRecoveryCode(undefined)).toBe('')
  })
})
