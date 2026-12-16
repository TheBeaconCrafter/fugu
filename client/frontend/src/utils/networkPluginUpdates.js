// Adapter for plugin updates and catalog lookup.
//
// The panel is getting two endpoints (docs/features/network.md):
//   GET  /api/network/plugins/updates  the newest compatible version per plugin
//   POST /api/network/plugins/resolve  catalog candidates for an installed plugin
// and name based upgrade plans (plugin-upgrade with a plugin id and no source).
// Until a panel has them, this file falls back to what exists today: updates
// derived from the plugin matrix (servers behind the newest installed version)
// and a catalog search by the plugin's name. The screens only talk to this
// file, so swapping the fallback out touches nothing else.

const numeric = (a, b) => String(a).localeCompare(String(b), 'en', { numeric: true })

// normalizeUpdates accepts the planned response ({ updates: [...] } or a
// bare list) and returns rows the Updates view renders:
// { plugin, name, source, project, latest, servers: [{ serverId, from, to }],
//   held: [{ serverId, from, to, reason }], variants, live: true }
export function normalizeUpdates(data) {
  const list = Array.isArray(data) ? data : data?.updates || []
  return list
    .map((u) => ({
      plugin: u.plugin || u.id,
      name: u.name || u.plugin || u.id,
      source: u.source || '',
      project: u.project || u.projectId || '',
      latest: u.latest || u.to || '',
      servers: (u.servers || []).map((s) => ({ ...s, to: s.to || u.latest })),
      held: u.held || [],
      variants: u.variants || [],
      live: true
    }))
    .filter((u) => u.servers.length || u.held.length)
    .sort((a, b) => b.servers.length - a.servers.length || a.name.localeCompare(b.name))
}

// fallbackUpdates derives updates from the plugin list (networkPlugins.js
// pluginList): per plugin and software, servers on an older version than the
// newest one installed on that software. Without a catalog they carry no
// source; the screen asks for one (prefilled search) before planning.
export function fallbackUpdates(plugins = []) {
  const out = []
  for (const p of plugins) {
    for (const v of p.variants || []) {
      const newest = v.versions[0]
      if (!newest) continue
      const behind = p.installs.filter(
        (i) => v.servers.includes(i.serverId) && i.version && numeric(i.version, newest) < 0
      )
      if (!behind.length) continue
      out.push({
        plugin: p.id,
        name: p.name,
        software: v.software,
        source: '',
        project: '',
        latest: newest,
        servers: behind.map((i) => ({ serverId: i.serverId, from: i.version, to: newest })),
        held: [],
        variants: [v],
        live: false
      })
    }
  }
  return out.sort((a, b) => b.servers.length - a.servers.length || a.name.localeCompare(b.name))
}

// planned endpoints answer 404 on panels without them; the adapter then
// falls back instead of showing an error toast
const quiet = { onError: (error) => ({ error }) }

// loadUpdates asks the panel for updates and falls back to the matrix
export async function loadUpdates(api, plugins) {
  const res = await api.get('/api/network/plugins/updates', {}, {}, quiet)
  if (res && !res.error && res.data) return { live: true, checkedAt: res.data.checkedAt, updates: normalizeUpdates(res.data) }
  return { live: false, updates: fallbackUpdates(plugins) }
}

// resolvePlugin finds catalog candidates for an installed plugin: the
// resolve endpoint when the panel has it, else a catalog search by name.
// Returns { candidates, resolved } where resolved says the panel matched it.
export async function resolvePlugin(api, net, plugin) {
  const res = await api.post('/api/network/plugins/resolve', { plugin: plugin.id, name: plugin.name }, {}, {}, quiet)
  const candidates = res && !res.error ? res.data?.candidates || res.data || [] : []
  if (Array.isArray(candidates) && candidates.length) return { candidates, resolved: true }
  const found = await net.searchPlugins({ source: 'modrinth', q: plugin.name })
  return { candidates: (found?.results || found || []).slice(0, 5), resolved: false }
}

// updateRequest is the plugin-upgrade request for one update row. A live
// update names its catalog project; the planned name based plans also take
// the plugin id alone, which lets the panel pick the right jar per software.
export function updateRequest(update, { servers, restart = 'none' } = {}) {
  const request = {
    selector: { servers: servers || update.servers.map((s) => s.serverId) },
    plugin: update.plugin,
    restart
  }
  if (update.source && update.project && (update.variants?.length || 0) <= 1)
    request.source = { type: update.source, id: update.project, ...(update.latest ? { version: update.latest } : {}) }
  return request
}

// updateAllRequest bundles every live update in one plan (planned: the
// backend accepts `plugins`); null when the panel only has the fallback.
export function updateAllRequest(updates = [], restart = 'none') {
  const live = updates.filter((u) => u.live && u.servers.length)
  if (!live.length || live.length !== updates.filter((u) => u.servers.length).length) return null
  return {
    selector: { servers: [...new Set(live.flatMap((u) => u.servers.map((s) => s.serverId)))].sort() },
    plugins: live.map((u) => ({ plugin: u.plugin, servers: u.servers.map((s) => s.serverId) })),
    restart
  }
}

// sourceLabel: "modrinth" → "Modrinth"
export const sourceLabel = (s = '') =>
  ({ modrinth: 'Modrinth', hangar: 'Hangar', github: 'GitHub', spigot: 'Spigot', artifact: 'uploaded jar' })[s] || s
