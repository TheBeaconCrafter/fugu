import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  PANEL_ICON_MAX_LENGTH,
  applyPalettePreset,
  hasPersonalTheme,
  isValidPanelIcon,
  panelSettings,
  personalOverrides,
  personalThemeSettings,
  readPanelIcon,
  resizePanelIcon,
  resolveTheme
} from './panelAppearance'
import defaultManifest from '@/themes/default/manifest.json'

const ICON = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='

describe('panel icon validation', () => {
  it.each([
    [ICON, true],
    ['', false],
    [undefined, false],
    [42, false],
    ['data:image/jpeg;base64,/9j/4AAQ', false],
    ['data:image/png;base64,AAAA', false],
    ['data:image/svg+xml;base64,PHN2Zz4=', false],
    ['javascript:alert(1)', false],
    [ICON + '"><script>', false],
    ['data:image/png;base64,iVBORw0KGgo' + 'A'.repeat(PANEL_ICON_MAX_LENGTH), false]
  ])('%#: valid=%s', (icon, valid) => {
    expect(isValidPanelIcon(icon)).toBe(valid)
  })

  it('reads the icon from the stored theme settings', () => {
    expect(readPanelIcon(JSON.stringify({ mode: 'mode-dark', panelIcon: ICON }))).toBe(ICON)
    expect(readPanelIcon({ panelIcon: ICON })).toBe(ICON)
  })

  it.each([
    ['missing', '{"mode":"mode-dark"}'],
    ['invalid', '{"panelIcon":"https://example.com/x.png"}'],
    ['broken json', '{'],
    ['array', '[1]'],
    ['null', 'null'],
    ['empty', ''],
    ['undefined', undefined]
  ])('falls back to the built-in mark when %s', (_, stored) => {
    expect(readPanelIcon(stored)).toBe('')
  })
})

describe('panel icon persistence', () => {
  it('stores the icon next to the theme defaults', () => {
    const stored = panelSettings('{"palette":"palette-harbor","color":"#376acb"}', ICON)
    expect(JSON.parse(stored)).toEqual({ palette: 'palette-harbor', color: '#376acb', panelIcon: ICON })
    expect(readPanelIcon(stored)).toBe(ICON)
  })

  it('accepts settings as an object', () => {
    expect(JSON.parse(panelSettings({ mode: 'mode-light' }, ICON))).toEqual({ mode: 'mode-light', panelIcon: ICON })
  })

  it('resets to the built-in mark with an empty icon', () => {
    const stored = panelSettings(JSON.stringify({ mode: 'mode-light', panelIcon: ICON }), '')
    expect(JSON.parse(stored)).toEqual({ mode: 'mode-light' })
    expect(readPanelIcon(stored)).toBe('')
  })

  it('never stores an invalid icon', () => {
    expect(JSON.parse(panelSettings({ mode: 'mode-light' }, 'data:image/svg+xml;base64,PHN2Zz4='))).toEqual({ mode: 'mode-light' })
  })

  it('survives broken stored settings', () => {
    expect(JSON.parse(panelSettings('not json', ICON))).toEqual({ panelIcon: ICON })
  })

  it('keeps the icon out of personal settings', () => {
    expect(personalThemeSettings(JSON.stringify({ mode: 'mode-dark', panelIcon: ICON }))).toEqual({ mode: 'mode-dark' })
  })
})

describe('resizePanelIcon', () => {
  afterEach(() => vi.unstubAllGlobals())

  function stubCanvas(dataUrl, { width = 200, height = 100 } = {}) {
    const close = vi.fn()
    const drawImage = vi.fn()
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width, height, close })))
    const canvas = { getContext: () => ({ drawImage }), toDataURL: vi.fn(() => dataUrl) }
    vi.stubGlobal('document', { createElement: vi.fn(() => canvas) })
    return { close, drawImage, canvas }
  }

  it.each([
    ['svg', { type: 'image/svg+xml', size: 10 }],
    ['gif', { type: 'image/gif', size: 10 }],
    ['too large', { type: 'image/png', size: 2 * 1024 * 1024 + 1 }],
    ['missing', undefined]
  ])('rejects %s files before decoding', async (_, file) => {
    const bitmap = vi.fn()
    vi.stubGlobal('createImageBitmap', bitmap)
    await expect(resizePanelIcon(file)).rejects.toThrow('Invalid image')
    expect(bitmap).not.toHaveBeenCalled()
  })

  it('scales into a centered 96x96 PNG', async () => {
    const { close, drawImage, canvas } = stubCanvas(ICON)
    await expect(resizePanelIcon({ type: 'image/jpeg', size: 1000 })).resolves.toBe(ICON)
    expect(canvas.width).toBe(96)
    expect(canvas.height).toBe(96)
    expect(drawImage).toHaveBeenCalledWith(expect.anything(), 0, 24, 96, 48)
    expect(canvas.toDataURL).toHaveBeenCalledWith('image/png')
    expect(close).toHaveBeenCalled()
  })

  it('rejects a result the panel would not load again', async () => {
    const { close } = stubCanvas('data:image/png;base64,iVBORw0KGgo' + 'A'.repeat(PANEL_ICON_MAX_LENGTH))
    await expect(resizePanelIcon({ type: 'image/png', size: 1000 })).rejects.toThrow('Invalid image')
    expect(close).toHaveBeenCalled()
  })

  it('rejects images without dimensions', async () => {
    const { close } = stubCanvas(ICON, { width: 0, height: 0 })
    await expect(resizePanelIcon({ type: 'image/webp', size: 1000 })).rejects.toThrow('Invalid image')
    expect(close).toHaveBeenCalled()
  })
})

describe('palette presets', () => {
  const definitions = () => {
    const defs = structuredClone(defaultManifest.settings)
    defs.palette.current = 'palette-fugu'
    defs.color.current = '#0f9a8e'
    defs.mode.current = 'mode-auto'
    return defs
  }

  it('built-in manifest offers palettes with accents and a default', () => {
    const palette = defaultManifest.settings.palette
    expect(palette.type).toBe('class')
    expect(palette.options.filter(o => o.default)).toHaveLength(1)
    for (const option of palette.options) expect(option.accent).toMatch(/^#[0-9a-f]{6}$/i)
    expect(palette.options.find(o => o.default).accent).toBe(defaultManifest.settings.color.default)
    expect(palette.options.map(o => o.value)).toEqual(['palette-fugu', 'palette-harbor', 'palette-woodland', 'palette-ember', 'palette-crimson'])
    expect(palette.options.find(o => o.value === 'palette-crimson')).toMatchObject({ label: 'Crimson', accent: '#880000' })
  })

  it.each(defaultManifest.settings.palette.options.map(o => [o.value, o.accent]))('%s moves the accent to %s', (value, accent) => {
    const before = definitions()
    const after = applyPalettePreset(before, 'palette', { ...before.palette, current: value })
    expect(after.palette.current).toBe(value)
    expect(after.color.current).toBe(accent)
    // the previous state is not mutated, so a discard can restore it
    expect(before.color.current).toBe('#0f9a8e')
    expect(before.palette.current).toBe('palette-fugu')
  })

  it('leaves the accent alone for other settings', () => {
    const before = definitions()
    const after = applyPalettePreset(before, 'mode', { ...before.mode, current: 'mode-dark' })
    expect(after.mode.current).toBe('mode-dark')
    expect(after.color).toBe(before.color)
  })

  it('keeps a custom colour after picking a palette', () => {
    let s = applyPalettePreset(definitions(), 'palette', { ...definitions().palette, current: 'palette-ember' })
    s = applyPalettePreset(s, 'color', { ...s.color, current: '#123456' })
    expect(s.palette.current).toBe('palette-ember')
    expect(s.color.current).toBe('#123456')
  })

  it('tolerates themes without a colour setting or unknown presets', () => {
    const palette = { type: 'class', options: [{ value: 'a', accent: '#111111' }], current: 'a' }
    expect(applyPalettePreset({ palette }, 'palette', palette)).toEqual({ palette })
    const defs = definitions()
    expect(applyPalettePreset(defs, 'palette', { ...defs.palette, current: 'nope' }).color.current).toBe('#0f9a8e')
  })
})

describe('admin defaults and personal overrides', () => {
  const admin = JSON.stringify({ palette: 'palette-harbor', color: '#376acb', mode: 'mode-dark', panelIcon: ICON })

  it('applies the admin defaults when the user has no settings', () => {
    expect(resolveTheme({ defaultTheme: 'PufferPanel', defaultSettings: admin })).toEqual({
      theme: 'PufferPanel',
      settings: { palette: 'palette-harbor', color: '#376acb', mode: 'mode-dark' }
    })
  })

  it('puts personal overrides on top of the admin defaults', () => {
    const res = resolveTheme({ userTheme: 'PufferPanel', userSettings: '{"mode":"mode-light"}', defaultTheme: 'PufferPanel', defaultSettings: admin })
    expect(res.settings).toEqual({ palette: 'palette-harbor', color: '#376acb', mode: 'mode-light' })
  })

  it('uses only personal settings on a different theme', () => {
    const res = resolveTheme({ userTheme: 'Other', userSettings: '{"mode":"mode-light"}', defaultTheme: 'PufferPanel', defaultSettings: admin })
    expect(res).toEqual({ theme: 'Other', settings: { mode: 'mode-light' } })
  })

  it('ignores broken personal settings and a personal panel icon', () => {
    expect(resolveTheme({ userSettings: '{', defaultSettings: admin }).settings.mode).toBe('mode-dark')
    expect(resolveTheme({ userSettings: JSON.stringify({ panelIcon: ICON }), defaultSettings: '{}' }).settings).toEqual({})
  })

  it('defaults to the built-in theme', () => {
    expect(resolveTheme({}).theme).toBe('PufferPanel')
  })

  it('stores only what differs from the panel defaults', () => {
    const definitions = { palette: { current: 'palette-fugu' }, color: { current: '#0f9a8e' }, mode: { current: 'mode-auto' }, listType: { current: 'list-type-grid' } }
    const chosen = { palette: 'palette-harbor', color: '#376acb', mode: 'mode-light', listType: 'list-type-grid', panelIcon: ICON }
    // palette and colour equal the admin defaults, listType equals the manifest default
    expect(personalOverrides(chosen, definitions, admin)).toEqual({ mode: 'mode-light' })
    // without admin defaults, compare with the manifest
    expect(personalOverrides(chosen, definitions, '{}')).toEqual({ palette: 'palette-harbor', color: '#376acb', mode: 'mode-light' })
  })

  it('round-trips: saved overrides resolve back to the chosen settings', () => {
    const definitions = { palette: { current: 'palette-fugu' }, color: { current: '#0f9a8e' }, mode: { current: 'mode-auto' } }
    const chosen = { palette: 'palette-ember', color: '#b44931', mode: 'mode-dark' }
    const stored = JSON.stringify(personalOverrides(chosen, definitions, admin))
    const { settings } = resolveTheme({ userTheme: 'PufferPanel', userSettings: stored, defaultTheme: 'PufferPanel', defaultSettings: admin })
    expect(settings).toEqual(chosen)
  })

  it('admin changes reach users who did not override that setting', () => {
    const definitions = { palette: { current: 'palette-fugu' }, color: { current: '#0f9a8e' }, mode: { current: 'mode-auto' } }
    const stored = JSON.stringify(personalOverrides({ palette: 'palette-harbor', color: '#376acb', mode: 'mode-light' }, definitions, admin))
    const newAdmin = JSON.stringify({ palette: 'palette-woodland', color: '#32775b', mode: 'mode-dark' })
    const { settings } = resolveTheme({ userTheme: 'PufferPanel', userSettings: stored, defaultTheme: 'PufferPanel', defaultSettings: newAdmin })
    expect(settings).toEqual({ palette: 'palette-woodland', color: '#32775b', mode: 'mode-light' })
  })
})

describe('hasPersonalTheme', () => {
  it('is false for a user who follows the panel theme', () => {
    expect(hasPersonalTheme({ defaultTheme: 'PufferPanel' })).toBe(false)
    // what resetToPanelTheme stores
    expect(hasPersonalTheme({ userTheme: '', userSettings: '{}', defaultTheme: 'PufferPanel' })).toBe(false)
    expect(hasPersonalTheme({ userTheme: 'PufferPanel', userSettings: '{}', defaultTheme: 'PufferPanel' })).toBe(false)
    expect(hasPersonalTheme({ userTheme: 'PufferPanel', userSettings: '{' })).toBe(false)
    // the panel icon never belongs to a user
    expect(hasPersonalTheme({ userSettings: JSON.stringify({ panelIcon: ICON }) })).toBe(false)
  })

  it('is true for own settings or another theme', () => {
    expect(hasPersonalTheme({ userTheme: 'PufferPanel', userSettings: '{"palette":"palette-crimson"}', defaultTheme: 'PufferPanel' })).toBe(true)
    expect(hasPersonalTheme({ userTheme: 'Other', userSettings: '{}', defaultTheme: 'PufferPanel' })).toBe(true)
  })

  it('makes resolveTheme fall back to the admin defaults after a reset', () => {
    const admin = JSON.stringify({ palette: 'palette-crimson', color: '#880000' })
    expect(resolveTheme({ userTheme: '', userSettings: '{}', defaultTheme: 'PufferPanel', defaultSettings: admin }))
      .toEqual({ theme: 'PufferPanel', settings: { palette: 'palette-crimson', color: '#880000' } })
  })
})
