import { describe, expect, it, vi } from 'vitest'
import { createDirtyRegistry } from './dirtyRegistry.js'

function entry(dirty, extra = {}) {
  return { isDirty: () => dirty, save: vi.fn(async () => {}), discard: vi.fn(), ...extra }
}

describe('createDirtyRegistry', () => {
  it('counts dirty entries, using count() when given', () => {
    const r = createDirtyRegistry()
    r.register('a', entry(true, { count: () => 3 }))
    r.register('b', entry(true))
    r.register('c', entry(false))
    expect(r.dirtyIds()).toEqual(['a', 'b'])
    expect(r.count()).toBe(4)
    expect(r.isDirty()).toBe(true)
  })

  it('unregisters through the returned function', () => {
    const r = createDirtyRegistry()
    const off = r.register('a', entry(true))
    off()
    expect(r.isDirty()).toBe(false)
  })

  it('saves nothing when one dirty entry is invalid', async () => {
    const r = createDirtyRegistry()
    const a = entry(true)
    const b = entry(true, { validate: () => false })
    const c = entry(false, { validate: () => false })
    r.register('a', a)
    r.register('b', b)
    r.register('c', c)
    const res = await r.saveAll()
    expect(res).toEqual({ ok: false, invalid: ['b'], failed: [] })
    expect(a.save).not.toHaveBeenCalled()
  })

  it('keeps saving after a failure and reports it', async () => {
    const r = createDirtyRegistry()
    const err = new Error('boom')
    const a = entry(true, { save: vi.fn(async () => { throw err }) })
    const b = entry(true)
    r.register('a', a)
    r.register('b', b)
    const res = await r.saveAll()
    expect(res.ok).toBe(false)
    expect(res.failed).toEqual([{ id: 'a', error: err }])
    expect(b.save).toHaveBeenCalledOnce()
  })

  it('discards dirty entries only', () => {
    const r = createDirtyRegistry()
    const a = entry(true)
    const b = entry(false)
    r.register('a', a)
    r.register('b', b)
    r.discardAll()
    expect(a.discard).toHaveBeenCalledOnce()
    expect(b.discard).not.toHaveBeenCalled()
  })
})
