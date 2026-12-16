import { describe, expect, it } from 'vitest'
import { AnsiUp } from 'ansi_up'
import { formatConsoleLine, handleCarriageReturn, markDaemon } from './consoleLine'

describe('consoleLine', () => {
  it('escapes panelName in daemon marker to prevent XSS', () => {
    const ansiup = new AnsiUp()
    const payload = '"><img src=x onerror=alert(1)>'
    const out = formatConsoleLine(ansiup, '[DAEMON] Server started', payload)
    expect(out).not.toContain('<img')
    expect(out).toContain('data-name="&quot;&gt;&lt;img src=x onerror=alert(1)&gt;"')
    expect(out).toContain(' Server started')
  })

  it('resolves carriage returns before HTML conversion so ANSI spans are never sliced', () => {
    const ansiup = new AnsiUp()
    const out = formatConsoleLine(ansiup, '\u001b[31mLoading 10%\r\u001b[32mDone', 'Fugu')
    expect(out).toContain('Done')
    // Must not leave broken/sliced HTML fragments like `tyle="color:`
    expect(out).not.toMatch(/^(?!<span)[^<]*style=/)
  })

  it('escapes raw HTML in server output even with carriage returns', () => {
    const ansiup = new AnsiUp()
    const out = formatConsoleLine(ansiup, 'xxxxxxxxxx\r<script>alert(1)</script>', 'Fugu')
    expect(out).not.toContain('<script>')
    expect(out).toContain('&lt;script&gt;alert(1)&lt;/script&gt;')
  })

  it('handleCarriageReturn overwrites from start of line', () => {
    expect(handleCarriageReturn('abcdef\r123')).toBe('123def')
    expect(handleCarriageReturn('plain')).toBe('plain')
  })

  it('markDaemon leaves non-daemon lines untouched', () => {
    expect(markDaemon('hello', 'Fugu')).toBe('hello')
  })
})
