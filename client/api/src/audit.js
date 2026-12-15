// Fugu audit log (see docs/features/users.md)
export class AuditApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // filters: { actor, action, targetType, targetId, ip, success, since, until, order, page, limit }
  // action may end with * for a prefix match (e.g. 'user.*'); since/until are RFC 3339 timestamps
  async search(filters = {}) {
    const res = await this._api.get('/api/audit', filters)
    return res.data
  }

  async actions() {
    const res = await this._api.get('/api/audit/actions')
    return res.data
  }
}
