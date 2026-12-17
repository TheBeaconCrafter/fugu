import { spinTemporary, temporaryValid } from './networkTemporary'
import { inputsRequest, inputsValid, variablesRequest, variablesValid } from './networkBlueprintInputs'

export const pages = {
  overview: 'status',
  servers: 'server',
  nodes: 'node',
  spinup: 'plus',
  blueprints: 'template',
  software: 'settings',
  plugins: 'api',
  config: 'files',
  access: 'lock',
  backups: 'backup',
  beaconlabs: 'beaconlabs',
  declarative: 'console',
  jobs: 'tasks'
}
export function visiblePages(flags, has) {
  if (!flags.network || !has('network.view')) return []
  return Object.keys(pages).filter((p) => {
    if (p === 'beaconlabs') return flags.beaconlabs && has('beaconlabs.view')
    if (p === 'spinup') return has('network.edit') && has('network.servers.create') && has('server.create')
    return true
  })
}
export function legacyTarget(to, flags) {
  if (!flags.network || !flags.beaconlabs) return
  const query = { ...to.query }
  if (to.params.tab) query.tab = to.params.tab
  return { path: '/network/beaconlabs', query, hash: to.hash }
}
// shared collators: localeCompare with options builds a new collator per call
const numericCollator = new Intl.Collator('en', { numeric: true })
const localNumeric = new Intl.Collator(undefined, { numeric: true })

export const split = (value) =>
  value
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean)
function segments(value) {
  const parsed = value?.trim().match(/^v?(\d+(?:\.\d+)*)(?:-[\w.-]+)?(?:\+[\w.-]+)?$/)
  return parsed?.[1].split('.').map(Number)
}

export function versionLines(rows) {
  const types = new Map()
  for (const { software, version } of rows) {
    const parts = segments(version)
    if (!parts || !software) continue
    const line = [parts[0], parts[1] || 0].join('.')
    if (!types.has(software)) types.set(software, new Map())
    const counts = types.get(software)
    counts.set(line, (counts.get(line) || 0) + 1)
  }
  return Array.from(types, ([software, counts]) => ({
    software,
    lines: [...counts].sort(([a], [b]) => numericCollator.compare(a, b))
  }))
}

// Compare numeric releases so detected snapshots also qualify for their release line.
export function matchVersion(expression, version) {
  const current = segments(version)
  const expr = expression.trim()
  if (!current || !expr) return false
  function compare(target) {
    for (let i = 0; i < Math.max(current.length, target.length); i++) {
      const delta = (current[i] || 0) - (target[i] || 0)
      if (delta) return delta
    }
    return 0
  }
  const prefix = (parts) => parts.every((n, i) => n === (current[i] || 0))
  const wildcard = (s) => segments(s.trim().replace(/\.[xX*]$/, ''))
  if (expr.endsWith('+')) {
    const min = segments(expr.slice(0, -1))
    return !!min && compare(min) >= 0
  }
  if (/[<>=!~]/.test(expr))
    return expr.split(',').every((term) => {
      const parsed = term.trim().match(/^(>=|<=|!=|~>|>|<|=)?\s*(.+)$/)
      const target = parsed && segments(parsed[2])
      if (!target) return false
      const delta = compare(target)
      switch (parsed[1]) {
        case '>':
          return delta > 0
        case '<':
          return delta < 0
        case '>=':
          return delta >= 0
        case '<=':
          return delta <= 0
        case '!=':
          return delta !== 0
        case '~>':
          return delta >= 0 && prefix(target.slice(0, Math.max(1, target.length - 1)))
        default:
          return delta === 0
      }
    })
  const bounds = expr.split(' - ')
  const upper = wildcard(bounds.at(-1))
  if (!upper) return false
  if (bounds.length === 1) return prefix(upper)
  const lower = segments(bounds[0])
  return bounds.length === 2 && !!lower && compare(lower) >= 0 && (compare(upper) <= 0 || prefix(upper))
}

export function resolve(rows, { servers = [], groups = [], match = {} }) {
  const explicit = servers.length || groups.length
  const fields = ['software', 'role', 'node']
  if (!explicit && !match.version?.length && !match.name && !fields.some((k) => match[k]?.length)) return []
  const pattern = new RegExp(
    '^' +
      Array.from(match.name || '*', (c) =>
        c === '*' ? '.*' : c === '?' ? '.' : /[a-z0-9_-]/i.test(c) ? c : '\\' + c
      ).join('') +
      '$',
    'i'
  )
  return rows
    .filter(
      (r) =>
        (!explicit || servers.includes(r.serverId) || r.groups?.some((g) => groups.includes(g))) &&
        (!match.version?.length || match.version.some((expr) => matchVersion(expr, r.version))) &&
        fields.every(
          (k) =>
            !match[k]?.length ||
            match[k].some((v) =>
              (k === 'node' ? [r.nodeName, r.nodeId] : [r[k]]).some(
                (x) => String(x).toLowerCase() === String(v).toLowerCase()
              )
            )
        ) &&
        (pattern.test(r.name) || pattern.test(r.proxyName))
    )
    .map((r) => r.serverId)
    .sort()
}
export function filterRows(rows, f, key = 'name', direction = 1) {
  return rows
    .filter((r) =>
      Object.entries(f).every(
        ([k, v]) =>
          !v ||
          (k === 'search'
            ? [r.name, r.proxyName, r.serverId].join(' ').toLowerCase().includes(v.toLowerCase())
            : k === 'groups'
              ? r.groups?.includes(v)
              : String(r[k]) === v)
      )
    )
    .sort(
      (a, b) => direction * localNumeric.compare(String(a[key] ?? ''), String(b[key] ?? ''))
    )
}
export function valid(name, port) {
  return (
    /^[a-z0-9_-]+$/.test(name) &&
    ((!port && port !== 0) || (Number.isInteger(+port) && +port > 0 && +port <= 65535))
  )
}
// splitPlan sorts plan steps into the servers that change and the skipped ones, one entry per server.
export function splitPlan(steps) {
  const changed = [],
    skipped = []
  for (const group of Object.values(groupSteps(steps))) {
    const entry = {
      serverId: group[0].serverId,
      name: group[0].name || group[0].serverId,
      changes: group.flatMap((s) => (s.skip ? [] : s.changes || [])),
      notes: group.flatMap((s) => s.notes || []),
      commands: group.flatMap((s) => s.commands || [])
    }
    if (group.every((s) => s.skip)) skipped.push(entry)
    else changed.push(entry)
  }
  return { changed, skipped }
}
// transition splits "paper 26.0 → paper 26.3" (or "a -> b") into its two sides; null when it is not one.
export function transition(summary = '') {
  const m = /^(.*?)\s+(?:→|->)\s+(.*)$/.exec(summary)
  return m ? { from: m[1], to: m[2] } : null
}
const changeIcons = {
  backup: 'backup',
  jar: 'download',
  plugin: 'download',
  definition: 'variables',
  variable: 'variables',
  file: 'file',
  restart: 'reload',
  power: 'reload',
  server: 'server',
  proxy: 'node',
  access: 'lock'
}
export const changeIcon = (kind) => changeIcons[kind] || 'edit'
// isRollbackCopy reports a change that only says where the old file is kept.
export const isRollbackCopy = (c) => c.kind === 'file' && (c.path || '').startsWith('.fugu/previous/')
// uniformPlan: when every changed server runs the same kinds of changes (a bulk upgrade), returns the shared
// steps once plus one row per server with what differs (current → new). null when the servers differ.
export function uniformPlan(changed) {
  if (changed.length < 2) return null
  const kinds = (s) => s.changes.map((c) => c.kind + ':' + (c.path || '')).join('|')
  const first = kinds(changed[0])
  if (!first || changed.some((s) => kinds(s) !== first)) return null
  const steps = changed[0].changes.map((c, i) => {
    const same = changed.every((s) => s.changes[i].summary === c.summary)
    return { kind: c.kind, path: c.path, summary: same ? c.summary : null, rollback: isRollbackCopy(c) }
  })
  // the change that tells the servers apart: the jar transition, else the first summary that differs
  const pick = steps.findIndex((st, i) => !st.summary && transition(changed[0].changes[i].summary))
  const vary = pick >= 0 ? pick : steps.findIndex((st) => !st.summary)
  const rows = changed.map((s) => {
    const c = vary >= 0 ? s.changes[vary] : null
    const tr = c && transition(c.summary)
    return { serverId: s.serverId, name: s.name, notes: s.notes, from: tr?.from || '', to: tr?.to || (tr ? '' : c?.summary || '') }
  })
  // a target shared by every row moves to the step text
  const to = rows[0].to && rows.every((r) => r.to === rows[0].to) ? rows[0].to : ''
  if (to) for (const r of rows) r.to = ''
  return { steps, rows, varyIndex: vary, to }
}
export const sentence = (s = '') => s.charAt(0).toUpperCase() + s.slice(1)
export const groupSteps = (steps) => Object.groupBy(steps || [], (s) => s.serverId || s.name)
export function diff({ before = '', after = '' }) {
  const a = before.split('\n'),
    b = after.split('\n')
  let start = 0,
    end = 0
  while (start < a.length && a[start] === b[start]) start++
  while (end < Math.min(a.length, b.length) - start && a[a.length - end - 1] === b[b.length - end - 1]) end++
  return [
    ...a.slice(start, a.length - end).map((x) => '- ' + x),
    ...b.slice(start, b.length - end).map((x) => '+ ' + x)
  ].join('\n')
}
export const active = (j) => ['pending', 'running'].includes(j.status)
export function poll(load, receive, fail, delay = 1500) {
  let timer,
    stopped = false
  async function tick() {
    try {
      const item = await load()
      if (!stopped && receive(item)) timer = setTimeout(tick, delay)
    } catch (e) {
      if (!stopped) fail(e)
    }
  }
  tick()
  return () => {
    stopped = true
    clearTimeout(timer)
  }
}

// pollVisible is poll that pauses while the page is hidden (document.visibilityState) and loads at once when
// the page is shown again. The first load happens either way.
export function pollVisible(load, receive, fail, delay = 1500, doc = globalThis.document) {
  let timer,
    stopped = false,
    paused = false
  const hidden = () => doc?.visibilityState === 'hidden'
  async function tick(first) {
    if (stopped) return
    if (!first && hidden()) {
      paused = true
      return
    }
    try {
      const item = await load()
      if (!stopped && receive(item)) timer = setTimeout(tick, delay)
    } catch (e) {
      if (!stopped) fail(e)
    }
  }
  const shown = () => {
    if (paused && !stopped && !hidden()) {
      paused = false
      tick()
    }
  }
  doc?.addEventListener?.('visibilitychange', shown)
  tick(true)
  return () => {
    stopped = true
    clearTimeout(timer)
    doc?.removeEventListener?.('visibilitychange', shown)
  }
}

// loadOverview loads the overview and, while the panel reports a detection
// running in the background (`refreshing`), loads it again every `delay` ms
// (at most `tries` times) so the page catches up without a reload. Returns
// the stop function of the poll.
export function loadOverview(load, receive, fail, delay = 3000, tries = 20) {
  let count = 0
  return poll(load, (o) => {
    receive(o)
    count++
    return !!o?.refreshing && count < tries
  }, fail, delay)
}

// latestCatalogVersion is the catalog version "latest" installs: the one the backend marks (Paper skips versions
// that only have alpha or beta builds), else the newest.
export function latestCatalogVersion(versions) {
  const list = Array.isArray(versions) ? versions : []
  return list.find((v) => v && v.latest) || list[0]
}

// defaultProxies is the proxy selection a new server starts with: the proxies the blueprint registers on
// (by server id, BeaconLabs proxy id or name), else every proxy, like the backend's default.
export function defaultProxies(proxies, blueprint) {
  const all = (proxies || []).map((p) => p.serverId)
  const wanted = blueprint?.spec?.proxy?.register
  if (!wanted?.length) return all
  const keys = new Set(wanted.map(String))
  return (proxies || [])
    .filter((p) => [p.serverId, p.proxyId, p.name].some((k) => k && keys.has(String(k))))
    .map((p) => p.serverId)
}

// spinRequest is the spin-up request of the Create server form. `temporary`
// switches the lifetime choice on (networkTemporary.js); `inputs` are the
// selected blueprint's spec.inputs (only values that differ from the
// defaults are sent); `variables` is a key/value list.
export function spinRequest(f, temporary, inputs = []) {
  return {
    name: f.name,
    node: f.nodeId == null || f.nodeId === '' ? undefined : String(f.nodeId),
    port: f.port || undefined,
    blueprintId: f.blueprintId || undefined,
    spec: f.blueprintId ? undefined : { software: { type: f.software, version: f.version, build: f.build } },
    // no proxy chosen means none: the backend registers on every proxy when proxies is left out
    proxies: f.proxies.length ? f.proxies : undefined,
    register: f.proxies.length ? undefined : false,
    groups: f.groups.length ? f.groups : undefined,
    access: f.blueprintId && f.access.mode === 'default' && !f.access.groups.length ? undefined : f.access,
    temporary: temporary ? spinTemporary(f.temporary) : undefined,
    inputs: f.blueprintId ? inputsRequest(inputs, f.inputs) : undefined,
    variables: variablesRequest(f.variables)
  }
}

// spinReady is true when the form can be planned: a valid name and port, a
// version for custom software, a complete lifetime choice when temporary,
// valid blueprint inputs and extra variables
export function spinReady(f, temporary, inputs = []) {
  return (
    valid(f.name, f.port) &&
    (!!f.blueprintId || !!f.version) &&
    (!temporary || temporaryValid(f.temporary)) &&
    (!f.blueprintId || inputsValid(inputs, f.inputs || {})) &&
    variablesValid(f.variables)
  )
}
export function accessRow(entry) {
  return {
    ...entry,
    rule: entry.rule === 'always-allowed' ? 'open' : entry.rule,
    groups: [...(entry.groups || [])],
    override: ''
  }
}

export function accessRequest({ name, rule, override, groupsKnown, groups }) {
  const entry = { name, mode: rule }
  if (rule === 'permission') {
    if (override?.trim()) entry.permission = override.trim()
    if (groupsKnown) Object.assign(entry, { exactGroups: true, groups: [...groups] })
  }
  return { entries: [entry] }
}

export const addressRequest = (value) => ({ addresses: split(value.replace(/\n/g, ',')) })
export const guessedAddress = (message) => /is a guess|guessed address/i.test(message)

export function appendPatch(spec, blueprint, path, key, value) {
  // a blueprint keeps its config files in spec.config, a config set in files (both ConfigFileSpec lists)
  const list = blueprint ? (spec.config ??= []) : (spec.files ??= [])
  let file = list.find((f) => f.path === path)
  if (!file) {
    file = { path, patches: [] }
    list.push(file)
  }
  if (!Array.isArray(file.patches)) return false
  file.patches.push({ op: 'set', path: key, value })
  return true
}

export function inventoryGroups(rows, field) {
  if (!field) return [['', rows]]
  const groups = new Map()
  for (const row of rows) {
    const keys = row[field]?.length ? row[field] : ['']
    for (const key of keys) {
      if (!groups.has(key)) groups.set(key, [])
      groups.get(key).push(row)
    }
  }
  return [...groups]
}
