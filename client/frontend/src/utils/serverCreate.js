// Logic of the create server flow (views/ServerCreate.vue): which templates
// run on which node, how template variables are split over the steps, the
// Docker resource limits and the request sent to PUT /api/servers/{id}.

export const CREATE_STEPS = ['template', 'node', 'resources', 'ports', 'variables', 'review']

// 'done' | 'current' | 'next'
export function stepState(steps, current, name) {
  const at = steps.indexOf(current)
  const i = steps.indexOf(name)
  return i < at ? 'done' : i === at ? 'current' : 'next'
}

// environments of a node that servers can be created in: docker only when
// the node can actually talk to docker, never the legacy host names
export function nodeEnvironments(features) {
  if (!features || !Array.isArray(features.environments)) return []
  const hasDocker = Array.isArray(features.features) && features.features.indexOf('docker') !== -1
  return features.environments
    .filter(env => env === 'docker' ? hasDocker : env !== 'tty' && env !== 'standard')
    .slice()
    .sort()
}

export function templateEnvironments(template) {
  if (!template) return []
  if (Array.isArray(template.supportedEnvironments) && template.supportedEnvironments.length > 0) return template.supportedEnvironments
  return template.environment ? [template.environment] : []
}

// 'standard' and 'tty' are older names of the host environment
export function normalizeEnvType(type) {
  return type === 'standard' || type === 'tty' ? 'host' : type
}

// the template's settings for an environment type (legacy names included)
export function templateEnvironment(template, type) {
  return templateEnvironments(template).find(e => normalizeEnvType(e.type) === type)
}

// environments both the template and the node support
export function sharedEnvironments(template, features) {
  const types = templateEnvironments(template).map(e => normalizeEnvType(e.type))
  return nodeEnvironments(features).filter(env => types.indexOf(env) !== -1)
}

// why a template can't run on a node: null (it can), 'os', 'arch' or 'env'
export function incompatibility(template, features) {
  if (!features) return null
  const req = (template && template.requirements) || {}
  if (req.os && features.os && req.os !== features.os) return 'os'
  if (req.arch && features.arch && req.arch !== features.arch) return 'arch'
  if (sharedEnvironments(template, features).length === 0) return 'env'
  return null
}

// a template is selectable unless every node that answered rejects it;
// nodes still loading (undefined) or unreachable (null) don't count
export function runsSomewhere(template, featuresByNode) {
  const known = Object.values(featuresByNode || {}).filter(f => f && f.os)
  if (known.length === 0) return true
  const pending = Object.values(featuresByNode || {}).some(f => f === undefined)
  return pending || known.some(f => incompatibility(template, f) === null)
}

export function templateMatches(template, query) {
  const q = typeof query === 'string' ? query.trim().toLowerCase() : ''
  if (!q) return true
  const haystack = [template.display, template.name, template.type].filter(Boolean).join(' ').toLowerCase()
  return q.split(/\s+/).every(part => haystack.indexOf(part) !== -1)
}

// repos -> [{ id, name, templates }] with only matching templates, sorted
export function filterRepos(repos, query) {
  return (repos || [])
    .map(repo => ({
      ...repo,
      templates: (repo.templates || [])
        .filter(tpl => templateMatches(tpl, query))
        .sort((a, b) => String(a.display || a.name).localeCompare(String(b.display || b.name)))
    }))
    .filter(repo => repo.templates.length > 0)
}

const PORT_NAME = /(^|[^a-z])(port|ports|ip|bind|address|host)([^a-z]|$)|port$/i
const RESOURCE_NAME = /memory|heap|xmx|xms|swap|cpus?(?![a-z])|threads|(^|[^a-z])(ram|mem|maxram|minram|maxmem|minmem)([^a-z]|$)/i

// which step a template variable belongs on
export function variableStep(name, variable) {
  const text = `${name} ${(variable && variable.display) || ''}`
  if (PORT_NAME.test(name) || /\bport\b/i.test((variable && variable.display) || '')) return 'ports'
  if (RESOURCE_NAME.test(text)) return 'resources'
  return 'variables'
}

// { resources: [names], ports: [names], variables: [names] }, internal
// variables left out
export function splitVariables(data) {
  const out = { resources: [], ports: [], variables: [] }
  for (const name of Object.keys(data || {})) {
    const v = data[name]
    if (!v || v.internal) continue
    out[variableStep(name, v)].push(name)
  }
  return out
}

// a view of the template data with only the given variables and the groups
// that still hold one of them (for components/ui/Variables.vue). The
// variable objects are shared, so edits land in the full data.
export function subsetVariables(data, groups, names) {
  const subset = {}
  for (const name of names) subset[name] = data[name]
  const result = { data: subset }
  if (Array.isArray(groups)) {
    result.groups = groups
      .map(g => ({ ...g, variables: (g.variables || []).filter(v => names.indexOf(v) !== -1) }))
      .filter(g => g.variables.length > 0)
      .sort((a, b) => (a.order || 0) - (b.order || 0))
  }
  return result
}

const MIB = 1024 * 1024

// Docker limits live in the environment's hostConfig (passed straight to
// Docker): Memory in bytes, NanoCpus in 1e-9 CPUs. 0 / missing = no limit.
export function getDockerLimits(environment) {
  const hc = (environment && environment.hostConfig) || {}
  return {
    memoryMiB: hc.Memory ? Math.round(hc.Memory / MIB) : 0,
    cpus: hc.NanoCpus ? Math.round(hc.NanoCpus / 1e7) / 100 : 0
  }
}

export function setDockerLimits(environment, { memoryMiB, cpus }) {
  const hostConfig = { ...((environment && environment.hostConfig) || {}) }
  const mem = Math.max(0, Math.floor(Number(memoryMiB) || 0))
  const cpu = Math.max(0, Number(cpus) || 0)
  if (mem > 0) hostConfig.Memory = mem * MIB
  else delete hostConfig.Memory
  if (cpu > 0) hostConfig.NanoCpus = Math.round(cpu * 1e9)
  else delete hostConfig.NanoCpus
  const next = { ...environment }
  if (Object.keys(hostConfig).length > 0) next.hostConfig = hostConfig
  else delete next.hostConfig
  return next
}

// a required, user visible variable without a value
export function missingRequired(data) {
  const missing = []
  for (const key of Object.keys(data || {})) {
    const v = data[key]
    if (!v || !v.required || v.internal) continue
    if (v.type === 'boolean') continue
    if (v.type === 'integer' && (v.value === 0 || v.value === '0')) continue
    if (v.value === undefined || v.value === null || v.value === '') missing.push(key)
  }
  return missing
}

export function validServerName(name) {
  return typeof name === 'string' && /^[\x20-\x7e]+$/.test(name.trim())
}

// the body of PUT /api/servers/{id}: the template with the chosen name,
// node, environment, users and variable values (booleans and integers typed)
export function buildCreateRequest({ template, name, nodeId, environment, users, data }) {
  const request = { ...template }
  request.name = name.trim()
  request.node = nodeId
  request.environment = environment
  request.users = users
  request.data = {}
  for (const key of Object.keys(data || {})) {
    const v = { ...data[key] }
    if (v.type === 'boolean') v.value = v.value !== 'false' && v.value !== false
    if (v.type === 'integer') v.value = Number(v.value)
    request.data[key] = v
  }
  return request
}

// the port numbers a server will use, for the review: port variables plus
// the host side of Docker port bindings
export function summarizePorts(data, names, environment) {
  const ports = []
  for (const name of names || []) {
    const v = data[name]
    if (v && /^\d+$/.test(String(v.value)) && ports.indexOf(String(v.value)) === -1) ports.push(String(v.value))
  }
  for (const binding of (environment && environment.portBindings) || []) {
    const head = String(binding).split('/')[0].split(':')
    const host = head.length >= 2 ? head[head.length - 2] : head[0]
    if (host && ports.indexOf(host) === -1) ports.push(host)
  }
  return ports
}
