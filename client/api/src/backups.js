// Fugu: backup targets, panel backups and the backup job history (admin).
// Server-scoped backup endpoints live on ServerApi. See docs/features/backups.md.
export class BackupApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // [{ type, usesPassword }]
  async getTargetTypes() {
    const res = await this._api.get('/api/backups/types')
    return res.data
  }

  async getTargets() {
    const res = await this._api.get('/api/backups/targets')
    return res.data
  }

  async getTarget(id) {
    const res = await this._api.get(`/api/backups/targets/${id}`)
    return res.data
  }

  // data: { name, type, config, password?, verifyChecksum? } -- password is write-only
  async createTarget(data) {
    const res = await this._api.post('/api/backups/targets', data)
    return res.data
  }

  // omitted fields keep their value; omit password to keep it, send '' to clear it
  async updateTarget(id, data) {
    const res = await this._api.put(`/api/backups/targets/${id}`, data)
    return res.data
  }

  async deleteTarget(id) {
    await this._api.delete(`/api/backups/targets/${id}`)
    return true
  }

  // returns { ok, error? }; data (optional) overlays unsaved changes without saving them
  async testTarget(id, data) {
    const res = await this._api.post(`/api/backups/targets/${id}/test`, data)
    return res.data
  }

  // tests a target that is not saved yet; returns { ok, error? }
  async testNewTarget(data) {
    const res = await this._api.post('/api/backups/targets/test', data)
    return res.data
  }

  async getPanelPolicy() {
    const res = await this._api.get('/api/backups/panel/policy')
    return res.data
  }

  // omitted fields keep their value
  async updatePanelPolicy(policy) {
    const res = await this._api.put('/api/backups/panel/policy', policy)
    return res.data
  }

  // starts a panel backup, returns the (running) job
  async runPanelBackup() {
    const res = await this._api.post('/api/backups/panel/run')
    return res.data
  }

  // filters: { kind, status, serverId, page, limit }; returns { jobs, paging }
  async getJobs(filters = {}) {
    const res = await this._api.get('/api/backups/jobs', filters)
    return res.data
  }

  async getJob(id) {
    const res = await this._api.get(`/api/backups/jobs/${id}`)
    return res.data
  }

  // relative URL of a panel backup archive (works with the session cookie)
  getPanelBackupUrl(jobId) {
    return `/api/backups/jobs/${jobId}/download`
  }

  // downloads a panel backup archive as a Blob
  async downloadPanelBackup(jobId) {
    const res = await this._api.get(this.getPanelBackupUrl(jobId), {}, {}, { responseType: 'blob' })
    return res.data
  }
}
