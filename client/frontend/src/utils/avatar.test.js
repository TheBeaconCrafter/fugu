import { describe, expect, it } from 'vitest'
import {
  avatarHue,
  centeredOffset,
  checkUpload,
  clampOffset,
  coverScale,
  dataUrlToBlob,
  encodeWithinLimit,
  gravatarUrl,
  listAvatarSrc,
  initialsFor,
  pictureFileName,
  sourceRect,
  zoomOffset
} from './avatar'

describe('initialsFor', () => {
  it.each([
    ['Ada Lovelace', 'AL'],
    ['admin', 'A'],
    ['jean-luc picard', 'JP'],
    ['first.last', 'F'],
    ['x', 'X'],
    ['  ', '?'],
    [undefined, '?'],
    ['élodie durand', 'ÉD'],
    ['🐡 fugu', '🐡F'],
    ['  Grace   Brewster Hopper ', 'GH']
  ])('%j -> %j', (name, expected) => {
    expect(initialsFor(name)).toBe(expected)
  })
})

describe('avatarHue', () => {
  it('is stable and in range', () => {
    expect(avatarHue('admin')).toBe(avatarHue('admin'))
    for (const s of ['a', 'admin', 'someone@example.com', '']) {
      const h = avatarHue(s)
      expect(h).toBeGreaterThanOrEqual(0)
      expect(h).toBeLessThan(360)
    }
    expect(avatarHue('admin')).not.toBe(avatarHue('alice'))
    // same formula as UserAvatar.vue: ((h * 31 + c) >>> 0) * 137 % 360
    expect(avatarHue('ab')).toBe(((97 * 31 + 98) * 137) % 360)
  })
})

describe('gravatarUrl', () => {
  it('hashes the trimmed lowercase email and asks for a 404 fallback', () => {
    // md5("admin@fugu.local")
    expect(gravatarUrl('  Admin@Fugu.local ', 64))
      .toBe('https://www.gravatar.com/avatar/354cf601b865b5e630d2f1578de58d03?d=404&s=64')
    expect(gravatarUrl('a@b.c')).toMatch(/^https:\/\/www\.gravatar\.com\/avatar\/[0-9a-f]{32}\?d=404&s=80$/)
  })
})

describe('crop geometry', () => {
  const view = 200

  it.each([
    [400, 200, 1],
    [200, 400, 1],
    [1000, 500, 0.4],
    [100, 100, 2]
  ])('coverScale(%i, %i) = %f', (w, h, expected) => {
    expect(coverScale(w, h, view)).toBeCloseTo(expected)
  })

  it('guards against empty pictures', () => {
    expect(coverScale(0, 100, view)).toBe(1)
  })

  it('keeps the picture covering the viewport', () => {
    // 400x200 at scale 1: x may go from -200 to 0, y must stay 0
    expect(clampOffset({ x: 50, y: 30 }, 400, 200, view, 1)).toEqual({ x: 0, y: 0 })
    expect(clampOffset({ x: -500, y: -30 }, 400, 200, view, 1)).toEqual({ x: -200, y: 0 })
    expect(clampOffset({ x: -120, y: 0 }, 400, 200, view, 1)).toEqual({ x: -120, y: 0 })
    expect(clampOffset(undefined, 400, 200, view, 1)).toEqual({ x: 0, y: 0 })
  })

  it('centres the picture', () => {
    expect(centeredOffset(400, 200, view, 1)).toEqual({ x: -100, y: 0 })
  })

  it('keeps the centre point while zooming', () => {
    // centre of view (100,100) maps to picture point (200,100) at scale 1 with x=-100
    const o = zoomOffset({ x: -100, y: 0 }, 1, 2, view)
    // at scale 2 that picture point is at 400,200 -> offset must be -300,-100
    expect(o).toEqual({ x: -300, y: -100 })
  })

  it.each([
    // w, h, scale, offset, expected rect
    [400, 200, 1, { x: -100, y: 0 }, { sx: 100, sy: 0, size: 200 }],
    [400, 200, 2, { x: -300, y: -100 }, { sx: 150, sy: 50, size: 100 }],
    [400, 200, 1, { x: 999, y: 999 }, { sx: 0, sy: 0, size: 200 }],
    [1000, 500, 0.4, { x: -200, y: 0 }, { sx: 500, sy: 0, size: 500 }]
  ])('sourceRect(%i x %i @ %f)', (w, h, scale, offset, expected) => {
    const r = sourceRect(w, h, view, scale, offset)
    expect(r.sx).toBeCloseTo(expected.sx)
    expect(r.sy).toBeCloseTo(expected.sy)
    expect(r.size).toBeCloseTo(expected.size)
  })
})

describe('encodeWithinLimit', () => {
  it('returns the first encoding that fits', () => {
    const calls = []
    const encode = (size, quality) => {
      calls.push([size, quality])
      return 'x'.repeat(Math.round(size * size * quality / 4))
    }
    const res = encodeWithinLimit(encode, 2000)
    expect(res.url.length).toBeLessThanOrEqual(2000)
    expect(calls[0]).toEqual([128, 0.85])
    expect(res.size).toBe(96)
  })

  it('returns null when nothing fits', () => {
    expect(encodeWithinLimit(() => 'x'.repeat(10000), 100)).toBeNull()
  })

  it('ignores encoders that fail', () => {
    expect(encodeWithinLimit(() => undefined, 100)).toBeNull()
  })
})

describe('checkUpload', () => {
  it.each([
    [{ type: 'image/png', size: 1000 }, null],
    [{ type: 'image/jpeg', size: 10 * 1024 * 1024 }, null],
    [{ type: 'image/webp', size: 10 * 1024 * 1024 + 1 }, 'size'],
    [{ type: 'image/svg+xml', size: 10 }, 'type'],
    [{ type: 'application/pdf', size: 10 }, 'type'],
    [undefined, 'type']
  ])('%o -> %s', (file, expected) => {
    expect(checkUpload(file)).toBe(expected)
  })
})

describe('listAvatarSrc', () => {
  it('uses the uploaded picture url as is', () => {
    expect(listAvatarSrc({ source: 'upload', url: '/api/users/3/avatar?v=abc' }, 'a@b.c')).toBe('/api/users/3/avatar?v=abc')
  })
  it('adds the size to gravatar urls', () => {
    const url = 'https://www.gravatar.com/avatar/0123?d=404'
    expect(listAvatarSrc({ source: 'gravatar', url }, '', 20)).toBe(url + '&s=40')
    expect(listAvatarSrc({ source: 'gravatar', url }, '', 500)).toBe(url + '&s=256')
  })
  it('shows initials when the person picked them or nothing is known', () => {
    expect(listAvatarSrc({ source: 'initials' }, 'a@b.c')).toBe('')
    expect(listAvatarSrc({ source: 'upload', url: '' }, 'a@b.c')).toBe('')
    expect(listAvatarSrc(undefined, '')).toBe('')
  })
  it('ignores urls that do not belong to the panel or gravatar', () => {
    expect(listAvatarSrc({ source: 'upload', url: 'https://evil.example/x.png' }, '')).toBe('')
    expect(listAvatarSrc({ source: 'upload', url: 'javascript:alert(1)' }, '')).toBe('')
    expect(listAvatarSrc({ source: 'gravatar', url: 'https://evil.example/avatar' }, '')).toBe('')
    expect(listAvatarSrc({ source: 'other', url: '/api/users/1/avatar' }, '')).toBe('')
  })
  it('falls back to the gravatar of the email without an avatar ref', () => {
    expect(listAvatarSrc(null, ' A@B.c ', 16)).toBe(gravatarUrl('a@b.c', 32))
  })
})

describe('dataUrlToBlob', () => {
  it('decodes a base64 picture', async () => {
    const blob = dataUrlToBlob('data:image/png;base64,iVBORw0K')
    expect(blob.type).toBe('image/png')
    const bytes = new Uint8Array(await blob.arrayBuffer())
    expect(Array.from(bytes.slice(0, 4))).toEqual([0x89, 0x50, 0x4e, 0x47])
  })

  it.each([undefined, '', 'https://example.com/a.png', 'data:image/png,abc', 'data:image/png;base64,***'])('rejects %s', v => {
    expect(dataUrlToBlob(v)).toBeNull()
  })
})

describe('pictureFileName', () => {
  it('uses the extension of the type', () => {
    expect(pictureFileName('image/jpeg')).toBe('avatar.jpg')
    expect(pictureFileName('image/webp')).toBe('avatar.webp')
    expect(pictureFileName('text/plain')).toBe('avatar.png')
  })
})
