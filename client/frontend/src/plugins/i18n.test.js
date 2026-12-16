import { describe, it, expect, beforeAll } from 'vitest'

let loadMessages
beforeAll(async () => {
  // injected by vite's `define` in the real build
  globalThis.localeList = ['en_US', 'de_DE']
  ;({ loadMessages } = await import('./i18n'))
})

describe('loadMessages', () => {
  it('requests every file at once and keeps the result per file', async () => {
    let inFlight = 0
    let maxInFlight = 0
    const load = async (locale, file) => {
      inFlight++
      maxInFlight = Math.max(maxInFlight, inFlight)
      await new Promise(r => setTimeout(r, 5))
      inFlight--
      return { default: { file, locale } }
    }
    const messages = await loadMessages('de_DE', load)
    expect(Object.keys(messages).length).toBeGreaterThan(10)
    expect(maxInFlight).toBe(Object.keys(messages).length)
    expect(messages.common).toEqual({ file: 'common', locale: 'de_DE' })
    expect(messages.servers).toEqual({ file: 'servers', locale: 'de_DE' })
  })

  it('falls back to en_US for files the locale does not have', async () => {
    const load = async (locale, file) => {
      if (locale === 'de_DE' && file === 'beaconlabs') throw new Error('missing')
      return { default: { file, locale } }
    }
    const messages = await loadMessages('de_DE', load)
    expect(messages.beaconlabs).toEqual({ file: 'beaconlabs', locale: 'en_US' })
    expect(messages.common.locale).toBe('de_DE')
  })

  it('loads the real en_US files', async () => {
    const messages = await loadMessages('en_US')
    expect(typeof messages.common).toBe('object')
    expect(Object.keys(messages.servers).length).toBeGreaterThan(0)
  })
})
