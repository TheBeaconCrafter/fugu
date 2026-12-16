// Profile picture helpers: initials fallback, crop geometry and encoding the
// cropped picture small enough for the user settings store. Pure functions,
// see avatar.test.js; the canvas work is done by the caller.

import md5 from 'js-md5'
import { MAX_VALUE_LENGTH } from './preferences'

// "Ada Lovelace" -> "AL", "admin" -> "A" (like the users list), "jean-luc picard" -> "JP"
export function initialsFor(name) {
  const clean = typeof name === 'string' ? name.trim() : ''
  if (!clean) return '?'
  const words = clean.split(/\s+/).filter(Boolean)
  const letters = words.length > 1
    ? [Array.from(words[0])[0], Array.from(words[words.length - 1])[0]]
    : [Array.from(clean)[0]]
  return letters.join('').toUpperCase()
}

// stable hue (0-359) per person, the same formula as components/user/UserAvatar.vue
// so someone has the same tint in the users list and on their own account
export function avatarHue(seed) {
  const s = typeof seed === 'string' ? seed : ''
  let h = 0
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
  return (h * 137) % 360
}

// d=404 so a missing gravatar fails and the initials are shown instead
export function gravatarUrl(email, size = 80) {
  const e = typeof email === 'string' ? email.trim().toLowerCase() : ''
  return `https://www.gravatar.com/avatar/${md5(e)}?d=404&s=${size}`
}

// The picture a list shows for another user. `avatar` is the AvatarRef the
// API includes in user lists ({ source: 'upload' | 'gravatar' | 'initials',
// url }); without one (an older panel) it is their Gravatar. '' means
// initials. Only panel picture URLs and Gravatar are used.
export function listAvatarSrc(avatar, email, size = 32) {
  const px = Math.min(256, Math.round(size * 2))
  if (avatar && typeof avatar === 'object') {
    const url = typeof avatar.url === 'string' ? avatar.url : ''
    if (avatar.source === 'initials' || !url) return ''
    if (avatar.source === 'upload') return url.startsWith('/api/users/') ? url : ''
    if (avatar.source === 'gravatar' && url.startsWith('https://www.gravatar.com/avatar/')) {
      return url + (url.includes('?') ? '&' : '?') + 's=' + px
    }
    return ''
  }
  const mail = typeof email === 'string' ? email.trim() : ''
  return mail ? gravatarUrl(mail, px) : ''
}

// scale at which the picture just covers a square viewport
export function coverScale(width, height, view) {
  if (!(width > 0) || !(height > 0) || !(view > 0)) return 1
  return view / Math.min(width, height)
}

// keeps the picture covering the viewport: offset is the picture's top left
// corner relative to the viewport, so it is always <= 0
export function clampOffset(offset, width, height, view, scale) {
  const minX = Math.min(0, view - width * scale)
  const minY = Math.min(0, view - height * scale)
  const x = Number.isFinite(offset && offset.x) ? offset.x : 0
  const y = Number.isFinite(offset && offset.y) ? offset.y : 0
  return {
    x: Math.min(0, Math.max(minX, x)),
    y: Math.min(0, Math.max(minY, y))
  }
}

// offset that centres the picture at the given scale
export function centeredOffset(width, height, view, scale) {
  return { x: (view - width * scale) / 2, y: (view - height * scale) / 2 }
}

// When zooming, keep the point under the viewport centre where it is.
export function zoomOffset(offset, oldScale, newScale, view) {
  const c = view / 2
  const ratio = newScale / oldScale
  return { x: c - (c - offset.x) * ratio, y: c - (c - offset.y) * ratio }
}

// The square of the source picture that is visible in the viewport, in the
// picture's own pixels; feed it to ctx.drawImage(img, sx, sy, size, size, ...)
export function sourceRect(width, height, view, scale, offset) {
  const o = clampOffset(offset, width, height, view, scale)
  const size = Math.min(view / scale, width, height)
  return {
    sx: Math.max(0, Math.min(width - size, -o.x / scale)),
    sy: Math.max(0, Math.min(height - size, -o.y / scale)),
    size
  }
}

export const ENCODE_SIZES = [128, 96, 64, 48]
export const ENCODE_QUALITIES = [0.85, 0.75, 0.65, 0.5]

// Tries sizes from large to small and qualities from high to low until the
// data URL fits the settings store. `encode(size, quality)` returns a data
// URL (canvas.toDataURL). Returns { url, size, quality } or null.
export function encodeWithinLimit(encode, max = MAX_VALUE_LENGTH - 64) {
  for (const size of ENCODE_SIZES) {
    for (const quality of ENCODE_QUALITIES) {
      const url = encode(size, quality)
      if (typeof url === 'string' && url.length <= max) return { url, size, quality }
    }
  }
  return null
}

export const ACCEPTED_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif']
export const MAX_UPLOAD_BYTES = 10 * 1024 * 1024

// null when fine, else the reason ('type' | 'size')
export function checkUpload(file) {
  if (!file || ACCEPTED_TYPES.indexOf(file.type) === -1) return 'type'
  if (file.size > MAX_UPLOAD_BYTES) return 'size'
  return null
}

// A data URL ("data:image/png;base64,...") as a Blob, for uploading a
// cropped picture to the API. null for anything else.
export function dataUrlToBlob(dataUrl) {
  const m = /^data:([a-z]+\/[a-z0-9.+-]+);base64,([A-Za-z0-9+/]+=*)$/i.exec(typeof dataUrl === 'string' ? dataUrl : '')
  if (!m) return null
  const bin = atob(m[2])
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return new Blob([bytes], { type: m[1].toLowerCase() })
}

// file name with the extension of a picture type, for the multipart upload
export function pictureFileName(type) {
  const ext = { 'image/jpeg': 'jpg', 'image/png': 'png', 'image/webp': 'webp', 'image/gif': 'gif' }[type] || 'png'
  return 'avatar.' + ext
}
