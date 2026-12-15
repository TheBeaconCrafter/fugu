// Fugu permission roles: named sets of global scopes (see docs/features/users.md)
export class RoleApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  async list() {
    const res = await this._api.get('/api/roles')
    return res.data
  }

  async get(id) {
    const res = await this._api.get(`/api/roles/${id}`)
    return res.data
  }

  async create(name, description = '', scopes = []) {
    const res = await this._api.post('/api/roles', { name, description, scopes })
    return res.data
  }

  async update(id, name, description = '', scopes = []) {
    const res = await this._api.put(`/api/roles/${id}`, { name, description, scopes })
    return res.data
  }

  async delete(id) {
    await this._api.delete(`/api/roles/${id}`)
    return true
  }

  // every scope the panel knows: [{ value, forServer }]
  async listScopes() {
    const res = await this._api.get('/api/scopes')
    return res.data
  }
}
