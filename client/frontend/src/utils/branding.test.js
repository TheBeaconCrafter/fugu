import { describe, expect, it } from 'vitest'
import { DEFAULT_THEME_ID, PRODUCT_NAME, displayBrandName, isDefaultBrandName, themeDisplayName, themeOptions } from './branding'

describe('branding', () => {
  it.each([
    [undefined, true, 'Fugu'],
    [null, true, 'Fugu'],
    ['', true, 'Fugu'],
    ['   ', true, 'Fugu'],
    ['PufferPanel', true, 'Fugu'],
    ['pufferpanel', true, 'Fugu'],
    ['Fugu', true, 'Fugu'],
    [' fugu ', true, 'Fugu'],
    ['My Game Host', false, 'My Game Host'],
    ['  Padded Name  ', false, 'Padded Name'],
    ['PufferPanel Staging', false, 'PufferPanel Staging']
  ])('name %j -> default %s, display %j', (input, isDefault, display) => {
    expect(isDefaultBrandName(input)).toBe(isDefault)
    expect(displayBrandName(input)).toBe(display)
  })

  it('names the product Fugu', () => {
    expect(PRODUCT_NAME).toBe('Fugu')
  })
})

describe('theme names', () => {
  it('keeps the stored default theme id', () => {
    expect(DEFAULT_THEME_ID).toBe('PufferPanel')
  })

  it.each([
    ['PufferPanel', 'Fugu'],
    ['MyTheme', 'MyTheme'],
    ['pufferpanel', 'pufferpanel']
  ])('%s is shown as %s', (id, label) => {
    expect(themeDisplayName(id)).toBe(label)
  })

  it('builds dropdown options with ids as values', () => {
    expect(themeOptions(['MyTheme', 'PufferPanel'])).toEqual([
      { value: 'MyTheme', label: 'MyTheme' },
      { value: 'PufferPanel', label: 'Fugu' }
    ])
  })
})
