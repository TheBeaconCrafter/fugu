// Fugu: the server Software tab (components/server/Software.vue, docs/features/server-software.md).
// Pure helpers: names, version labels, plugin row states, requests and job states.

const NAMES = {
  paper: 'Paper',
  purpur: 'Purpur',
  asp: 'ASP',
  folia: 'Folia',
  spigot: 'Spigot',
  velocity: 'Velocity',
  bungeecord: 'BungeeCord',
  waterfall: 'Waterfall',
  fabric: 'Fabric',
  forge: 'Forge',
  neoforge: 'NeoForge',
  vanilla: 'Vanilla'
}

const PROXIES = ['velocity', 'bungeecord', 'waterfall']

export function softwareName(software) {
  if (!software) return ''
  return NAMES[software] || software.charAt(0).toUpperCase() + software.slice(1)
}

export function isProxy(software) {
  return PROXIES.includes(software)
}

// "1.21.4 · build 123", "1.21.4", "" (the build alone means nothing)
export function versionLabel(version, build) {
  if (!version) return ''
  return build ? `${version} · build ${build}` : version
}

// A version that is a commit hash (the ASP plugin) is shortened to 8 characters.
export function shortVersion(v) {
  return typeof v === 'string' && /^[0-9a-f]{12,40}$/i.test(v) && /[a-f]/i.test(v) ? v.slice(0, 8) : v
}

// "Paper 1.21.4 · build 123"
export function softwareLabel(view) {
  if (!view) return ''
  return [softwareName(view.software), versionLabel(view.version, view.build)].filter(Boolean).join(' ')
}

// The Software tab shows for eligible servers when the user may view it.
export function showSoftwareTab(status, hasScope) {
  return !!(status && status.eligible) && typeof hasScope === 'function' && !!hasScope('server.software.view')
}

// How long to wait before asking for the status again: only when the daemon could not be reached (it was
// starting or slow) or the call failed, 3 s, 6 s, 12 s, then give up (0).
export function softwareStatusRetry(status, attempt) {
  if (status && status.reason !== 'unreachable') return 0
  return attempt < 3 ? 3000 * 2 ** attempt : 0
}

// What a plugin row shows: update, held (only a big update is newer), current, unknown (cannot check) or error.
export function pluginState(p) {
  switch (p && p.status) {
    case 'update': return 'update'
    case 'held': return 'held'
    case 'current': return 'current'
    case 'error': return p.source ? 'unknown' : 'error'
    default: return 'unknown'
  }
}

// The version an update installs: the newest of the same major version, else the newest.
export function nextVersion(p) {
  if (!p) return ''
  const pick = pluginState(p) === 'held' ? p.latest : (p.target || p.latest)
  return pick ? (pick.number || pick.version || '') : ''
}

// The newest release of a held plugin, for "8.0 is a big update".
export function bigVersion(p) {
  const n = p && p.latest ? (p.latest.number || p.latest.version || '') : ''
  const parts = n.split('.')
  return parts.length >= 2 ? `${parts[0]}.${parts[1]}` : n
}

const ORDER = { update: 0, held: 1, error: 2, unknown: 3, current: 3 }
// one collator for every comparison (localeCompare with options builds a new one per call)
const nameCollator = new Intl.Collator(undefined, { sensitivity: 'base' })

// Updates first, then held updates and unreadable files, then the rest; by name inside each group.
export function sortPlugins(plugins) {
  return [...(plugins || [])].sort((a, b) => {
    const d = ORDER[pluginState(a)] - ORDER[pluginState(b)]
    if (d !== 0) return d
    return nameCollator.compare(a.name || '', b.name || '')
  })
}

export function updatablePlugins(plugins) {
  return (plugins || []).filter(p => pluginState(p) === 'update')
}

// --- requests -----------------------------------------------------------------

export function softwareRequest({ version = '', build = '', newMinecraft = false, software = '' } = {}) {
  const r = { kind: 'software' }
  if (software) r.software = software
  if (version) r.version = version
  if (build) r.build = build
  if (newMinecraft) r.newMinecraft = true
  return r
}

// ids: one or more plugin ids, or 'all'
export function pluginsRequest(ids, allowMajor = false) {
  const r = { kind: 'plugins' }
  if (ids === 'all') r.all = true
  else r.plugins = Array.isArray(ids) ? ids : [ids]
  if (allowMajor) r.allowMajor = true
  return r
}

// result of the search: a known plugin (registry key) or a catalog project
export function installRequest(result) {
  if (result && result.plugin) return { kind: 'install', plugin: result.plugin }
  return { kind: 'install', source: { source: result.source.source, id: result.source.id } }
}

export function removeRequest(plugin) {
  return { kind: 'remove', plugin: plugin.id }
}

// the confirmation's choices on top of a request
export function withChoices(request, { backup = false, restart = 'next' } = {}) {
  return { ...request, backup: !!backup, restart: restart === 'now' ? 'now' : 'next' }
}

// --- jobs -----------------------------------------------------------------------

// running, done, failed, partial, undone or cancelled
export function jobState(job) {
  if (!job) return ''
  switch (job.status) {
    case 'pending':
    case 'running':
      return 'running'
    case 'success': {
      const steps = job.steps || []
      const undone = steps.some(s => s.status === 'rolled-back') && steps.every(s => s.status === 'rolled-back' || s.status === 'skipped')
      return undone ? 'undone' : 'done'
    }
    case 'partial':
      return 'partial'
    case 'cancelled':
      return 'cancelled'
    default:
      return 'failed'
  }
}

export function isJobRunning(job) {
  return jobState(job) === 'running'
}

// "Looks good" and "Undo" are offered while a finished job keeps its rollback files.
export function canReview(job) {
  return !!job && !isJobRunning(job) && !!job.rollbackAvailable && !job.finalizedAt
}

// The job summary without the "Software: " prefix, starting with a capital.
export function jobTitle(job) {
  const s = ((job && job.summary) || '').replace(/^Software:\s*/, '')
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : ''
}

// The first message of a failed step, for the plain explanation.
export function jobError(job) {
  const step = ((job && job.steps) || []).find(s => s.status === 'failed' || s.status === 'interrupted')
  return step ? step.message || '' : ''
}

// Progress of a job between 0 and 1.
export function jobProgress(job) {
  if (!job || !job.total) return isJobRunning(job) ? 0 : 1
  return Math.min(1, job.done / job.total)
}

// The newest job still waiting for "Looks good" or "Undo".
export function reviewJob(jobs) {
  return (jobs || []).find(canReview) || null
}

// --- the tab ------------------------------------------------------------------

// Plugins or mods, for the wording.
export function isMods(view) {
  return !!view && view.addons === 'mods'
}

// The confirmation's default restart choice: right away unless players are online.
export function defaultRestart(view) {
  return view && view.running && view.players > 0 ? 'next' : 'now'
}

// The plain message for an error of the Software routes, or '' for the generic one.
export function softwareErrorKey(e) {
  switch (e && e.code) {
    case 'ErrServerSoftwareBusy':
    case 'ErrNetworkJobRunning':
      return 'busy'
    case 'ErrNetworkPlanChanged':
      return 'changed'
    case 'ErrServerSoftwareUnsupported':
      return 'unsupported'
    case 'ErrServerSoftwareBackupDenied':
      return 'backup'
    case 'ErrNetworkNothingToUndo':
      return 'undo'
    default:
      return ''
  }
}

// The two plans describe the same change (the items and what was left out), whatever their hash.
export function samePlan(a, b) {
  if (!a || !b) return false
  const key = p => JSON.stringify([(p.items || []).map(i => [i.change, i.name, i.from, i.to]), (p.skipped || []).map(i => i.name)])
  return key(a) === key(b)
}

// The plan items with a display name (software ids become names).
export function planItems(plan) {
  return ((plan && plan.items) || []).map(i => ({ ...i, label: i.change === 'software' ? softwareName(i.name) : i.name }))
}

// The compatible software a server can switch to (Paper, Purpur, ASP), with the build each installs.
export function switchOptions(view) {
  const list = (view && view.update && view.update.switch) || []
  return list.filter(o => o && o.software && o.software !== view.software)
}

// True when the software can't be updated here but can move to another (Spigot to Paper): only the
// software list is offered then.
export function switchOnly(view) {
  const update = (view && view.update) || {}
  return !update.supported && switchOptions(view).length > 0
}

// Why the server software can't be updated here, as a software.server.reason key, or ''.
export function updateReason(update) {
  if (!update) return ''
  if (update.error) return 'error'
  if (!update.supported) return update.reason || 'unavailable'
  return ''
}

// Download counts in short form: 1234567 -> "1.2M".
export function compactNumber(n, locale = 'en') {
  const v = Number(n)
  if (!Number.isFinite(v) || v <= 0) return ''
  try {
    return new Intl.NumberFormat(String(locale).replace('_', '-'), { notation: 'compact', maximumFractionDigits: 1 }).format(v)
  } catch {
    return String(Math.round(v))
  }
}

// What "Update available: …" names: the build alone for the same version, else the version and build;
// '' when there is no update.
export function updateLabel(view) {
  const u = view && view.update
  if (!u || !u.available || !u.latest) return ''
  const { version, build } = u.latest
  if (version === view.version && build) return `build ${build}`
  return build ? `${version} build ${build}` : version
}
