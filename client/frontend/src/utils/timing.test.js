import { describe, expect, it, vi } from 'vitest'
import { createFrameBatcher, debounce } from './timing'

describe('debounce', () => {
  it('calls once with the latest arguments after the wait', () => {
    vi.useFakeTimers()
    const fn = vi.fn()
    const d = debounce(fn, 200)
    d('a')
    d('b')
    vi.advanceTimersByTime(199)
    expect(fn).not.toHaveBeenCalled()
    d('c')
    vi.advanceTimersByTime(200)
    expect(fn).toHaveBeenCalledTimes(1)
    expect(fn).toHaveBeenCalledWith('c')
    vi.useRealTimers()
  })

  it('supports cancel and flush', () => {
    vi.useFakeTimers()
    const fn = vi.fn()
    const d = debounce(fn, 100)
    d(1)
    d.cancel()
    vi.advanceTimersByTime(200)
    expect(fn).not.toHaveBeenCalled()
    d(2)
    d.flush()
    expect(fn).toHaveBeenCalledWith(2)
    d.flush()
    expect(fn).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })
})

function manualScheduler() {
  const cbs = new Map()
  let id = 0
  return {
    request: (cb) => { cbs.set(++id, cb); return id },
    cancel: (h) => cbs.delete(h),
    frame() { const list = [...cbs.values()]; cbs.clear(); list.forEach(cb => cb()) },
    get scheduled() { return cbs.size }
  }
}

describe('createFrameBatcher', () => {
  it('batches pushes into one flush per frame', () => {
    const s = manualScheduler()
    const flush = vi.fn()
    const b = createFrameBatcher(flush, s)
    b.push(1)
    b.push(2)
    b.push(3)
    expect(s.scheduled).toBe(1)
    expect(b.pending).toBe(3)
    s.frame()
    expect(flush).toHaveBeenCalledTimes(1)
    expect(flush).toHaveBeenCalledWith([1, 2, 3])
    b.push(4)
    s.frame()
    expect(flush).toHaveBeenLastCalledWith([4])
  })

  it('flushNow runs synchronously and cancel drops the queue', () => {
    const s = manualScheduler()
    const flush = vi.fn()
    const b = createFrameBatcher(flush, s)
    b.push('x')
    b.flushNow()
    expect(flush).toHaveBeenCalledWith(['x'])
    expect(s.scheduled).toBe(0)
    b.push('y')
    b.cancel()
    s.frame()
    expect(flush).toHaveBeenCalledTimes(1)
    b.flushNow()
    expect(flush).toHaveBeenCalledTimes(1)
  })
})
