export class UserApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  async list(page = 1) {
    const res = await this._api.get('/api/users', { page })
    return res.data
  }

  async search(name, limit) {
    const query = { username: `*${name}*` }
    if (limit) query.limit = limit
    const res = await this._api.get('/api/users', query)
    return res.data.users
  }

  async searchEmail(email, limit) {
    const query = { email: `*${email}*` }
    if (limit) query.limit = limit
    const res = await this._api.get('/api/users', query)
    return res.data.users
  }

  async create(username, email, password) {
    const res = await this._api.post('/api/users', { username, email, password })
    return res.data.id
  }

  async get(id) {
    const res = await this._api.get(`/api/users/${id}`)
    return res.data
  }

  async getPermissions(id) {
    const res = await this._api.get(`/api/users/${id}/perms`)
    return res.data.scopes
  }

  async update(id, user) {
    await this._api.post(`/api/users/${id}`, user)
    return true
  }

  async updatePermissions(id, permissions) {
    await this._api.put(`/api/users/${id}/perms`, permissions)
    return true
  }

  // Fugu: transferTo (a user ID) moves the user's server access to that user
  // first, in the same transaction (needs users.perms.edit too)
  async delete(id, transferTo) {
    const params = transferTo ? { transferTo } : {}
    await this._api.delete(`/api/users/${id}`, params)
    return true
  }

  // Fugu user management (see docs/features/users.md)

  // filters: { q, username, email, status, role, admin, lastLoginAfter, lastLoginBefore, neverLoggedIn, sort, order, page, limit }
  async searchDetails(filters = {}) {
    const res = await this._api.get('/api/users/details', filters)
    return res.data
  }

  // Fugu: admins change another user's picture. file: a Blob/File (PNG, JPEG,
  // GIF or WebP, at most 2 MB); resolves to { source, url, gravatarUrl }
  async uploadAvatar(id, file, fileName = 'avatar.png') {
    const form = new FormData()
    form.append('avatar', file, fileName)
    const res = await this._api.post(`/api/users/${id}/avatar`, form)
    return res.data
  }

  // Fugu: admins remove another user's uploaded pictures; resolves to { source, url, gravatarUrl }
  async deleteAvatar(id) {
    const res = await this._api.delete(`/api/users/${id}/avatar`)
    return res.data
  }

  async getDetails(id) {
    const res = await this._api.get(`/api/users/${id}/details`)
    return res.data
  }

  // status: 'active' | 'suspended' | 'locked'
  async setStatus(id, status, reason = '') {
    await this._api.put(`/api/users/${id}/status`, { status, reason })
    return true
  }

  async suspend(id, reason = '') {
    return this.setStatus(id, 'suspended', reason)
  }

  async activate(id) {
    return this.setStatus(id, 'active')
  }

  async setPasswordResetRequired(id, required = true) {
    await this._api.put(`/api/users/${id}/password-reset-required`, { required })
    return true
  }

  async sendPasswordReset(id, returnLink = false) {
    const res = await this._api.post(`/api/users/${id}/password-reset`, { returnLink })
    return res.data
  }

  async sendInvite(id, returnLink = false) {
    const res = await this._api.post(`/api/users/${id}/invite`, { returnLink })
    return res.data
  }

  // which: { otp: true, passkeys: true } (both default to true)
  async resetTwoFactor(id, which = {}) {
    await this._api.post(`/api/users/${id}/2fa/reset`, which)
    return true
  }

  async getSessions(id) {
    const res = await this._api.get(`/api/users/${id}/sessions`)
    return res.data
  }

  async revokeSessions(id) {
    await this._api.delete(`/api/users/${id}/sessions`)
    return true
  }

  async revokeSession(id, sessionId) {
    await this._api.delete(`/api/users/${id}/sessions/${sessionId}`)
    return true
  }

  async getClients(id) {
    const res = await this._api.get(`/api/users/${id}/clients`)
    return res.data
  }

  async revokeClient(id, clientId) {
    await this._api.delete(`/api/users/${id}/clients/${encodeURIComponent(clientId)}`)
    return true
  }

  async getServerAccess(id) {
    const res = await this._api.get(`/api/users/${id}/servers`)
    return res.data
  }

  // mode: 'merge' (add the roles' scopes) or 'replace' (global scopes become exactly the roles' scopes)
  async applyRoles(id, roleIds, mode = 'merge') {
    await this._api.put(`/api/users/${id}/roles`, { roleIds, mode })
    return true
  }

  async removeRole(id, roleId) {
    await this._api.delete(`/api/users/${id}/roles/${roleId}`)
    return true
  }

  // action: suspend | lock | activate | delete | assignRoles | addScopes | removeScopes | revokeSessions | requirePasswordReset
  // options: { reason, roleIds, mode, scopes, transferTo (delete only) }
  async bulk(action, userIds, options = {}) {
    const res = await this._api.post('/api/users/bulk', { ...options, action, userIds })
    return res.data
  }
}
