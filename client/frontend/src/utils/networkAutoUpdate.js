// Helpers for the network screen's excluded servers, blueprint plugin
// auto-update and blueprint templates (docs/features/network.md).

// catalog sources, mirroring IsCatalogSource: 'auto' picks one of the others
// per server software from the plugin registry
const CATALOG = ['modrinth', 'hangar', 'github', 'infernalsuite', 'auto']

export const isCatalogSource = (source) => CATALOG.includes(source)

const INPUT_REF = /^\{\{\s*\.Inputs\.([A-Za-z0-9_]+)\s*\}\}$/

// the blueprint input a plugin version is taken from ({{ .Inputs.name }}), or null
export function versionInput(spec, plugin) {
  const m = INPUT_REF.exec(String(plugin?.version || '').trim())
  if (!m) return null
  return (spec?.inputs || []).find((i) => i.name === m[1]) || { name: m[1] }
}

// the version a plugin gets with the default inputs, like pluginVersion in
// network/blueprint.go; a template that is not a plain input stays as it is
export function effectiveVersion(spec, plugin) {
  const input = versionInput(spec, plugin)
  if (input) return input.default === undefined || input.default === null ? '' : String(input.default)
  return plugin?.version || ''
}

// a plugin pinned to a version (not empty or "latest") is never tracked by default
export const isPinned = (plugin, spec) => {
  const v = spec ? effectiveVersion(spec, plugin) : plugin?.version
  return !!v && v !== 'latest'
}

// parses the blueprint editor's spec text; null when it is not a JSON object
export function parseSpec(text) {
  try {
    const spec = JSON.parse(text)
    return spec && typeof spec === 'object' && !Array.isArray(spec) ? spec : null
  } catch {
    return null
  }
}

// what the blueprint does for one plugin, mirroring BlueprintSpec.Tracks:
// { tracked, explicit, locked, reason } where reason explains why the
// plugin can't follow new releases ('copy', 'file' or 'pinned'), or 'input'
// for a version picked at spin-up that is latest by default
export function pluginAutoUpdate(spec, plugin) {
  const catalog = isCatalogSource(plugin?.source)
  const pinned = isPinned(plugin, spec)
  const fallback = catalog && !!spec?.autoUpdate?.plugins && !pinned
  const explicit = catalog && typeof plugin?.autoUpdate === 'boolean'
  const tracked = explicit ? plugin.autoUpdate && !pinned : fallback
  let reason = null
  if (!catalog) reason = plugin?.source === 'copy' ? 'copy' : 'file'
  else if (pinned) reason = 'pinned'
  else if (versionInput(spec, plugin)) reason = 'input'
  // a pinned catalog plugin may be switched off, never on (the panel answers 400)
  const locked = !catalog || (reason === 'pinned' && !tracked)
  return { tracked, explicit, locked, reason }
}

// sets spec.autoUpdate.enabled or .plugins; drops the block when both are off
export function setSpecAutoUpdate(spec, key, value) {
  const next = { enabled: false, plugins: false, ...(spec.autoUpdate || {}), [key]: !!value }
  if (!next.enabled && !next.plugins) delete spec.autoUpdate
  else spec.autoUpdate = next
  return spec
}

// sets plugins[index].autoUpdate; a value equal to the blueprint default is
// left out so the plugin keeps following the default. Answers false when the
// change is not allowed.
export function setPluginAutoUpdate(spec, index, value) {
  const plugin = spec?.plugins?.[index]
  if (!plugin || !isCatalogSource(plugin.source)) return false
  if (value && isPinned(plugin, spec)) return false
  const fallback = !!spec.autoUpdate?.plugins && !isPinned(plugin, spec)
  if (!!value === fallback) delete plugin.autoUpdate
  else plugin.autoUpdate = !!value
  return true
}

export const pluginLabel = (plugin) =>
  plugin?.name || plugin?.id || plugin?.file?.split('/').pop() || plugin?.url?.split('/').pop() || plugin?.sha256?.slice(0, 12) || '?'

// items waiting on a server (GET /autoupdate pending), held ones last
const order = { staged: 0, pending: 1, held: 2 }
export function waitingItems(pending = []) {
  return [...(pending || [])].sort(
    (a, b) => (order[a.status] ?? 3) - (order[b.status] ?? 3) || (a.name || '').localeCompare(b.name || '') || (a.plugin || '').localeCompare(b.plugin || '')
  )
}

// counts per status, e.g. { staged: 1, pending: 2, held: 1 }
export function waitingCounts(pending = []) {
  const out = {}
  for (const item of pending || []) out[item.status] = (out[item.status] || 0) + 1
  return out
}

// the secrets a template needs that are not set yet
export function missingSecrets(template, secrets = []) {
  const set = new Set((secrets || []).map((s) => s.name))
  return (template?.secrets || []).filter((name) => !set.has(name))
}

// servers for the "exclude" picker: not excluded yet, matching the search
// (name, id or node), by name
export function pickableServers(servers = [], excluded = [], search = '') {
  const hidden = new Set((excluded || []).map((s) => s.serverId))
  const q = search.trim().toLowerCase()
  return (servers || [])
    .filter((s) => !hidden.has(s.id))
    .filter((s) => !q || [s.name, s.id, s.node?.name].some((v) => v && String(v).toLowerCase().includes(q)))
    .sort((a, b) => (a.name || '').localeCompare(b.name || ''))
}
