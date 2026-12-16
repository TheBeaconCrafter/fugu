import { describe, expect, it } from 'vitest'
import { upgradeRequest, upgradeSummary } from './networkUpgrade'

describe('upgradeRequest', () => {
  it('targets a catalog version', () => {
    expect(
      upgradeRequest({ servers: ['a', 'b'], target: { software: 'paper', version: '26.3', build: '41' }, backup: true, restart: 'when-empty' })
    ).toEqual({
      selector: { servers: ['a', 'b'] },
      restart: 'when-empty',
      backup: true,
      target: { type: 'paper', version: '26.3', build: '41' }
    })
  })
  it('targets an uploaded jar', () => {
    expect(upgradeRequest({ servers: ['a'], target: { software: 'paper', version: '26.3' }, artifact: 'abc' })).toEqual({
      selector: { servers: ['a'] },
      restart: 'none',
      target: { artifact: 'abc' }
    })
  })
})

describe('upgradeSummary', () => {
  it('lists current versions newest first and the target', () => {
    const rows = [{ version: '1.21.4' }, { version: '26.1.2' }, { version: '1.21.4' }, {}]
    expect(upgradeSummary(rows, { software: 'paper', version: '26.3', build: '41' })).toEqual({
      from: '26.1.2, 1.21.4 ×2, ?',
      to: 'paper 26.3 build 41'
    })
    expect(upgradeSummary(rows, { software: 'paper' }).to).toBe('')
    expect(upgradeSummary(rows, { software: 'paper', version: '1' }, 'sha').to).toBe('')
  })
})
