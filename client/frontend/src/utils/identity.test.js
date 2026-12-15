import { describe, expect, it } from 'vitest'
import {
  canCrop,
  canEditIdentity,
  cropImageStyle,
  cropOutputSize,
  cropRect,
  identityErrorKey,
  imageFileError,
  isValidSlug,
  nicknameError,
  nodeDisplayName,
  nodeSecondaryName,
  panCrop,
  normalizeSlug,
  serverRouteId,
  slugError,
  suggestSlug
} from './identity'

describe('slugError', () => {
  it.each([
    ['', null],
    ['   ', null],
    ['survival-smp', null],
    ['Survival-SMP', null],
    ['  abc  ', null],
    ['a1b', null],
    ['ab', 'length'],
    ['a'.repeat(49), 'length'],
    ['a'.repeat(48), null],
    ['-abc', 'format'],
    ['abc-', 'format'],
    ['ab--cd', 'format'],
    ['ab_cd', 'format'],
    ['ab cd', 'format'],
    ['café', 'format'],
    ['admin', 'reserved'],
    ['by-slug', 'reserved'],
    ['NEW', 'reserved'],
    ['deadbeef', 'reserved'],
    ['deadbeef1', null]
  ])('%j -> %j', (input, expected) => {
    expect(slugError(input)).toBe(expected)
  })

  it('treats non strings as empty', () => {
    expect(slugError(undefined)).toBe(null)
    expect(normalizeSlug(42)).toBe('')
  })
})

describe('isValidSlug', () => {
  it('rejects empty and invalid slugs', () => {
    expect(isValidSlug('')).toBe(false)
    expect(isValidSlug('ab')).toBe(false)
    expect(isValidSlug('my-server')).toBe(true)
  })
})

describe('suggestSlug', () => {
  it.each([
    ['Survival SMP #2', 'survival-smp-2'],
    ['  Café Créatif  ', 'cafe-creatif'],
    ['Admin', ''],
    ['!!', ''],
    ['a', ''],
    [null, ''],
    ['x'.repeat(30) + ' ' + 'y'.repeat(30), 'x'.repeat(30) + '-' + 'y'.repeat(17)]
  ])('%j -> %j', (name, expected) => {
    expect(suggestSlug(name)).toBe(expected)
  })

  it('never ends in a hyphen after truncating', () => {
    const slug = suggestSlug('a'.repeat(47) + ' b')
    expect(slug).toBe('a'.repeat(47))
  })
})

describe('serverRouteId', () => {
  it('prefers the slug', () => {
    expect(serverRouteId({ id: 'ab12cd34', slug: 'smp' })).toBe('smp')
    expect(serverRouteId({ id: 'ab12cd34' })).toBe('ab12cd34')
    expect(serverRouteId(null)).toBe('')
  })
})

describe('node names', () => {
  it.each([
    [{ displayName: 'Box', nickname: 'Box', name: 'node-1' }, 'Box'],
    [{ nickname: 'Box', name: 'node-1' }, 'Box'],
    [{ name: 'node-1', publicHost: 'h' }, 'node-1'],
    [{ publicHost: 'h' }, 'h'],
    [null, '']
  ])('display name of %j', (node, expected) => {
    expect(nodeDisplayName(node)).toBe(expected)
  })

  it('shows the technical name and host under a nickname', () => {
    expect(nodeSecondaryName({ nickname: 'Box', displayName: 'Box', name: 'node-1', publicHost: 'h.example', publicPort: 8080 }))
      .toBe('node-1 · h.example:8080')
  })

  it('shows only the host without a nickname', () => {
    expect(nodeSecondaryName({ nickname: '', displayName: 'node-1', name: 'node-1', publicHost: 'h.example', publicPort: 8080 }))
      .toBe('h.example:8080')
    expect(nodeSecondaryName({ displayName: 'node-1', name: 'node-1' })).toBe('')
    expect(nodeSecondaryName(null)).toBe('')
  })
})

describe('nicknameError', () => {
  it.each([
    ['', null],
    ['Basement box 🐡', null],
    ['  padded  ', null],
    ['x'.repeat(100), null],
    ['x'.repeat(101), 'length'],
    ['line\nbreak', 'printable'],
    ['tab\there', 'printable']
  ])('%j -> %j', (value, expected) => {
    expect(nicknameError(value)).toBe(expected)
  })

  it('counts emoji as one character', () => {
    expect(nicknameError('🐡'.repeat(100))).toBe(null)
  })
})

describe('imageFileError', () => {
  const file = (type, size) => ({ type, size })
  it.each([
    [file('image/png', 1000), 'banner', null],
    [file('image/webp', 5 * 1024 * 1024), 'banner', null],
    [file('image/jpeg', 5 * 1024 * 1024 + 1), 'banner', 'size'],
    [file('image/gif', 1024 * 1024), 'icon', null],
    [file('image/png', 1024 * 1024 + 1), 'icon', 'size'],
    [file('image/svg+xml', 10), 'icon', 'type'],
    [file('', 10), 'banner', 'type'],
    [file('image/png', 10), 'avatar', 'type'],
    [null, 'banner', 'type']
  ])('%j as %s -> %j', (f, kind, expected) => {
    expect(imageFileError(f, kind)).toBe(expected)
  })

  it('crops only still formats', () => {
    expect(canCrop({ type: 'image/png' })).toBe(true)
    expect(canCrop({ type: 'image/jpeg' })).toBe(true)
    expect(canCrop({ type: 'image/gif' })).toBe(false)
    expect(canCrop({ type: 'image/webp' })).toBe(false)
    expect(canCrop(null)).toBe(false)
  })
})

describe('cropRect', () => {
  it('covers a wide frame with a square image, centered', () => {
    expect(cropRect(900, 900, 3)).toEqual({ sx: 0, sy: 300, sw: 900, sh: 300 })
  })

  it('covers a square frame with a wide image', () => {
    expect(cropRect(1600, 900, 1)).toEqual({ sx: 350, sy: 0, sw: 900, sh: 900 })
  })

  it('moves the window with x and y', () => {
    expect(cropRect(900, 900, 3, { y: 0 })).toEqual({ sx: 0, sy: 0, sw: 900, sh: 300 })
    expect(cropRect(900, 900, 3, { y: 1 })).toEqual({ sx: 0, sy: 600, sw: 900, sh: 300 })
    expect(cropRect(1600, 900, 1, { x: 1 })).toEqual({ sx: 700, sy: 0, sw: 900, sh: 900 })
  })

  it('zooms into the window', () => {
    expect(cropRect(1200, 400, 3, { zoom: 2 })).toEqual({ sx: 300, sy: 100, sw: 600, sh: 200 })
  })

  it('clamps bad input', () => {
    expect(cropRect(1200, 400, 3, { zoom: 0.2, x: 7, y: -1 })).toEqual({ sx: 0, sy: 0, sw: 1200, sh: 400 })
    expect(cropRect(1200, 400, 3, { zoom: 'x', x: NaN })).toEqual({ sx: 0, sy: 0, sw: 1200, sh: 400 })
  })
})

describe('cropOutputSize', () => {
  it('uses the target size for large crops', () => {
    expect(cropOutputSize({ sw: 3000, sh: 1000 }, 'banner')).toEqual({ width: 1500, height: 500 })
    expect(cropOutputSize({ sw: 800, sh: 800 }, 'icon')).toEqual({ width: 256, height: 256 })
  })

  it('never upscales', () => {
    expect(cropOutputSize({ sw: 600, sh: 200 }, 'banner')).toEqual({ width: 600, height: 200 })
    expect(cropOutputSize({ sw: 64, sh: 64 }, 'icon')).toEqual({ width: 64, height: 64 })
  })
})

describe('identityErrorKey', () => {
  it('maps the codes the api client throws', () => {
    expect(identityErrorKey({ status: 409, code: 'ErrSlugTaken' })).toBe('errors.ErrSlugTaken')
    expect(identityErrorKey({ status: 400, code: 'ErrImageDimensions' })).toBe('errors.ErrImageDimensions')
  })

  it('reads raw axios errors', () => {
    expect(identityErrorKey({ response: { status: 400, data: { error: { code: 'ErrSlugReserved' } } } })).toBe('errors.ErrSlugReserved')
  })

  it('falls back to the status, then to unknown', () => {
    expect(identityErrorKey({ status: 413 })).toBe('errors.ErrImageTooLarge')
    expect(identityErrorKey({ response: { status: 415 } })).toBe('errors.ErrImageType')
    expect(identityErrorKey({ status: 500, code: 'ErrDatabase' })).toBe('errors.ErrUnknownError')
    expect(identityErrorKey(undefined)).toBe('errors.ErrUnknownError')
  })
})

describe('canEditIdentity', () => {
  const server = scopes => ({ hasScope: s => scopes.indexOf(s) !== -1 })
  it('accepts either scope', () => {
    expect(canEditIdentity(server(['server.identity.edit']))).toBe(true)
    expect(canEditIdentity(server(['server.name.edit']))).toBe(true)
    expect(canEditIdentity(server(['server.view']))).toBe(false)
    expect(canEditIdentity({})).toBe(false)
    expect(canEditIdentity(null)).toBe(false)
  })
})

describe('cropImageStyle', () => {
  it('scales and shifts the image so the crop fills the frame', () => {
    const rect = cropRect(900, 900, 3)
    expect(cropImageStyle(900, 900, rect, 300)).toEqual({ width: 300, height: 300, left: -0, top: -100 })
  })
})

describe('panCrop', () => {
  it('moves the window against the drag direction', () => {
    // 900x900 in a 300px wide 3:1 frame: 200px of vertical overflow
    expect(panCrop({ zoom: 1, x: 0.5, y: 0.5 }, 0, 100, 900, 900, 3, 300)).toEqual({ zoom: 1, x: 0.5, y: 0 })
    expect(panCrop({ zoom: 1, x: 0.5, y: 0.5 }, 0, -50, 900, 900, 3, 300)).toEqual({ zoom: 1, x: 0.5, y: 0.75 })
  })

  it('clamps at the edges and centers axes without overflow', () => {
    expect(panCrop({ zoom: 1, x: 0.5, y: 0.5 }, 999, -999, 900, 900, 3, 300)).toEqual({ zoom: 1, x: 0.5, y: 1 })
  })

  it('pans horizontally when zoomed', () => {
    const v = panCrop({ zoom: 2, x: 0.5, y: 0.5 }, -150, 0, 1200, 400, 3, 300)
    expect(v.x).toBeCloseTo(1)
  })
})
