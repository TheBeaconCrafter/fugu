import { readFileSync } from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import { describe, expect, it } from 'vitest'
import { contrast } from '@/utils/theme'
import { hex2rgba, rgba2hex } from '@/utils/colors'
import manifest from './manifest.json'

// Guards the accessibility of the Fugu colour tokens. The tokens live in
// _tokens.scss, this test reads the per mode mixins from there and checks the
// APCA lightness contrast (Lc) of the important text/background pairs.
// Thresholds follow the APCA "bronze" guidance:
//   Lc 90 body text, Lc 60 secondary text, Lc 45 large/bold or hints,
//   Lc 30 placeholders and disabled-ish text.

const dir = path.dirname(fileURLToPath(import.meta.url))
const tokensScss = readFileSync(path.join(dir, '_tokens.scss'), 'utf8')

function mixinBody(name) {
  const start = tokensScss.indexOf(`@mixin ${name} {`)
  if (start === -1) throw new Error(`mixin ${name} not found`)
  const end = tokensScss.indexOf('\n}', start)
  return tokensScss.slice(start, end)
}

function readMode(name) {
  const body = mixinBody(name)
  const vars = {}
  for (const m of body.matchAll(/--([a-z-]+):\s*(#[0-9a-fA-F]{3,8})\s*;/g)) {
    vars[m[1]] = m[2]
  }
  for (const m of body.matchAll(/@include status\(([a-z]+),\s*(#[0-9a-fA-F]{3,8})/g)) {
    vars[m[1]] = m[2]
  }
  const accent = body.match(/@include accent-derived\((#[0-9a-fA-F]{3,6}),\s*(\d+)%\)/)
  vars.accentMix = { color: accent[1], amount: Number(accent[2]) / 100 }
  return vars
}

function expand(hex) {
  if (hex.length === 4) return '#' + hex.slice(1).split('').map(c => c + c).join('')
  return hex
}

// mimics `color-mix(in srgb, a (1-amount), b amount)`
function mix(a, b, amount) {
  const ca = hex2rgba(expand(a))
  const cb = hex2rgba(expand(b))
  return rgba2hex([0, 1, 2].map(i => Math.round(ca[i] * (1 - amount) + cb[i] * amount)).concat([1])).slice(0, 7)
}

const accent = manifest.settings.color.default
const accentFgOptions = manifest.settings.color.derive.find(d => d.var === '--text-primary').options
// same selection logic as utils/theme.js deriveContrast with foreground: true
const accentFg = accentFgOptions
  .map(o => [o, contrast(o, accent)])
  .reduce((a, b) => (a[1] >= b[1] ? a : b))[0]

const modes = {
  dark: readMode('tokens-dark'),
  light: readMode('tokens-light'),
  'dark-highcontrast': readMode('tokens-dark-highcontrast')
}

describe('Fugu colour tokens', () => {
  it('uses the Fugu accent by default', () => {
    expect(accent).toBe('#0f9a8e')
  })

  it('has readable text on the accent colour', () => {
    expect(contrast(accentFg, accent)).toBeGreaterThanOrEqual(60)
  })

  for (const [mode, t] of Object.entries(modes)) {
    describe(mode, () => {
      const cases = [
        ['fg on surface', t.fg, t.surface, 90],
        ['fg on bg', t.fg, t.bg, 90],
        ['fg-muted on surface', t['fg-muted'], t.surface, 60],
        ['fg-muted on bg', t['fg-muted'], t.bg, 60],
        ['fg-subtle on surface', t['fg-subtle'], t.surface, 40],
        ['fg-subtle on surface-hover', t['fg-subtle'], t['surface-hover'], 35],
        ['inverse fg on fg (tooltips)', t['fg-on-inverse'], t.fg, 90],
        ['accent-text on surface', mix(accent, t.accentMix.color, t.accentMix.amount), t.surface, 55],
        ['success on surface', t.success, t.surface, 45],
        ['warning on surface', t.warning, t.surface, 45],
        ['error on surface', t.error, t.surface, 45],
        ['info on surface', t.info, t.surface, 45]
      ]
      it.each(cases)('%s (%s on %s) reaches Lc %i', (_, fg, bg, min) => {
        expect(fg, 'token missing').toBeTruthy()
        expect(bg, 'token missing').toBeTruthy()
        expect(contrast(fg, bg)).toBeGreaterThanOrEqual(min)
      })
    })
  }
})
