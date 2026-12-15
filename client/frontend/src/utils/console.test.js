import { describe, expect, it } from 'vitest'
import { CommandHistory, ConsoleBuffer, isScrolledToBottom } from './console'

const a = (content) => ({ op: 'append', content })
const u = (content) => ({ op: 'update', content })

describe('ConsoleBuffer', () => {
  it.each([
    {
      name: 'appends lines',
      initial: [],
      updates: [a('1'), a('2')],
      lines: ['1', '2'],
      patch: { removed: 0, updateLast: null, appended: ['1', '2'], reset: false }
    },
    {
      name: 'update rewrites the last rendered line',
      initial: [a('1'), a('par')],
      updates: [u('partial')],
      lines: ['1', 'partial'],
      patch: { removed: 0, updateLast: 'partial', appended: [], reset: false }
    },
    {
      name: 'update after append in same batch rewrites the appended line',
      initial: [a('1')],
      updates: [a('x'), u('xy')],
      lines: ['1', 'xy'],
      patch: { removed: 0, updateLast: null, appended: ['xy'], reset: false }
    },
    {
      name: 'update on empty buffer is treated as append',
      initial: [],
      updates: [u('only')],
      lines: ['only'],
      patch: { removed: 0, updateLast: null, appended: ['only'], reset: false }
    }
  ])('$name', ({ initial, updates, lines, patch }) => {
    const b = new ConsoleBuffer(10)
    if (initial.length) b.apply(initial)
    expect(b.apply(updates)).toEqual(patch)
    expect(b.lines).toEqual(lines)
  })

  it('caps the buffer and reports removed lines', () => {
    const b = new ConsoleBuffer(3)
    b.apply([a('1'), a('2'), a('3')])
    expect(b.apply([a('4'), a('5')])).toEqual({ removed: 2, updateLast: null, appended: ['4', '5'], reset: false })
    expect(b.lines).toEqual(['3', '4', '5'])
  })

  it('resets when a batch replaces every rendered line', () => {
    const b = new ConsoleBuffer(2)
    b.apply([a('1'), a('2')])
    const patch = b.apply([u('2b'), a('3'), a('4'), a('5')])
    expect(patch.reset).toBe(true)
    expect(patch.removed).toBe(2)
    expect(patch.updateLast).toBeNull()
    expect(patch.appended).toEqual(['4', '5'])
    expect(b.lines).toEqual(['4', '5'])
  })

  it('drops overflow of a single huge batch before rendering', () => {
    const b = new ConsoleBuffer(2)
    const patch = b.apply([a('1'), a('2'), a('3')])
    expect(patch).toEqual({ removed: 0, updateLast: null, appended: ['2', '3'], reset: false })
    expect(b.length).toBe(2)
  })

  it('clear empties the buffer', () => {
    const b = new ConsoleBuffer()
    b.apply([a('1')])
    b.clear()
    expect(b.length).toBe(0)
  })
})

describe('CommandHistory', () => {
  it('walks back and forth and restores the draft', () => {
    const h = new CommandHistory()
    h.push('say 1')
    h.push('say 2')
    expect(h.previous('typing')).toBe('say 2')
    expect(h.previous()).toBe('say 1')
    expect(h.previous()).toBeNull()
    expect(h.next()).toBe('say 2')
    expect(h.next()).toBe('typing')
    expect(h.next()).toBeNull()
  })

  it('ignores empty and consecutive duplicate commands', () => {
    const h = new CommandHistory()
    h.push('')
    h.push('   ')
    h.push('list')
    h.push('list')
    expect(h.entries).toEqual(['list'])
  })

  it('keeps at most max entries', () => {
    const h = new CommandHistory(2)
    h.push('a')
    h.push('b')
    h.push('c')
    expect(h.entries).toEqual(['b', 'c'])
  })

  it('previous on empty history does nothing', () => {
    expect(new CommandHistory().previous('x')).toBeNull()
  })
})

describe('isScrolledToBottom', () => {
  it.each([
    [{ scrollHeight: 1000, scrollTop: 600, clientHeight: 400 }, true],
    [{ scrollHeight: 1000, scrollTop: 590, clientHeight: 400 }, true],
    [{ scrollHeight: 1000, scrollTop: 100, clientHeight: 400 }, false],
    [null, true]
  ])('%o -> %s', (el, expected) => {
    expect(isScrolledToBottom(el)).toBe(expected)
  })
})
