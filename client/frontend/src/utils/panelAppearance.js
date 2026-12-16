// Panel-wide appearance: the panel icon and how the admin's theme defaults
// combine with a user's personal theme settings.
//
// The panel icon belongs to the installation, independent of personal themes.
// It is stored as `panelIcon` inside the panel.settings.themeSettings JSON (the
// admin defaults), never in a user's personal themeSettings.

export const PANEL_ICON_KEY = 'panelIcon'
export const PANEL_ICON_SIZE = 96
export const PANEL_ICON_MAX_LENGTH = 65536
export const PANEL_ICON_MAX_UPLOAD = 2 * 1024 * 1024
export const PANEL_ICON_TYPES = ['image/png', 'image/jpeg', 'image/webp']

// a base64 PNG data URL (the PNG signature encodes to iVBORw0KGgo)
const PNG_DATA_URL = /^data:image\/png;base64,iVBORw0KGgo[A-Za-z0-9+/]+=*$/

export function isValidPanelIcon(icon) {
  return typeof icon === 'string' && icon.length <= PANEL_ICON_MAX_LENGTH && PNG_DATA_URL.test(icon)
}

function parseObject(serialized) {
  if (serialized && typeof serialized === 'object' && !Array.isArray(serialized)) return serialized
  if (typeof serialized !== 'string' || serialized === '') return null
  try {
    const value = JSON.parse(serialized)
    return value && typeof value === 'object' && !Array.isArray(value) ? value : null
  } catch {
    return null
  }
}

// readPanelIcon returns the valid panel icon stored in a serialized
// themeSettings value, or '' (built-in mark) when there is none.
export function readPanelIcon(serialized) {
  const icon = parseObject(serialized)?.[PANEL_ICON_KEY]
  return isValidPanelIcon(icon) ? icon : ''
}

// panelSettings serializes the admin theme defaults together with the panel
// icon. An empty or invalid icon is left out, which resets to the built-in mark.
export function panelSettings(settings, icon) {
  const res = { ...(parseObject(settings) || {}) }
  delete res[PANEL_ICON_KEY]
  if (isValidPanelIcon(icon)) res[PANEL_ICON_KEY] = icon
  return JSON.stringify(res)
}

// resizePanelIcon turns an uploaded image into a centered 96x96 PNG data URL.
export async function resizePanelIcon(file) {
  if (!file || !PANEL_ICON_TYPES.includes(file.type) || file.size > PANEL_ICON_MAX_UPLOAD) throw new Error('Invalid image')
  const image = await createImageBitmap(file)
  let icon
  try {
    if (!image.width || !image.height) throw new Error('Invalid image')
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = PANEL_ICON_SIZE
    const ratio = PANEL_ICON_SIZE / Math.max(image.width, image.height)
    const w = image.width * ratio
    const h = image.height * ratio
    canvas.getContext('2d').drawImage(image, (PANEL_ICON_SIZE - w) / 2, (PANEL_ICON_SIZE - h) / 2, w, h)
    icon = canvas.toDataURL('image/png')
  } finally {
    image.close()
  }
  // the panel only accepts what readPanelIcon accepts, so it survives a reload
  if (!isValidPanelIcon(icon)) throw new Error('Invalid image')
  return icon
}

// applyPalettePreset returns theme settings (definitions with `current`) after
// `name` changed to `value`. Choosing a palette also moves the accent colour to
// the preset's accent; the colour can still be changed afterwards.
export function applyPalettePreset(settings, name, value) {
  const res = { ...settings, [name]: value }
  if (name !== 'palette' || !res.color || !Array.isArray(value?.options)) return res
  const preset = value.options.find(option => option.value === value.current)
  if (preset?.accent) res.color = { ...res.color, current: preset.accent }
  return res
}

// personalThemeSettings strips what never belongs to a user's own settings.
export function personalThemeSettings(settings) {
  const res = { ...(parseObject(settings) || {}) }
  delete res[PANEL_ICON_KEY]
  return res
}

// personalOverrides reduces a user's chosen settings ({ key: value }) to the
// keys that differ from what the panel would apply anyway: the admin default
// for the key, else the theme manifest's default (`definitions[key].current`
// from getThemeSettings(theme, false)). Keys left out keep following the
// admin defaults when an admin changes them later.
export function personalOverrides(chosen, definitions, panelDefaults) {
  const defaults = personalThemeSettings(panelDefaults)
  const res = {}
  for (const [key, value] of Object.entries(chosen || {})) {
    if (key === PANEL_ICON_KEY || value === undefined || value === null) continue
    const fallback = key in defaults ? defaults[key] : definitions?.[key]?.current
    if (value !== fallback) res[key] = value
  }
  return res
}

// resolveTheme decides which theme and settings to apply. The admin defaults
// (panel.settings.defaultTheme / themeSettings) are the base; a user's
// personal settings override them key by key while the user stays on the
// default theme. A user on another theme only gets their own settings.
export function resolveTheme({ userTheme, userSettings, defaultTheme, defaultSettings }) {
  const defaults = personalThemeSettings(defaultSettings)
  const personal = personalThemeSettings(userSettings)
  const theme = userTheme || defaultTheme || 'PufferPanel'
  if (theme !== (defaultTheme || 'PufferPanel')) return { theme, settings: personal }
  return { theme, settings: { ...defaults, ...personal } }
}

// hasPersonalTheme tells whether a user picked anything of their own: another
// theme than the panel default, or settings that override the admin defaults.
// Without either, the user simply follows the panel theme.
export function hasPersonalTheme({ userTheme, userSettings, defaultTheme }) {
  if (userTheme && userTheme !== (defaultTheme || 'PufferPanel')) return true
  return Object.keys(personalThemeSettings(userSettings)).length > 0
}
