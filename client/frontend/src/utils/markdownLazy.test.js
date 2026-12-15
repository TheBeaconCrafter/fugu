import { describe, expect, it } from 'vitest'
import { escapeHtml } from './markdownLazy'

describe('escapeHtml', () => {
  it.each([
    ['<b>x</b>', '&lt;b&gt;x&lt;/b&gt;'],
    ['a & "b" \'c\'', 'a &amp; &quot;b&quot; &#39;c&#39;'],
    [undefined, ''],
    [5, '5']
  ])('%s', (input, expected) => {
    expect(escapeHtml(input)).toBe(expected)
  })
})
