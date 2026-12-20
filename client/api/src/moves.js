// Fugu: moving servers between nodes (docs/features/server-move.md).
// Every route needs the panel's global admin scope.
const enc = encodeURIComponent

export class MoveApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // params: { serverId, limit }; newest first
  async list(params = {}) {
    const res = await this._api.get('/api/moves', params)
    return res.data
  }

  async get(id) {
    const res = await this._api.get(`/api/moves/${enc(id)}`)
    return res.data
  }

  // what a move would do: { ready, problems, warnings, running, backups, ip, newIp, replacesMoveId, ... }
  async check(serverId, nodeId) {
    const res = await this._api.post('/api/moves/check', { serverId, nodeId })
    return res.data
  }

  // start: true/false, or undefined to start it again only when it was running; resolves to the move
  async start(serverId, nodeId, start) {
    const body = { serverId, nodeId }
    if (start !== undefined && start !== null) body.start = start
    const res = await this._api.post('/api/moves', body)
    return res.data
  }

  // options: { start, force }; resolves to the rollback (a move record of kind "rollback")
  async rollback(id, options = {}) {
    const res = await this._api.post(`/api/moves/${enc(id)}/rollback`, options)
    return res.data
  }

  // deletes the copy a move left on its old node; resolves to the move
  async cleanup(id) {
    const res = await this._api.post(`/api/moves/${enc(id)}/cleanup`)
    return res.data
  }
}
