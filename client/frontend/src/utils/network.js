export const pages = {
  overview: 'status',
  servers: 'server',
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
    lines: [...counts].sort(([a], [b]) => a.localeCompare(b, 'en', { numeric: true }))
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
      (a, b) => direction * String(a[key] ?? '').localeCompare(String(b[key] ?? ''), undefined, { numeric: true })
    )
}
export function valid(name, port) {
  return (
    /^[a-z0-9_-]+$/.test(name) &&
    ((!port && port !== 0) || (Number.isInteger(+port) && +port > 0 && +port <= 65535))
  )
}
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

export function spinRequest(f, temporary) {
  return {
    name: f.name,
    node: f.nodeId == null || f.nodeId === '' ? undefined : String(f.nodeId),
    port: f.port || undefined,
    blueprintId: f.blueprintId || undefined,
    spec: f.blueprintId ? undefined : { software: { type: f.software, version: f.version, build: f.build } },
    proxies: f.proxies.length ? f.proxies : undefined,
    groups: f.groups.length ? f.groups : undefined,
    access: f.blueprintId && f.access.mode === 'default' && !f.access.groups.length ? undefined : f.access,
    temporary: temporary
      ? { minutes: f.durationMinutes, teardownWhenEmptyMinutes: f.teardownWhenEmptyMinutes || 0 }
      : undefined
  }
}
export function accessRequest({ name, rule, permission, groups, proxies }) {
  return { entries: [{ name, mode: rule, permission, groups }], proxies }
}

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

export function pluginRow(plugin) {
  return { ...plugin, servers: Object.fromEntries((plugin.installs || []).map((i) => [i.serverId, i])) }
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
