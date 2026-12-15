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
