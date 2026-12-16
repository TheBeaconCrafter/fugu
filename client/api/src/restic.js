// Fugu: restic backups run by the nodes (docs/features/network.md, "Restic").
// Passwords and rclone configs are write-only: profiles never return them.
const enc = encodeURIComponent

export class ResticApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  async getProfiles() {
    const res = await this._api.get('/api/restic/profiles')
    return res.data
  }

  async getProfile(id) {
    const res = await this._api.get(`/api/restic/profiles/${enc(id)}`)
    return res.data
  }

  async createProfile(data) {
    const res = await this._api.post('/api/restic/profiles', data)
    return res.data
  }

  // omit password / rcloneConfig to keep them
  async updateProfile(id, data) {
    const res = await this._api.put(`/api/restic/profiles/${enc(id)}`, data)
    return res.data
  }

  async deleteProfile(id) {
    await this._api.delete(`/api/restic/profiles/${enc(id)}`)
    return true
  }

  // resolves to the run
  async runProfile(id) {
    const res = await this._api.post(`/api/restic/profiles/${enc(id)}/run`)
    return res.data
  }

  // params: { profile, limit }
  async getRuns(params = {}) {
    const res = await this._api.get('/api/restic/runs', params)
    return res.data
  }

  async getRun(id) {
    const res = await this._api.get(`/api/restic/runs/${enc(id)}`)
    return res.data
  }

  // stops a running run; resolves to the run
  async cancelRun(id) {
    const res = await this._api.post(`/api/restic/runs/${enc(id)}/cancel`)
    return res.data
  }

  // script: a shell backup script; resolves to { profile, notes }
  async importScript(script) {
    const res = await this._api.post('/api/restic/import-script', { script })
    return res.data
  }

  // { nodeId, supported, message, capabilities: { restic, rclone, serversFolder, user } }
  async getCapabilities(nodeId) {
    const res = await this._api.get(`/api/restic/capabilities/${enc(nodeId)}`)
    return res.data
  }
}
