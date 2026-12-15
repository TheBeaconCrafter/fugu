export class NodeApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  fixNode(node) {
    return {
      ...node,
      publicPort: Number(node.publicPort),
      privatePort: Number(node.privatePort),
      sftpPort: Number(node.sftpPort)
    }
  }

  async list() {
    const res = await this._api.get('/api/nodes')
    return res.data
  }

  async get(id) {
    const res = await this._api.get(`/api/nodes/${id}`)
    return res.data
  }

  async deployment(id) {
    const res = await this._api.get(`/api/nodes/${id}/deployment`)
    return res.data
  }

  async features(id) {
    const res = await this._api.get(`/api/nodes/${id}/features`, undefined, undefined, { unhandledErrors: [500] })
    return res.data
  }

  async create(node) {
    const res = await this._api.post('/api/nodes/', this.fixNode(node))
    // Fugu panels answer with the created node; upstream ones with no body
    if (res && res.data && Number.isInteger(res.data.id)) return res.data.id
    try {
      const nodes = await this.list()
      return nodes.find(n => n.name === node.name).id
    } catch (e) {
      return -1
    }
  }

  async update(id, node) {
    await this._api.put(`/api/nodes/${id}`, this.fixNode(node))
    return true
  }

  // Fugu: sets the node's nickname ('' clears it). Nodes carry nickname and
  // displayName (nickname, else name, else public host) in every response.
  async setNickname(id, nickname) {
    await this._api.put(`/api/nodes/${id}`, { nickname: nickname || '' })
    return true
  }

  // The label to show for a node view, for servers that predate displayName.
  getDisplayName(node) {
    if (!node) return undefined
    return node.displayName || node.nickname || node.name || node.publicHost
  }

  async delete(id) {
    await this._api.delete(`/api/nodes/${id}`)
    return true
  }
}
