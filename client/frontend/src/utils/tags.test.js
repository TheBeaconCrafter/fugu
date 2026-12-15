import { describe, expect, it } from 'vitest'
import { addTag } from './tags.js'

describe('addTag', () => {
  it.each([
    [[], 'a', ['a']],
    [['a'], ' b ', ['a', 'b']],
    [['a'], 'a', ['a']],
    [['a'], 'b, c,,a', ['a', 'b', 'c']],
    [[], '', []]
  ])('%o + %o', (list, text, want) => {
    expect(addTag(list, text)).toEqual(want)
  })

  it('returns the same array when nothing changes', () => {
    const list = ['a']
    expect(addTag(list, 'a')).toBe(list)
    expect(addTag(list, '  ')).toBe(list)
  })
})
