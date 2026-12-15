import { describe, expect, it } from 'vitest'
import { PRODUCT_NAME, displayBrandName, isDefaultBrandName } from './branding'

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
