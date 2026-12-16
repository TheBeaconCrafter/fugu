import { describe, it, expect, vi } from 'vitest'
import { effect } from 'vue'
import { createConditions } from './conditions'

describe('lazy conditions', () => {
  it('does not load the module until a condition is evaluated', () => {
    const load = vi.fn(() => new Promise(() => {}))
    createConditions(load)
    expect(load).not.toHaveBeenCalled()
  })

  it('returns false while loading, then the real result, loading once', async () => {
    const init = vi.fn(async () => {})
    const resolve_if = vi.fn((cond, data) => data.x === 1)
    const load = vi.fn(async () => ({ default: init, resolve_if }))
    const c = createConditions(load)

    expect(c.resolveIf('x == 1', { x: 1 })).toBe(false)
    expect(c.resolveIf('x == 1', { x: 1 })).toBe(false)
    await c.ensureLoaded()
    expect(load).toHaveBeenCalledTimes(1)
    expect(init).toHaveBeenCalledTimes(1)
    expect(c.resolveIf('x == 1', { x: 1 })).toBe(true)
    expect(c.resolveIf('x == 1', { x: 2 })).toBe(false)
    expect(resolve_if).toHaveBeenCalledWith('x == 1', { x: 1 })
  })

  it('re-runs reactive readers when the module has loaded', async () => {
    const load = async () => ({ default: async () => {}, resolve_if: () => true })
    const c = createConditions(load)
    const seen = []
    effect(() => { seen.push(c.resolveIf('a', {})) })
    await c.ensureLoaded()
    expect(seen).toEqual([false, true])
  })

  it('retries after a failed load', async () => {
    let calls = 0
    const load = async () => {
      if (calls++ === 0) throw new Error('offline')
      return { default: async () => {}, resolve_if: () => true }
    }
    const c = createConditions(load)
    const err = vi.spyOn(console, 'error').mockImplementation(() => {})
    await expect(c.ensureLoaded()).rejects.toThrow('offline')
    await c.ensureLoaded()
    expect(c.resolveIf('a', {})).toBe(true)
    err.mockRestore()
  })
})
