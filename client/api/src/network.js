// Fugu: the Minecraft network screen (docs/features/network.md). Every write
// that touches servers goes through plan() first; start() runs the reviewed
// plan as a background job (pass plan.hash so a changed network is refused).
const enc = encodeURIComponent

export class NetworkApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // { enabled, actions, portRange }; works while the screen is disabled
  async getStatus(options = {}) {
    const res = await this._api.get('/api/network/status', {}, {}, options)
    return res && res.data
  }

  // { enabled, proxies, members, groups, externals, beaconlabs, warnings }
  async getOverview() {
    const res = await this._api.get('/api/network')
    return res.data
  }

  async getMember(serverId) {
    const res = await this._api.get(`/api/network/members/${enc(serverId)}`)
    return res.data
  }

  // data: { role, proxyName, software, groups, notes }
  async updateMember(serverId, data) {
    const res = await this._api.put(`/api/network/members/${enc(serverId)}`, data)
    return res.data
  }

  // servers: ids to re-detect (all when empty); resolves to a job
  async refreshMembers(servers = []) {
    const res = await this._api.post('/api/network/members/refresh', { servers })
    return res.data
  }

  async getGroups() {
    const res = await this._api.get('/api/network/groups')
    return res.data
  }

  async getGroup(name) {
    const res = await this._api.get(`/api/network/groups/${enc(name)}`)
    return res.data
  }

  // data: { name, description, servers, match }
  async createGroup(data) {
    const res = await this._api.post('/api/network/groups', data)
    return res.data
  }

  async updateGroup(name, data) {
    const res = await this._api.put(`/api/network/groups/${enc(name)}`, data)
    return res.data
  }

  async deleteGroup(name) {
    await this._api.delete(`/api/network/groups/${enc(name)}`)
    return true
  }

  // plugin matrix: { plugins: [{ id, name, servers: { [serverId]: { version, file } } }] }
  async getPlugins() {
    const res = await this._api.get('/api/network/plugins')
    return res.data
  }

  // newest compatible version per installed plugin: { checkedAt, items, plugins, warnings }
  // params: { servers, plugins, search } (servers/plugins comma-separated)
  async getPluginUpdates(params = {}) {
    const res = await this._api.get('/api/network/plugins/updates', params)
    return res.data
  }

  // where plugins come from, with candidates: queries [{ plugin, name, version, software, mc, serverId }]
  async resolvePlugins(plugins, options = {}) {
    const res = await this._api.post('/api/network/plugins/resolve', { plugins, ...options })
    return res.data
  }

  // the built-in per-software registry: [{ key, name, ids, notes, variants }]
  async getPluginRegistry() {
    const res = await this._api.get('/api/network/plugins/registry')
    return res.data
  }

  // remembered sources: [{ plugin, platform, source, id, asset, prerelease }]
  async getPluginMappings() {
    const res = await this._api.get('/api/network/plugins/mappings')
    return res.data
  }

  // data: { platform?, source, id, asset?, prerelease? }
  async setPluginMapping(plugin, data) {
    const res = await this._api.put(`/api/network/plugins/mappings/${enc(plugin)}`, data)
    return res.data
  }

  async deletePluginMapping(plugin, platform = '') {
    await this._api.delete(`/api/network/plugins/mappings/${enc(plugin)}`, { platform })
    return true
  }

  // [{ id, label, durationMinutes?, emptyMinutes? }]
  async getTemporaryPresets() {
    const res = await this._api.get('/api/network/temporary/presets')
    return res.data
  }

  // [{ serverId, name, proxyName, nodeId, temporary }], soonest teardown first
  async getTemporary() {
    const res = await this._api.get('/api/network/temporary')
    return res.data
  }

  // data: { preset?, expiresAt?, durationMinutes?, extendMinutes?, emptyMinutes? } → { serverId, temporary, before }
  async updateTemporary(serverId, data) {
    const res = await this._api.put(`/api/network/temporary/${enc(serverId)}`, data)
    return res.data
  }

  // permanent: false pauses the teardown, true keeps the server for good
  async cancelTemporary(serverId, permanent = false) {
    const res = await this._api.post(`/api/network/temporary/${enc(serverId)}/cancel`, { permanent })
    return res.data
  }

  // re-arms a paused teardown; data (TemporaryUpdate) is needed after "make permanent"
  async resumeTemporary(serverId, data) {
    const res = await this._api.post(`/api/network/temporary/${enc(serverId)}/resume`, data || {})
    return res.data
  }

  // tears the server down now; resolves to the teardown job
  async teardownTemporary(serverId) {
    const res = await this._api.post(`/api/network/temporary/${enc(serverId)}/teardown`)
    return res.data
  }

  // software catalog: versions newest first
  async getSoftwareVersions(type) {
    const res = await this._api.get(`/api/network/catalog/software/${enc(type)}`)
    return res.data
  }

  async getSoftwareBuilds(type, version) {
    const res = await this._api.get(`/api/network/catalog/software/${enc(type)}/${enc(version)}`)
    return res.data
  }

  // params: { q, source, platform, mc }
  async searchPlugins(params) {
    const res = await this._api.get('/api/network/catalog/plugins/search', params)
    return res.data
  }

  // params: { platform, mc }
  async getPluginVersions(source, id, params = {}) {
    const res = await this._api.get(`/api/network/catalog/plugins/${enc(source)}/${enc(id)}/versions`, params)
    return res.data
  }

  async getArtifacts() {
    const res = await this._api.get('/api/network/artifacts')
    return res.data
  }

  // file: a File or Blob (jar); resolves to { sha256, kind, descriptor }
  async uploadArtifact(file, onUploadProgress) {
    const data = new FormData()
    data.append('file', file, file.name || 'upload.jar')
    const res = await this._api.post('/api/network/artifacts', data, undefined, undefined, { onUploadProgress })
    return res.data
  }

  async deleteArtifact(sha256) {
    await this._api.delete(`/api/network/artifacts/${enc(sha256)}`)
    return true
  }

  async getConfigSets() {
    const res = await this._api.get('/api/network/configsets')
    return res.data
  }

  async getConfigSet(id) {
    const res = await this._api.get(`/api/network/configsets/${enc(id)}`)
    return res.data
  }

  async createConfigSet(data) {
    const res = await this._api.post('/api/network/configsets', data)
    return res.data
  }

  async updateConfigSet(id, data) {
    const res = await this._api.put(`/api/network/configsets/${enc(id)}`, data)
    return res.data
  }

  async deleteConfigSet(id) {
    await this._api.delete(`/api/network/configsets/${enc(id)}`)
    return true
  }

  // renders a config set for servers without writing: { servers: [{ serverId, files: [{ path, before, after }] }] }
  async previewConfigSet(id, servers) {
    const res = await this._api.post(`/api/network/configsets/${enc(id)}/preview`, { servers })
    return res.data
  }

  async getExcluded() {
    return (await this._api.get('/api/network/excluded')).data
  }

  async excludeServers(servers) {
    return (await this._api.post('/api/network/excluded', { servers })).data
  }

  async includeServer(id) {
    return (await this._api.delete(`/api/network/excluded/${enc(id)}`)).data
  }

  async getAutoUpdate() {
    return (await this._api.get('/api/network/autoupdate')).data
  }

  async getBlueprintTemplates() {
    return (await this._api.get('/api/network/blueprint-templates')).data
  }

  async createFromTemplate(id, data) {
    return (await this._api.post(`/api/network/blueprint-templates/${enc(id)}`, data)).data
  }

  async getBlueprints() {
    const res = await this._api.get('/api/network/blueprints')
    return res.data
  }

  async getBlueprint(id) {
    const res = await this._api.get(`/api/network/blueprints/${enc(id)}`)
    return res.data
  }

  async createBlueprint(data) {
    const res = await this._api.post('/api/network/blueprints', data)
    return res.data
  }

  async updateBlueprint(id, data) {
    const res = await this._api.put(`/api/network/blueprints/${enc(id)}`, data)
    return res.data
  }

  async deleteBlueprint(id) {
    await this._api.delete(`/api/network/blueprints/${enc(id)}`)
    return true
  }

  // data: { server, files: [paths], plugins: [ids] } copies them from a server into the blueprint
  async importBlueprint(id, data) {
    const res = await this._api.post(`/api/network/blueprints/${enc(id)}/import`, data)
    return res.data
  }

  // key files of a server: [{ path, format, editor }]
  async getKeyFiles(serverId) {
    const res = await this._api.get(`/api/network/keyfiles/${enc(serverId)}`)
    return res.data
  }

  // { path, format, raw, tree, editor }
  async getKeyFile(serverId, path) {
    const res = await this._api.get(`/api/network/files/${enc(serverId)}`, { path })
    return res.data
  }

  // data: { raw } or { patches }
  async saveKeyFile(serverId, path, data) {
    const res = await this._api.put(`/api/network/files/${enc(serverId)}`, data, { path })
    return res.data
  }

  // names only, never values
  async getSecrets() {
    const res = await this._api.get('/api/network/secrets')
    return res.data
  }

  async setSecret(name, value) {
    await this._api.put(`/api/network/secrets/${enc(name)}`, { value })
    return true
  }

  async deleteSecret(name) {
    await this._api.delete(`/api/network/secrets/${enc(name)}`)
    return true
  }

  // the declarative file (YAML text) of the current network
  async exportDeclarative() {
    const res = await this._api.get('/api/network/declarative', {}, { Accept: 'application/yaml' }, { responseType: 'text' })
    return res.data
  }

  // yaml: text; resolves to { plan, changes, warnings }
  async planDeclarative(yaml) {
    const res = await this._api.post('/api/network/declarative/plan', { yaml })
    return res.data
  }

  // planHash from planDeclarative; resolves to a job
  async applyDeclarative(yaml, planHash) {
    const res = await this._api.post('/api/network/declarative/apply', { yaml, planHash })
    return res.data
  }

  async getNetworkNodes() {
    return (await this._api.get('/api/network/nodes')).data
  }

  async setNodeAddresses(id, data) {
    return (await this._api.put(`/api/network/nodes/${enc(id)}/addresses`, data)).data
  }

  async getAccess() {
    const res = await this._api.get('/api/network/access')
    return res.data
  }

  // free ports per node: params { node, count }
  async getFreePorts(params = {}) {
    const res = await this._api.get('/api/network/ports', params)
    return res.data
  }

  // spin-up shortcut; resolves to a job
  async spinUp(data) {
    const res = await this._api.post('/api/network/servers', data)
    return res.data
  }

  // action: software-upgrade, plugin-install, config-apply, access-apply, spinup, ...
  async plan(action, request) {
    const res = await this._api.post('/api/network/plan', { action, request })
    return res.data
  }

  // runs an action as a job; planHash refuses it when the network changed since the plan (409)
  async start(action, request, planHash, summary) {
    const res = await this._api.post('/api/network/jobs', { action, request, planHash, summary })
    return res.data
  }

  // params: { limit, active }
  async getJobs(params = {}) {
    const res = await this._api.get('/api/network/jobs', params)
    return res.data
  }

  async getJob(id) {
    const res = await this._api.get(`/api/network/jobs/${enc(id)}`)
    return res.data
  }

  async cancelJob(id) {
    await this._api.post(`/api/network/jobs/${enc(id)}/cancel`)
    return true
  }

  // steps: step ids (all successful steps when empty)
  async rollbackJob(id, steps = []) {
    const res = await this._api.post(`/api/network/jobs/${enc(id)}/rollback`, steps.length ? { steps } : {})
    return res.data
  }

  // "looks good": deletes the rollback files (all servers when empty) → { job, servers: [{ serverId, deleted, error }] }
  async finalizeJob(id, servers = []) {
    const res = await this._api.post(`/api/network/jobs/${enc(id)}/finalize`, servers.length ? { servers } : {})
    return res.data
  }
}
