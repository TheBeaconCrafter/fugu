// Fugu automations: global, multi-step workflows. See docs/features/automations.md.
export class AutomationApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // Lists the automations the user can see (all for admins, their own otherwise).
  async list() {
    const res = await this._api.get('/api/automations')
    return res.data
  }

  async get(id) {
    const res = await this._api.get(`/api/automations/${encodeURIComponent(id)}`)
    return res.data
  }

  // Creates an automation from an AutomationInput and returns the stored automation.
  async create(automation) {
    const res = await this._api.post('/api/automations', automation)
    return res.data
  }

  // Replaces an automation and returns the stored automation.
  async update(id, automation) {
    const res = await this._api.put(`/api/automations/${encodeURIComponent(id)}`, automation)
    return res.data
  }

  async delete(id) {
    await this._api.delete(`/api/automations/${encodeURIComponent(id)}`)
    return true
  }

  // Step types with JSON schemas, trigger types, events, variables, broadcast formats and limits.
  async getSchema() {
    const res = await this._api.get('/api/automations/schema')
    return res.data
  }

  // Built-in automations (e.g. "Restart with warning") to start from.
  async getTemplates() {
    const res = await this._api.get('/api/automations/templates')
    return res.data
  }

  // Starts a run now. options: { servers?: string[], variables?: {[name]: string} }. Returns the queued run.
  async run(id, options = {}) {
    const res = await this._api.post(`/api/automations/${encodeURIComponent(id)}/run`, options)
    return res.data
  }

  // Runs of one automation, newest first: { runs, paging: { page, size, total } }.
  async listRuns(id, page = 1, limit = 20, status = undefined) {
    const params = { page, limit }
    if (status) params.status = status
    const res = await this._api.get(`/api/automations/${encodeURIComponent(id)}/runs`, params)
    return res.data
  }

  // Runs of every visible automation, newest first.
  async listAllRuns(page = 1, limit = 20, status = undefined) {
    const params = { page, limit }
    if (status) params.status = status
    const res = await this._api.get('/api/automations/runs', params)
    return res.data
  }

  // A run with the status, error and logs of every step per target server.
  async getRun(runId) {
    const res = await this._api.get(`/api/automations/runs/${encodeURIComponent(runId)}`)
    return res.data
  }

  async cancelRun(runId) {
    await this._api.post(`/api/automations/runs/${encodeURIComponent(runId)}/cancel`)
    return true
  }

  // Exports automations as YAML text (kind AutomationList). Without ids every visible automation is exported.
  async exportYaml(ids = []) {
    const params = ids && ids.length ? { ids: ids.join(',') } : {}
    const res = await this._api.get('/api/automations/export', params, {}, { responseType: 'text', transformResponse: [d => d] })
    return res.data
  }

  // Imports YAML as exportYaml writes it: automations are matched by name and updated, or created.
  // Returns { dryRun, items: [{ name, action: 'create'|'update'|'unchanged', id?, notes? }] }.
  // A validation error (400) is thrown as the raw axios error without the global error handler, so the caller can
  // show it next to the file.
  async importYaml(yaml, dryRun = false) {
    const onError = e => {
      if (e && e.response && e.response.status === 400) throw e
    }
    const res = await this._api.post('/api/automations/import', { yaml, dryRun }, {}, {}, { onError })
    return res.data
  }
}
