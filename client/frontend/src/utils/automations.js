// Pure helpers for the automation pages: editor state <-> API input, step
// forms built from the step type schema, target resolution and run status.
// Kept free of Vue so they can be unit tested, see automations.test.js.
// API reference: docs/features/automations.md

const DURATION_UNITS = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, ms: 1, s: 1000, m: 60000, h: 3600000 }
const DURATION_RE = /^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$/

// Go duration string -> milliseconds, NaN when invalid ('' is invalid too)
export function parseDuration(text) {
  const s = (text || '').trim()
  if (!DURATION_RE.test(s)) return NaN
  let total = 0
  const re = /([0-9]+(?:\.[0-9]+)?)(ns|us|µs|ms|s|m|h)/g
  let m
  while ((m = re.exec(s)) !== null) total += parseFloat(m[1]) * DURATION_UNITS[m[2]]
  return total
}

export function isDuration(text) {
  return !Number.isNaN(parseDuration(text))
}

// milliseconds -> compact "1h 4m", "4m 30s", "12s", "850ms"
export function formatDuration(ms) {
  if (!Number.isFinite(ms) || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  let s = Math.round(ms / 1000)
  const h = Math.floor(s / 3600)
  s -= h * 3600
  const m = Math.floor(s / 60)
  s -= m * 60
  const parts = []
  if (h) parts.push(`${h}h`)
  if (m) parts.push(`${m}m`)
  if (s && !h) parts.push(`${s}s`)
  return parts.join(' ') || '0s'
}

// Go's time.Duration.String() style ("1m0s", "2h0m0s") -> "1m", "2h"
export function prettyGoDuration(text) {
  const ms = parseDuration(text)
  return Number.isNaN(ms) ? (text || '') : formatDuration(ms)
}

let keySeq = 0
export function newStepKey() {
  keySeq += 1
  return `s${Date.now().toString(36)}${keySeq.toString(36)}`
}

export function findStepType(schema, type) {
  return ((schema && schema.stepTypes) || []).find(s => s.type === type)
}

// Step types grouped by category in a fixed order for the palette.
export const CATEGORY_ORDER = ['power', 'console', 'flow', 'data']
export function groupStepTypes(stepTypes) {
  const groups = []
  const byCat = {}
  for (const st of stepTypes || []) {
    const cat = st.category || 'other'
    if (!byCat[cat]) {
      byCat[cat] = { category: cat, types: [] }
      groups.push(byCat[cat])
    }
    byCat[cat].types.push(st)
  }
  const rank = c => {
    const i = CATEGORY_ORDER.indexOf(c)
    return i === -1 ? CATEGORY_ORDER.length : i
  }
  return groups.sort((a, b) => rank(a.category) - rank(b.category))
}

// Field descriptors for a step type's params, in schema order with required first.
// kind: text | duration | select | number | list | map | automation
export function stepFields(stepType) {
  const schema = (stepType && stepType.schema) || {}
  const props = schema.properties || {}
  const required = schema.required || []
  const fields = Object.keys(props).map(key => {
    const p = props[key]
    let kind = 'text'
    if (key === 'automationId') kind = 'automation'
    else if (p.enum) kind = 'select'
    else if (p.type === 'integer' || p.type === 'number') kind = 'number'
    else if (p.type === 'array') kind = 'list'
    else if (p.type === 'object') kind = 'map'
    else if (p.format === 'duration') kind = 'duration'
    return {
      key,
      kind,
      title: p.title || key,
      description: p.description || '',
      required: required.indexOf(key) !== -1,
      options: p.enum || null,
      default: p.default,
      min: p.minimum,
      max: p.maximum,
      maxLength: p.maxLength
    }
  })
  // stable sort: required first, then "vars" style maps last
  const weight = f => (f.required ? 0 : f.kind === 'map' ? 2 : 1)
  return fields.map((f, i) => [f, i]).sort((a, b) => weight(a[0]) - weight(b[0]) || a[1] - b[1]).map(x => x[0])
}

// Fields that only make sense for some values of other fields.
export function fieldVisible(type, key, params) {
  const p = params || {}
  if (type === 'condition') {
    if (key === 'operator' || key === 'value' || key === 'whenUnknown') return p.check === 'players'
    if (key === 'skipCount') return p.onFalse === 'skipNext'
  }
  return true
}

// Initial params for a new step: required fields and enum defaults.
export function defaultParams(stepType) {
  const params = {}
  for (const f of stepFields(stepType)) {
    if (f.default !== undefined && (f.required || f.kind === 'select' || f.kind === 'number')) {
      params[f.key] = f.default
    } else if (f.required) {
      if (f.kind === 'list') params[f.key] = ['']
      else if (f.kind === 'number' || f.kind === 'automation') params[f.key] = f.min !== undefined ? f.min : null
      else if (f.kind === 'select') params[f.key] = f.options[0]
      else params[f.key] = ''
    }
  }
  return params
}

export function newStep(stepType) {
  return { _key: newStepKey(), type: stepType.type, name: '', timeout: '', onError: '', params: defaultParams(stepType), _open: true }
}

// Strips empty optional values and drops params hidden by fieldVisible so the
// strict server validation does not reject them.
export function cleanParams(stepType, params) {
  const out = {}
  const fields = stepFields(stepType)
  for (const f of fields) {
    let v = params ? params[f.key] : undefined
    if (!fieldVisible(stepType.type, f.key, params)) continue
    if (f.kind === 'list') {
      v = (Array.isArray(v) ? v : []).map(x => (x == null ? '' : String(x))).filter(x => x.trim() !== '')
      if (v.length === 0 && !f.required) continue
    } else if (f.kind === 'map') {
      if (!v || typeof v !== 'object' || Object.keys(v).length === 0) continue
      const m = {}
      for (const k of Object.keys(v)) if (k.trim() !== '') m[k.trim()] = String(v[k] == null ? '' : v[k])
      if (Object.keys(m).length === 0) continue
      v = m
    } else if (f.kind === 'number' || f.kind === 'automation') {
      if (v === '' || v === null || v === undefined) {
        if (!f.required) continue
        v = null
      } else {
        v = Number(v)
      }
    } else {
      if (v === undefined || v === null || (typeof v === 'string' && v.trim() === '')) {
        if (!f.required) continue
        v = ''
      }
    }
    out[f.key] = v
  }
  return out
}

// API automation (or template input) -> editor state
export function toEditorState(a) {
  const src = a || {}
  const targets = src.targets || {}
  return {
    name: src.name || '',
    description: src.description || '',
    enabled: src.enabled === undefined ? true : !!src.enabled,
    triggers: (src.triggers || []).map(t => ({ _key: newStepKey(), type: t.type, cron: t.cron || '', timezone: t.timezone || '', event: t.event || '' })),
    targets: {
      all: !!targets.all,
      servers: [...(targets.servers || [])],
      nodes: [...(targets.nodes || [])],
      types: [...(targets.types || [])]
    },
    steps: (src.steps || []).map(s => ({
      _key: s.id || newStepKey(),
      id: s.id || '',
      type: s.type,
      name: s.name || '',
      timeout: s.timeout || '',
      onError: s.onError || '',
      params: JSON.parse(JSON.stringify(s.params || {})),
      _open: false
    })),
    options: {
      targetMode: (src.options && src.options.targetMode) || 'sequential',
      maxParallel: (src.options && src.options.maxParallel) || 0,
      allowOverlap: !!(src.options && src.options.allowOverlap)
    },
    variables: { ...(src.variables || {}) }
  }
}

// editor state -> AutomationInput (POST/PUT body)
export function toInput(state, schema) {
  const targets = {}
  if (state.targets.all) targets.all = true
  if (state.targets.servers.length) targets.servers = [...state.targets.servers]
  if (state.targets.nodes.length) targets.nodes = state.targets.nodes.map(Number)
  if (state.targets.types.length) targets.types = [...state.targets.types]
  const variables = {}
  for (const k of Object.keys(state.variables || {})) if (k.trim()) variables[k.trim()] = String(state.variables[k])
  const options = { targetMode: state.options.targetMode || 'sequential' }
  if (options.targetMode === 'parallel' && Number(state.options.maxParallel) > 0) options.maxParallel = Number(state.options.maxParallel)
  if (state.options.allowOverlap) options.allowOverlap = true
  return {
    name: state.name.trim(),
    description: state.description.trim(),
    enabled: !!state.enabled,
    triggers: state.triggers.map(t => {
      if (t.type === 'event') return { type: 'event', event: t.event }
      const out = { type: 'cron', cron: t.cron.trim() }
      if (t.timezone && t.timezone.trim()) out.timezone = t.timezone.trim()
      return out
    }),
    targets,
    steps: state.steps.map(s => {
      const st = findStepType(schema, s.type)
      const out = { type: s.type }
      if (s.id) out.id = s.id
      if (s.name && s.name.trim()) out.name = s.name.trim()
      if (s.timeout && s.timeout.trim()) out.timeout = s.timeout.trim()
      if (s.onError && s.onError !== 'abort') out.onError = s.onError
      out.params = st ? cleanParams(st, s.params) : { ...(s.params || {}) }
      return out
    }),
    options,
    variables
  }
}

// Moves arr[from] to index `to`; returns a new array.
export function moveItem(arr, from, to) {
  const out = [...arr]
  if (from < 0 || from >= out.length) return out
  const clamped = Math.max(0, Math.min(out.length - 1, to))
  const [x] = out.splice(from, 1)
  out.splice(clamped, 0, x)
  return out
}

// "steps[2].params.duration" -> { section: 'steps', index: 2, param: 'duration' }
// "triggers[0].cron" -> { section: 'triggers', index: 0, field: 'cron' }
// "name" -> { section: 'name' }
export function parseErrorField(field) {
  if (!field || typeof field !== 'string') return null
  const m = /^([A-Za-z]+)(?:\[(\d+)\])?(?:\.(.+))?$/.exec(field)
  if (!m) return { section: field }
  const out = { section: m[1] }
  if (m[2] !== undefined) out.index = parseInt(m[2], 10)
  if (m[3] !== undefined) {
    const rest = m[3]
    if (rest.startsWith('params.')) out.param = rest.slice(7).split(/[.[]/)[0]
    else out.field = rest
  }
  return out
}

// Error envelope from the api client -> { code, field, server, scope, msg }
export function apiError(err) {
  // the api client throws { status, response: <body>, code, msg }; raw axios errors have response.data
  const r = (err && err.response) || {}
  const e = (r.data && r.data.error) || r.error || (err && err.error) || {}
  const md = e.metadata || {}
  return {
    status: (err && err.status) || r.status || 0,
    code: e.code || (err && err.code) || '',
    msg: e.msg || (err && err.msg) || (err && err.message) || '',
    field: md.field || '',
    server: md.server || '',
    scope: md.scope || '',
    reason: md.reason || ''
  }
}

// Servers a target selection covers, from the full server list the user can see.
export function resolveTargets(targets, servers) {
  const t = targets || {}
  const list = servers || []
  if (t.all) return [...list]
  const ids = new Set(t.servers || [])
  const nodes = new Set((t.nodes || []).map(Number))
  const types = new Set(t.types || [])
  return list.filter(s => ids.has(s.id) || (s.node && nodes.has(Number(s.node.id))) || types.has(s.type))
}

export function isTargetEmpty(targets) {
  const t = targets || {}
  return !t.all && !(t.servers || []).length && !(t.nodes || []).length && !(t.types || []).length
}

// -> [{ key, n?, value? }] parts for i18n, e.g. [{key:'servers', n:2}, {key:'types', value:'minecraft-java'}]
export function targetSummary(targets) {
  const t = targets || {}
  if (t.all) return [{ key: 'all' }]
  const parts = []
  const servers = t.servers || []
  const nodes = t.nodes || []
  const types = t.types || []
  if (servers.length) parts.push({ key: 'servers', n: servers.length })
  if (nodes.length) parts.push({ key: 'nodes', n: nodes.length })
  if (types.length === 1) parts.push({ key: 'type', value: types[0] })
  else if (types.length > 1) parts.push({ key: 'types', n: types.length })
  if (!parts.length) parts.push({ key: 'none' })
  return parts
}

export const ACTIVE_RUN_STATUSES = ['queued', 'running']
export function isRunActive(status) {
  return ACTIVE_RUN_STATUSES.indexOf(status) !== -1
}

// badge modifier for a run/step/target status
export function statusTone(status, continuedOnError = false) {
  if (continuedOnError) return 'warning'
  switch (status) {
    case 'succeeded': return 'success'
    case 'failed': return 'error'
    case 'running': return 'accent'
    case 'queued':
    case 'pending': return ''
    case 'cancelled':
    case 'interrupted': return 'warning'
    case 'skipped': return ''
    default: return ''
  }
}

// MDI icon name for a step status in the run grid
export function statusIcon(status, continuedOnError = false) {
  if (continuedOnError) return 'alert-outline'
  switch (status) {
    case 'succeeded': return 'check-circle-outline'
    case 'failed': return 'close-circle-outline'
    case 'running': return 'loading'
    case 'skipped': return 'debug-step-over'
    case 'cancelled': return 'cancel'
    case 'interrupted': return 'alert-outline'
    default: return 'circle-outline'
  }
}

// elapsed ms between two ISO strings (end defaults to now), NaN when not started
export function elapsed(start, end, now = Date.now()) {
  if (!start) return NaN
  const a = new Date(start).getTime()
  const b = end ? new Date(end).getTime() : now
  if (!Number.isFinite(a) || !Number.isFinite(b)) return NaN
  return Math.max(0, b - a)
}

// Counts of target statuses in a run detail, e.g. { succeeded: 2, failed: 1 }
export function countTargets(detail) {
  const out = {}
  for (const t of (detail && detail.targets) || []) out[t.status] = (out[t.status] || 0) + 1
  return out
}

// One line describing a step's params for the collapsed step card.
export function stepSummary(step, automations = []) {
  const p = step.params || {}
  switch (step.type) {
    case 'command': return (p.commands || []).filter(Boolean).join(' · ')
    case 'broadcast': return p.message || ''
    case 'wait': return p.duration ? prettyGoDuration(p.duration) : ''
    case 'waitUntil': return p.state ? `${p.state}${p.timeout ? ' · ' + prettyGoDuration(p.timeout) : ''}` : ''
    case 'power': return p.action || ''
    case 'backup': return p.name || ''
    case 'condition': {
      if (p.check === 'players') {
        const ops = { eq: '=', ne: '≠', lt: '<', lte: '≤', gt: '>', gte: '≥' }
        return `players ${ops[p.operator || 'eq'] || '='} ${p.value === undefined ? 0 : p.value}`
      }
      return p.check || ''
    }
    case 'runAutomation': {
      const a = automations.find(x => x.id === Number(p.automationId))
      return a ? a.name : (p.automationId ? `#${p.automationId}` : '')
    }
    default: return ''
  }
}

// Distinct server types (sorted) for the targets picker.
export function serverTypes(servers) {
  return [...new Set((servers || []).map(s => s.type).filter(Boolean))].sort()
}

// Run trigger ("manual", "cron", "event:server.started", "automation") -> { key, event? }
export function triggerParts(trigger) {
  const t = trigger || ''
  if (t.startsWith('event:')) return { key: 'event', event: t.slice(6) }
  if (['manual', 'cron', 'automation'].indexOf(t) !== -1) return { key: t }
  return { key: 'other', value: t }
}

// i18n-safe key for an event name: "server.started" -> "server_started"
export function eventKey(name) {
  return (name || '').replace(/[^A-Za-z0-9]/g, '_')
}
