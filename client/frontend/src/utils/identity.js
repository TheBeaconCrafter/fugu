// Fugu identity helpers: server slugs, custom banners and icons, node
// nicknames. The API enforces every rule here (docs/features/identity.md);
// the UI checks the same rules first so forms can answer while typing.

export const SLUG_MIN = 3
export const SLUG_MAX = 48
export const SLUG_PATTERN = /^[a-z0-9]+(-[a-z0-9]+)*$/
const SERVER_ID_PATTERN = /^[0-9a-f]{8}$/

// same list as identity/slug.go
export const RESERVED_SLUGS = new Set([
  'about', 'account', 'add', 'admin', 'all', 'api', 'assets', 'auth', 'backup',
  'backups', 'by-id', 'by-slug', 'console', 'create', 'daemon', 'dashboard',
  'default', 'delete', 'edit', 'error', 'files', 'fugu', 'help', 'home', 'img',
  'list', 'login', 'logout', 'me', 'new', 'node', 'nodes', 'none', 'null',
  'oauth2', 'pufferpanel', 'register', 'root', 'search', 'self', 'server',
  'servers', 'settings', 'socket', 'static', 'system', 'template', 'templates',
  'undefined', 'user', 'users', 'www'
])

export function normalizeSlug(value) {
  return typeof value === 'string' ? value.trim().toLowerCase() : ''
}

// null when the slug is fine (or empty, which means "no slug"), else the
// reason: 'length', 'format' or 'reserved'
export function slugError(value) {
  const slug = normalizeSlug(value)
  if (slug === '') return null
  if (slug.length < SLUG_MIN || slug.length > SLUG_MAX) return 'length'
  if (!SLUG_PATTERN.test(slug)) return 'format'
  if (RESERVED_SLUGS.has(slug) || SERVER_ID_PATTERN.test(slug)) return 'reserved'
  return null
}

export function isValidSlug(value) {
  const slug = normalizeSlug(value)
  return slug !== '' && slugError(slug) === null
}

// a slug suggestion from a server name: "Survival SMP #2" -> "survival-smp-2"
export function suggestSlug(name) {
  if (typeof name !== 'string') return ''
  let slug = name
    .normalize('NFKD')
    .replace(/[̀-ͯ]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
  if (slug.length > SLUG_MAX) slug = slug.slice(0, SLUG_MAX).replace(/-+$/g, '')
  return isValidSlug(slug) ? slug : ''
}

// the route segment for a server: its slug when it has one, else its id
export function serverRouteId(server) {
  if (!server) return ''
  return server.slug || server.id
}

// the label of a node: nickname, else name, else public host
export function nodeDisplayName(node) {
  if (!node) return ''
  return node.displayName || node.nickname || node.name || node.publicHost || ''
}

// the technical name to show under the label, or '' when it says the same
export function nodeSecondaryName(node) {
  if (!node) return ''
  const label = nodeDisplayName(node)
  const host = node.publicHost ? node.publicHost + (node.publicPort ? ':' + node.publicPort : '') : ''
  if (node.nickname && node.name && node.name !== label) return host ? `${node.name} · ${host}` : node.name
  return host
}

export const NICKNAME_MAX = 100

// null, 'length' or 'printable'; mirrors the API check
export function nicknameError(value) {
  const v = typeof value === 'string' ? value.trim() : ''
  if ([...v].length > NICKNAME_MAX) return 'length'
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(v)) return 'printable'
  return null
}

// upload rules per image kind
export const IMAGE_RULES = {
  banner: { maxBytes: 5 * 1024 * 1024, maxSize: 4096, aspect: 3, output: { width: 1500, height: 500 } },
  icon: { maxBytes: 1024 * 1024, maxSize: 1024, aspect: 1, output: { width: 256, height: 256 } }
}

export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']

// null when the file may be uploaded, else 'type' or 'size'
export function imageFileError(file, kind) {
  const rules = IMAGE_RULES[kind]
  if (!rules || !file) return 'type'
  if (IMAGE_TYPES.indexOf(file.type) === -1) return 'type'
  if (file.size > rules.maxBytes) return 'size'
  return null
}

// animated formats lose their animation when drawn on a canvas, so they are
// uploaded as they are instead of being cropped
export function canCrop(file) {
  return !!file && (file.type === 'image/png' || file.type === 'image/jpeg')
}

// The part of the source image a crop frame shows. The image covers a frame
// of the given aspect at zoom 1 (the larger dimension overflows); zoom >= 1
// magnifies, and x/y in [0, 1] move the visible window across the overflow
// (0.5 = centered). Returns {sx, sy, sw, sh} in source pixels.
export function cropRect(imageWidth, imageHeight, aspect, { zoom = 1, x = 0.5, y = 0.5 } = {}) {
  const z = Math.max(1, Number(zoom) || 1)
  const clamp01 = v => Math.min(1, Math.max(0, Number.isFinite(v) ? v : 0.5))
  let sw, sh
  if (imageWidth / imageHeight > aspect) {
    sh = imageHeight
    sw = imageHeight * aspect
  } else {
    sw = imageWidth
    sh = imageWidth / aspect
  }
  sw /= z
  sh /= z
  const sx = (imageWidth - sw) * clamp01(x)
  const sy = (imageHeight - sh) * clamp01(y)
  return { sx, sy, sw, sh }
}

// position and size (px) of the whole image inside a crop frame that is
// frameWidth pixels wide and shows `rect`
export function cropImageStyle(imageWidth, imageHeight, rect, frameWidth) {
  const scale = frameWidth / rect.sw
  return {
    width: imageWidth * scale,
    height: imageHeight * scale,
    left: -rect.sx * scale,
    top: -rect.sy * scale
  }
}

// the crop view after dragging the image by dx/dy frame pixels
export function panCrop(view, dx, dy, imageWidth, imageHeight, aspect, frameWidth) {
  const rect = cropRect(imageWidth, imageHeight, aspect, view)
  const scale = frameWidth / rect.sw
  const overX = (imageWidth - rect.sw) * scale
  const overY = (imageHeight - rect.sh) * scale
  const clamp01 = v => Math.min(1, Math.max(0, v))
  const x = Number.isFinite(view.x) ? view.x : 0.5
  const y = Number.isFinite(view.y) ? view.y : 0.5
  return {
    ...view,
    x: overX > 0 ? clamp01(x - dx / overX) : 0.5,
    y: overY > 0 ? clamp01(y - dy / overY) : 0.5
  }
}

// output size of a crop: the kind's target size, but never upscaled
export function cropOutputSize(rect, kind) {
  const out = IMAGE_RULES[kind].output
  const scale = Math.min(1, rect.sw / out.width)
  return { width: Math.max(1, Math.round(out.width * scale)), height: Math.max(1, Math.round(out.height * scale)) }
}

// API error of an identity request -> i18n key. Takes the object the API
// client throws ({ status, code }) or a raw axios error.
const IDENTITY_ERRORS = ['ErrSlugInvalid', 'ErrSlugReserved', 'ErrSlugTaken', 'ErrImageTooLarge',
  'ErrImageType', 'ErrImageDimensions', 'ErrImageInvalid', 'ErrImageMissingField']
const STATUS_ERRORS = { 409: 'ErrSlugTaken', 413: 'ErrImageTooLarge', 415: 'ErrImageType' }

export function identityErrorKey(error) {
  const e = error || {}
  const response = e.response || {}
  const code = e.code || (((response.data || {}).error) || {}).code
  if (IDENTITY_ERRORS.indexOf(code) !== -1) return 'errors.' + code
  const status = e.status || response.status
  if (STATUS_ERRORS[status]) return 'errors.' + STATUS_ERRORS[status]
  return 'errors.ErrUnknownError'
}

export function canEditIdentity(server) {
  return !!server && typeof server.hasScope === 'function' &&
    (server.hasScope('server.identity.edit') || server.hasScope('server.name.edit'))
}
