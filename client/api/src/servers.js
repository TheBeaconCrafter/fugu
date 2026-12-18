export class ServerApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  async create(data) {
    const c = (crypto || {}).getRandomValues ? crypto : ((crypto || {}).webcrypto || {}).getRandomValues ? crypto.webcrypto.getRandomValues : undefined
    if (c === undefined) throw new Error('no suitable crypto found')
    const id = Array.from(c.getRandomValues(new Uint8Array(4))).map(b => b.toString(16).padStart(2, '0')).join('')
    await this._api.put(`/api/servers/${id}`, data)
    return id
  }

  async list(page = 1, pageSize, name) {
    const query = { page }
    if (pageSize) query.limit = pageSize
    if (name) query.name = `*${name}*`
    const res = await this._api.get('/api/servers', query)
    return res.data
  }

  async get(id, withSocket = true) {
    const res = await this._api.get(`/api/servers/${id}?perms`)
    if (withSocket) {
      return new Server(this._api, res.data)
    } else {
      return res.data
    }
  }

  async getStatus(id) {
    const res = await this._api.get(`/api/servers/${id}/status`)
    if (res.data.installing) return 'installing'
    if (res.data.running) return 'online'
    return 'offline'
  }

  async getStats(id) {
    const res = await this._api.get(`/api/servers/${id}/stats`)
    return res.data
  }

  async getQuery(id) {
    const res = await this._api.get(`/api/servers/${id}/query`)
    return res.data
  }

  async canQuery(id) {
    await this._api.head(`/api/servers/${id}/query`)
    return true
  }

  async action(id, action, wait = false) {
    await this._api.post(`/api/servers/${id}/${action}?wait=${wait}`)
    return true
  }

  async start(id, wait = false) {
    return await this.action(id, 'start', wait)
  }

  async restart(id, wait = false) {
    return await this.action(id, 'restart', wait)
  }

  async stop(id, wait = false) {
    return await this.action(id, 'stop', wait)
  }

  async kill(id, wait = false) {
    return await this.action(id, 'kill', wait)
  }

  async install(id, wait = false) {
    return await this.action(id, 'install', wait)
  }

  async reload(id) {
    await this._api.post(`/api/servers/${id}/reload`)
    return true
  }

  async sendCommand(id, command) {
    await this._api.post(`/api/servers/${id}/console`, command)
    return true
  }

  async getConsole(id, time = 0) {
    const res = await this._api.get(`/api/servers/${id}/console?time=${time}`)
    return res.data
  }

  async updateName(id, name) {
    await this._api.put(`/api/servers/${id}/name/${encodeURIComponent(name)}`)
    return true
  }

  async getFlags(id) {
    const res = await this._api.get(`/api/servers/${id}/flags`)
    return res.data
  }

  async setFlags(id, flags) {
    await this._api.post(`/api/servers/${id}/flags`, flags)
    return true
  }

  async getDefinition(id) {
    const res = await this._api.get(`/api/servers/${id}/definition`)
    return res.data
  }

  async updateDefinition(id, data) {
    await this._api.put(`/api/servers/${id}/definition`, data)
    return true
  }

  async getData(id) {
    const res = await this._api.get(`/api/servers/${id}/data`)
    return res.data
  }

  async adminUpdateData(id, data) {
    await this._api.put(`/api/servers/${id}/data`, data)
    return true
  }

  async updateData(id, data) {
    await this._api.post(`/api/servers/${id}/data`, data)
    return true
  }

  async getUsers(id) {
    const res = await this._api.get(`/api/servers/${id}/user`)
    return res.data
  }

  async getUser(id, email) {
    const res = await this._api.get(`/api/servers/${id}/user/${email}`)
    return res.data
  }

  async updateUser(id, user) {
    await this._api.put(`/api/servers/${id}/user/${user.email}`, user)
    return true
  }

  async deleteUser(id, email) {
    await this._api.delete(`/api/servers/${id}/user/${email}`)
    return true
  }

  getFileUrl (id, path) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    path = encodeURIComponent(path)
    path = path.replace(/%2F/g, '/')
    return `/api/servers/${id}/file/${path}`
  }

  async getFile(id, path = '', raw = false) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    const res = await this._api.get(
      this.getFileUrl(id, path),
      undefined,
      undefined,
      raw ? { responseType: 'arraybuffer' } : undefined
    )

    if (raw) {
      return new TextDecoder('utf-8').decode(new Uint8Array(res.data))
    } else {
      return res.data
    }
  }

  async fileExists(id, path) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    try {
      const res = await this._api._axios.get(this._api._host + this.getFileUrl(id, path))

      if (res.headers['content-disposition']) {
        return 'file'
      } else {
        return 'folder'
      }
    } catch (e) {
      if (e.response.status === 404) return false
      this._api._handleError(e)
    }
  }

  async uploadFile(id, path, content, onUploadProgress) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    let blob = null
    if (content instanceof Blob || content instanceof File) {
      blob = content
    } else if (typeof content === 'string') {
      blob = new Blob([content])
    } else {
      blob = new Blob([JSON.stringify(content)])
    }

    const data = new FormData()
    data.append('file', blob)

    await this._api.put(
      this.getFileUrl(id, path),
      data,
      undefined,
      { 'Content-Type': 'multipart/formdata' },
      { onUploadProgress }
    )
    return true
  }

  async createFolder(id, path) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    await this._api.put(
      this.getFileUrl(id, path),
      undefined,
      { folder: true }
    )
    return true
  }

  async archiveFile(id, destination, files) {
    if (destination.startsWith('/')) destination = destination.substring(1)
    if (!Array.isArray(files)) files = [files]
    files.map(file => file.startsWith('/') ? file.substring(1) : file)
    await this._api.post(`/api/servers/${id}/archive/${destination}`, files)
    return true
  }

  async extractFile(id, path, destination) {
    if (path.startsWith('/')) path = path.substring(1)
    await this._api.post(`/api/servers/${id}/extract/${path}`, undefined, { destination })
    return true
  }

  // Fugu: moves or renames a file or folder (both paths relative to the
  // server root). Expected failures are thrown as { status, code, msg }
  // without the global error handler: 400 invalid target, 404 missing
  // source, 409 target exists, 501 the node runs an upstream daemon.
  async moveFile(id, from, to, overwrite = false) {
    if (to.startsWith('/')) to = to.substring(1)
    const body = { action: 'move', to }
    if (overwrite) body.overwrite = true
    await this._api.post(this.getFileUrl(id, from), body, undefined, undefined, {
      onError: (e) => {
        const status = e && e.response ? e.response.status : undefined
        if ([400, 404, 409, 501].indexOf(status) !== -1) {
          const error = (e.response.data || {}).error || {}
          throw { status, code: error.code, msg: error.msg }
        }
      }
    })
    return true
  }

  async getBackups(id) {
    const res = await this._api.get(`/api/servers/${id}/backup`)
    return res.data
  }

  async createBackup(id, name) {
    await this._api.post(`/api/servers/${id}/backup/create`, undefined, { name })
    return true
  }

  async deleteBackup(id, backupId) {
    await this._api.delete(`/api/servers/${id}/backup/${backupId}`)
    return true
  }

  async restoreBackup(id, backupId) {
    await this._api.post(`/api/servers/${id}/backup/restore/${backupId}`)
    return true
  }

  getBackupUrl (id,backupId) {
    return `/api/servers/${id}/backup/download/${backupId}`
  }

  // Fugu: the server Software tab (docs/features/server-software.md)
  // -> { eligible, reason, software, version, addons }
  async getSoftwareStatus(id) {
    const res = await this._api.get(`/api/servers/${id}/software/status`)
    return res.data
  }

  async getSoftware(id, search = true) {
    const res = await this._api.get(`/api/servers/${id}/software`, search ? undefined : { search: false })
    return res.data
  }

  // -> { results: [{ name, description, author, downloads, iconUrl, plugin, source, installed }], warnings }
  async searchSoftwarePlugins(id, q) {
    const res = await this._api.get(`/api/servers/${id}/software/search`, { q })
    return res.data
  }

  // request: { kind: software|plugins|install|remove, version, build, newMinecraft, plugins, all, allowMajor,
  // plugin, source, backup, restart: now|next } -> plan { hash, items, skipped, nothing, warnings, notes, ... }
  async planSoftware(id, request) {
    const res = await this._api.post(`/api/servers/${id}/software/plan`, request)
    return res.data
  }

  // request as planSoftware with the reviewed planHash -> job
  async applySoftware(id, request) {
    const res = await this._api.post(`/api/servers/${id}/software/apply`, request)
    return res.data
  }

  async getSoftwareJobs(id, limit = 10) {
    const res = await this._api.get(`/api/servers/${id}/software/jobs`, { limit })
    return res.data
  }

  async getSoftwareJob(id, jobId) {
    const res = await this._api.get(`/api/servers/${id}/software/jobs/${jobId}`)
    return res.data
  }

  async rollbackSoftwareJob(id, jobId) {
    const res = await this._api.post(`/api/servers/${id}/software/jobs/${jobId}/rollback`)
    return res.data
  }

  // "looks good": deletes the rollback files -> { job, servers }
  async finalizeSoftwareJob(id, jobId) {
    const res = await this._api.post(`/api/servers/${id}/software/jobs/${jobId}/finalize`)
    return res.data
  }

  // Fugu: scheduled backups (docs/features/backups.md)
  async getBackupPolicy(id) {
    const res = await this._api.get(`/api/servers/${id}/backups/policy`)
    return res.data
  }

  // omitted fields keep their value
  async updateBackupPolicy(id, policy) {
    const res = await this._api.put(`/api/servers/${id}/backups/policy`, policy)
    return res.data
  }

  // [{ id, name, type }]
  async getBackupTargets(id) {
    const res = await this._api.get(`/api/servers/${id}/backups/targets`)
    return res.data
  }

  async getBackupCapabilities(id) {
    const res = await this._api.get(`/api/servers/${id}/backups/capabilities`)
    return res.data
  }

  // filters: { kind, status, page, limit }; returns { jobs, paging }
  async getBackupJobs(id, filters = {}) {
    const res = await this._api.get(`/api/servers/${id}/backups/jobs`, filters)
    return res.data
  }

  async getBackupJob(id, jobId) {
    const res = await this._api.get(`/api/servers/${id}/backups/jobs/${jobId}`)
    return res.data
  }

  // runs a backup with the server's policy settings, returns the (running) job
  async runBackupJob(id) {
    const res = await this._api.post(`/api/servers/${id}/backups/jobs`)
    return res.data
  }

  // options: { stopServer }; returns the (running) restore job
  async restoreBackupJob(id, jobId, options = {}) {
    const res = await this._api.post(`/api/servers/${id}/backups/jobs/${jobId}/restore`, options)
    return res.data
  }

  async deleteFile(id, path) {
    if (path.indexOf('/') === 0) path = path.substring(1)
    await this._api.delete(this.getFileUrl(id, path))
    return true
  }

  async delete(id, skipNode = false) {
    await this._api.delete(`/api/servers/${id}${skipNode ? '?skipNode' : ''}`)
    return true
  }

  // Fugu identity: slugs, banners and icons (see docs/features/identity.md)

  // Gets a server by its slug. Resolves to the same shape as get(); rejects
  // with status 404 when the slug is unknown or the server is not visible.
  async getBySlug(slug, withSocket = true) {
    const res = await this._api.get(`/api/servers/by-slug/${encodeURIComponent(slug)}?perms`)
    if (withSocket) {
      return new Server(this._api, res.data)
    } else {
      return res.data
    }
  }

  // Gets a server by identifier or slug, for routes that accept both. The
  // identifier is tried first (slugs never equal an existing identifier);
  // when it is unknown and the segment could be a slug, the slug lookup
  // follows. Resolves to null instead of raising an error toast when
  // neither matches.
  async resolve(idOrSlug, withSocket = true) {
    const notFound = e => (e && e.response && e.response.status === 404) ? { data: null } : undefined
    const segment = String(idOrSlug || '')
    let res = await this._api.get(`/api/servers/${encodeURIComponent(segment)}?perms`, undefined, undefined, { onError: notFound })
    if (!res || !res.data) {
      if (!/^[a-z0-9]+(-[a-z0-9]+)*$/.test(segment)) return null
      res = await this._api.get(`/api/servers/by-slug/${encodeURIComponent(segment)}?perms`, undefined, undefined, { onError: notFound })
      if (!res || !res.data) return null
    }
    return withSocket ? new Server(this._api, res.data) : res.data
  }

  // Sets the slug (an empty string removes it). Resolves to the identity
  // { slug?, bannerUrl?, iconUrl?, defaultBannerUrl? }.
  async setSlug(id, slug) {
    const res = await this._api.put(`/api/servers/${id}/slug`, { slug: slug || '' })
    return res.data
  }

  async removeSlug(id) {
    const res = await this._api.delete(`/api/servers/${id}/slug`)
    return res.data
  }

  // Uploads a custom image. kind is 'banner' or 'icon', file a File or Blob
  // (png, jpeg, webp or gif). Resolves to the identity.
  async uploadImage(id, kind, file, onUploadProgress) {
    if (kind !== 'banner' && kind !== 'icon') throw new Error('kind must be banner or icon')
    const data = new FormData()
    data.append('file', file)
    const res = await this._api.post(
      `/api/servers/${id}/${kind}`,
      data,
      undefined,
      undefined,
      { onUploadProgress }
    )
    return res.data
  }

  // Removes a custom image so the default is used again. Resolves to the identity.
  async resetImage(id, kind) {
    if (kind !== 'banner' && kind !== 'icon') throw new Error('kind must be banner or icon')
    const res = await this._api.delete(`/api/servers/${id}/${kind}`)
    return res.data
  }

  async uploadBanner(id, file, onUploadProgress) {
    return await this.uploadImage(id, 'banner', file, onUploadProgress)
  }

  async resetBanner(id) {
    return await this.resetImage(id, 'banner')
  }

  async uploadIcon(id, file, onUploadProgress) {
    return await this.uploadImage(id, 'icon', file, onUploadProgress)
  }

  async resetIcon(id) {
    return await this.resetImage(id, 'icon')
  }

  // The picture to show as a server's banner: the custom one, else the
  // bundled hero of its template icon, else undefined. Takes a server view.
  getBannerUrl(server) {
    return (server || {}).bannerUrl || (server || {}).defaultBannerUrl
  }
}

class Server {
  _expectClose = false
  _connectionAttemptsFailed = 0
  _connectionAttemptsMax = 5
  _connectionFailReset = null
  _socket = null
  _api = null
  _tasks = []
  _emitter = null
  readyState = WebSocket.CONNECTING

  constructor(api, serverData) {
    // inlined https://github.com/ai/nanoevents because just depending on it breaks nodejs somehow...
    this._emitter = {
      events: {},
      emit(event, ...args) {
        let callbacks = this.events[event] || []
        for (let i = 0, length = callbacks.length; i < length; i++) {
          callbacks[i](...args)
        }
      },
      on(event, cb) {
        this.events[event]?.push(cb) || (this.events[event] = [cb])
        return () => {
          this.events[event] = this.events[event]?.filter(i => cb !== i)
        }
      }
    }

    this.id = serverData.server.id
    this.ip = serverData.server.ip
    this.name = serverData.server.name
    this.node = serverData.server.node
    this.port = serverData.server.port
    this.type = serverData.server.type
    this.icon = serverData.server.icon
    this.slug = serverData.server.slug
    this.bannerUrl = serverData.server.bannerUrl
    this.iconUrl = serverData.server.iconUrl
    this.defaultBannerUrl = serverData.server.defaultBannerUrl
    this._scopes = serverData.permissions.scopes
    // Fugu: when the viewer's own access ends (unset: permanent)
    this.accessExpiresAt = serverData.permissions.expiresAt || null
    // Fugu: the viewer's own backup limits on the server (0: none)
    this.maxBackups = serverData.permissions.maxBackups || 0
    this.maxBackupStorageMb = serverData.permissions.maxBackupStorageMb || 0
    // Fugu: when the Minecraft network screen tears the server down (unset: not temporary)
    this.temporary = serverData.server.temporary || null
    this._api = api
    this._openSocket()
    this.emit('open')
  }

  hasScope(scope) {
    if (this._scopes.indexOf(scope) !== -1) return true
    if (this._scopes.indexOf('server.admin') !== -1) return true
    return this._api.auth.hasScope('admin')
  }

  on(event, cb) {
    return this._emitter.on(event, cb)
  }

  emit(event, data) {
    return this._emitter.emit(event, data)
  }

  _openSocket() {
    let host = this._api._host
    if (!host && typeof window !== 'undefined') {
      host = window.location.host
    }
    if (!host) throw new Error('cannot determine host to connect to')
    const protocol = host.indexOf('https://') === 0 ? 'wss' : 'ws'
    if (host.indexOf('http://') === 0) host = host.substr(7)
    if (host.indexOf('https://') === 0) host = host.substr(8)

    this._socket = new WebSocket(`${protocol}://${host}/api/servers/${this.id}/socket`)
    this.readyState = this._socket.readyState

    this._socket.addEventListener('open', e => this._onOpen(e))
    this._socket.addEventListener('message', e => this._onMessage(e))
    this._socket.addEventListener('close', e => this._onClose(e))
  }

  _onOpen(e) {
    this.readyState = this._socket.readyState
    this.emit('socket-open', e)
  }

  _onMessage(e) {
    this.readyState = this._socket.readyState
    const event = JSON.parse(e.data)

    this.emit('message', event)
    this.emit(event.type, event.data)
  }

  _onClose(e) {
    this.readyState = this._socket.readyState
    this.emit('socket-close', e)

    clearTimeout(this._connectionFailReset)
    if (this._expectClose) {
      this._cleanup()
    } else {
      // eslint-disable-next-line no-console
      console.warn('socket closed', e)
      if (this._connectionAttemptsFailed === this._connectionAttemptsMax) {
        // emit an error once after a certain number of failed retries
        // then keep retrying without emitting more errors until it works
        this._onError({ msg: 'Socket closed unexpectedly', event: e })
      }
      this._connectionAttemptsFailed += 1
      this._connectionFailReset = setTimeout(() => { this._connectionAttemptsFailed = 0 }, 30000)
      setTimeout(() => this._openSocket(), 5000)
    }
  }

  _onError(e) {
    // eslint-disable-next-line no-console
    console.error('SOCKET ERROR', e)

    this.readyState = this._socket.readyState
    this.emit('error', e)
  }

  _cleanup() {
    this._tasks.forEach(task => clearInterval(task))
  }

  startTask(f, interval) {
    f()
    const task = setInterval(f, interval)
    this._tasks.push(task)
    return task
  }

  stopTask(ref) {
    for (const task of this._tasks) {
      if (task === ref) clearInterval(ref)
    }
  }

  needsPolling() {
    const state = this._socket.readyState
    return state === WebSocket.CLOSING || state === WebSocket.CLOSED
  }

  async getStatus() {
    return await this._api.server.getStatus(this.id)
  }

  async getStats() {
    return await this._api.server.getStats(this.id)
  }

  async getQuery() {
    return await this._api.server.getQuery(this.id)
  }

  async canQuery() {
    return await this._api.server.canQuery(this.id)
  }

  async start() {
    return await this._api.server.start(this.id)
  }

  async restart() {
    return await this._api.server.restart(this.id)
  }

  async stop() {
    return await this._api.server.stop(this.id)
  }

  async kill() {
    return await this._api.server.kill(this.id)
  }

  async install() {
    return await this._api.server.install(this.id)
  }

  async reload() {
    return await this._api.server.reload(this.id)
  }

  async sendCommand(command) {
    return await this._api.server.sendCommand(this.id, command)
  }

  async getConsole(since = 0) {
    return await this._api.server.getConsole(this.id, since)
  }

  async updateName(name) {
    const r = await this._api.server.updateName(this.id, name)
    this.name = name
    return r
  }

  async getFlags() {
    return await this._api.server.getFlags(this.id)
  }

  async setFlags(flags) {
    return await this._api.server.setFlags(this.id, flags)
  }

  async getDefinition() {
    return await this._api.server.getDefinition(this.id)
  }

  async updateDefinition(data) {
    return await this._api.server.updateDefinition(this.id, data)
  }

  async getData() {
    return await this._api.server.getData(this.id)
  }

  async adminUpdateData(data) {
    return await this._api.server.adminUpdateData(this.id, data)
  }

  async updateData(data) {
    return await this._api.server.updateData(this.id, data)
  }

  async delete(skipNode = false) {
    return await this._api.server.delete(this.id, skipNode)
  }

  async getUsers() {
    return await this._api.server.getUsers(this.id)
  }

  async updateUser(user) {
    return await this._api.server.updateUser(this.id, user)
  }

  async deleteUser(email) {
    return await this._api.server.deleteUser(this.id, email)
  }

  getFileUrl(path) {
    return this._api.server.getFileUrl(this.id, path)
  }

  async getFile(path = '', raw = false) {
    return await this._api.server.getFile(this.id, path, raw)
  }

  async fileExists(path) {
    return await this._api.server.fileExists(this.id, path)
  }

  async uploadFile(path, content, onUploadProgress) {
    return await this._api.server.uploadFile(this.id, path, content, onUploadProgress)
  }

  async createFolder(path) {
    return await this._api.server.createFolder(this.id, path)
  }

  async archiveFile(destination, files) {
    return await this._api.server.archiveFile(this.id, destination, files)
  }

  async extractFile(path, destination) {
    return await this._api.server.extractFile(this.id, path, destination)
  }

  async moveFile(from, to, overwrite = false) {
    return await this._api.server.moveFile(this.id, from, to, overwrite)
  }

  async getBackups(){
    return await this._api.server.getBackups(this.id)
  }

  async createBackup(name){
    return await this._api.server.createBackup(this.id, name)
  }

  async deleteBackup(backupId){
    return await this._api.server.deleteBackup(this.id, backupId)
  }

  async restoreBackup(backupId){
    return await this._api.server.restoreBackup(this.id, backupId)
  }

   getBackupUrl(backupId){
    return this._api.server.getBackupUrl(this.id, backupId)
  }

  async getSoftwareStatus() {
    return await this._api.server.getSoftwareStatus(this.id)
  }

  async getSoftware(search = true) {
    return await this._api.server.getSoftware(this.id, search)
  }

  async searchSoftwarePlugins(q) {
    return await this._api.server.searchSoftwarePlugins(this.id, q)
  }

  async planSoftware(request) {
    return await this._api.server.planSoftware(this.id, request)
  }

  async applySoftware(request) {
    return await this._api.server.applySoftware(this.id, request)
  }

  async getSoftwareJobs(limit = 10) {
    return await this._api.server.getSoftwareJobs(this.id, limit)
  }

  async getSoftwareJob(jobId) {
    return await this._api.server.getSoftwareJob(this.id, jobId)
  }

  async rollbackSoftwareJob(jobId) {
    return await this._api.server.rollbackSoftwareJob(this.id, jobId)
  }

  async finalizeSoftwareJob(jobId) {
    return await this._api.server.finalizeSoftwareJob(this.id, jobId)
  }

  async getBackupPolicy() {
    return await this._api.server.getBackupPolicy(this.id)
  }

  async updateBackupPolicy(policy) {
    return await this._api.server.updateBackupPolicy(this.id, policy)
  }

  async getBackupTargets() {
    return await this._api.server.getBackupTargets(this.id)
  }

  async getBackupCapabilities() {
    return await this._api.server.getBackupCapabilities(this.id)
  }

  async getBackupJobs(filters = {}) {
    return await this._api.server.getBackupJobs(this.id, filters)
  }

  async getBackupJob(jobId) {
    return await this._api.server.getBackupJob(this.id, jobId)
  }

  async runBackupJob() {
    return await this._api.server.runBackupJob(this.id)
  }

  async restoreBackupJob(jobId, options = {}) {
    return await this._api.server.restoreBackupJob(this.id, jobId, options)
  }

  async deleteFile(path) {
    return await this._api.server.deleteFile(this.id, path)
  }

  async getOAuthClients() {
    return await this._api.server.getOAuthClients(this.id)
  }

  async createOAuthClient(name, description) {
    return await this._api.server.createOAuthClient(this.id, name, description)
  }

  async deleteOAuthClient(clientId) {
    return await this._api.server.deleteOAuthClient(this.id, clientId)
  }

  _applyIdentity(identity) {
    this.slug = identity.slug
    this.bannerUrl = identity.bannerUrl
    this.iconUrl = identity.iconUrl
    this.defaultBannerUrl = identity.defaultBannerUrl
    // lets views showing this server (header, settings) update together
    this.emit('identity', identity)
    return identity
  }

  async setSlug(slug) {
    return this._applyIdentity(await this._api.server.setSlug(this.id, slug))
  }

  async removeSlug() {
    return this._applyIdentity(await this._api.server.removeSlug(this.id))
  }

  async uploadImage(kind, file, onUploadProgress) {
    return this._applyIdentity(await this._api.server.uploadImage(this.id, kind, file, onUploadProgress))
  }

  async resetImage(kind) {
    return this._applyIdentity(await this._api.server.resetImage(this.id, kind))
  }

  getBannerUrl() {
    return this.bannerUrl || this.defaultBannerUrl
  }

  closeSocket() {
    this._expectClose = true
    this._cleanup()
    if (this.readyState === WebSocket.CONNECTING || this.readyState === WebSocket.OPEN) {
      this._socket.addEventListener('close', () => this.emit('close'))
      this._socket.close()
    } else {
      this.emit('close')
    }
  }
}
