import fs from 'fs'
import { Buffer } from 'buffer'
import path from 'path'
import { fileURLToPath } from 'url'
import { describe, it, expect } from 'vitest'
import { compileTheme, iconCodepoints, fontFaceScss, findSubset, subsetName, FULL_FONT } from '../../../scripts/iconFont.mjs'

const frontend = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..')

describe('icon font subset', () => {
  const SUBSET_FONT = findSubset()
  const css = compileTheme()
  const codepoints = iconCodepoints(css)

  it('covers every icon of the default theme (run `yarn subset-icons` after changing icons)', () => {
    expect(codepoints.length).toBeGreaterThan(100)
    const generated = fs.readFileSync(path.join(frontend, 'src/themes/default/_icon-font.scss'), 'utf8')
    expect(generated).toBe(fontFaceScss(codepoints))
  })

  it('serves the full font for every other icon', () => {
    const scss = fontFaceScss([0xF0004, 0xF0005, 0xF0006, 0xF0010])
    expect(scss).toContain(`url('${SUBSET_FONT}')`)
    expect(scss).toContain('unicode-range: U+F0004-F0006, U+F0010;')
    expect(scss).toContain(`url('${FULL_FONT}')`)
    expect(scss).toContain('unicode-range: U+F0000-F0003, U+F0007-F000F, U+F0011-FFFFD;')
  })

  it('ships both fonts', () => {
    const subset = fs.statSync(path.join(frontend, 'public', SUBSET_FONT)).size
    const full = fs.statSync(path.join(frontend, 'public', FULL_FONT)).size
    expect(subset).toBeGreaterThan(1000)
    expect(subset * 10).toBeLessThan(full)
  })

  it('names the subset after its content, so a changed subset gets a new URL', () => {
    const bytes = fs.readFileSync(path.join(frontend, 'public', SUBSET_FONT))
    expect(SUBSET_FONT).toBe(subsetName(bytes))
    // the form web/static.go serves as immutable: name-<8 chars>.ext with an upper case letter or digit
    expect(path.basename(SUBSET_FONT)).toMatch(/^.+-(?=[A-Za-z0-9_-]*[A-Z0-9])[A-Za-z0-9_-]{8}\.woff2$/)
    expect(subsetName(Buffer.from('a'))).not.toBe(subsetName(Buffer.from('b')))
  })

  it('reads icons written as characters and as escapes', () => {
    expect(iconCodepoints('a{content:"\\f068c"}b{content:"\u{F0004}"}c{content:"x"}')).toEqual([0xF0004, 0xF068C])
  })
})
