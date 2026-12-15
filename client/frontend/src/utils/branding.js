// Fugu branding helpers.
//
// The panel name shown in the UI comes from the "panel.settings.companyName"
// config key, which upstream PufferPanel defaults to "PufferPanel". Fugu keeps
// that key (and its stored value) untouched for compatibility and only maps the
// upstream default to the Fugu product name for display. Custom names chosen by
// an admin are shown as-is.

export const PRODUCT_NAME = 'Fugu'

const DEFAULT_NAMES = ['pufferpanel', 'fugu']

// true if the configured name is a stock product name (upstream or Fugu),
// in which case the Fugu wordmark is shown instead of plain text
export function isDefaultBrandName(name) {
  if (typeof name !== 'string') return true
  const n = name.trim().toLowerCase()
  return n === '' || DEFAULT_NAMES.indexOf(n) !== -1
}

export function displayBrandName(name) {
  return isDefaultBrandName(name) ? PRODUCT_NAME : name.trim()
}

// id of the built-in theme. It stays "PufferPanel" because it is stored in
// user and panel settings (theme / panel.settings.defaultTheme); only the
// label shown in theme pickers changes.
export const DEFAULT_THEME_ID = 'PufferPanel'

export function themeDisplayName(id) {
  return id === DEFAULT_THEME_ID ? PRODUCT_NAME : id
}

// options for a <dropdown> theme picker: value = stored id, label = display name
export function themeOptions(ids) {
  return ids.map(id => ({ value: id, label: themeDisplayName(id) }))
}
