// Fugu-only: client for the optional BeaconLabs (BeaconLabsVelocity) integration
// under /api/beaconlabs. See docs/features/beaconlabs.md for payloads and scopes.
//
// Every method that takes `opts` accepts { server } to pick one of the configured
// proxy servers (default: the first one), and list methods accept { limit, offset }.

const base = '/api/beaconlabs'

function clean(params = {}) {
  const out = {}
  Object.keys(params).forEach(k => {
    if (params[k] !== undefined && params[k] !== null && params[k] !== '') out[k] = params[k]
  })
  return out
}

export class BeaconLabsApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // ---- status and settings (beaconlabs.view / beaconlabs.settings)

  async status() {
    const res = await this._api.get(`${base}/status`)
    return res.data
  }

  async getSettings() {
    const res = await this._api.get(`${base}/settings`)
    return res.data
  }

  // Partial update; database.password is write-only (omit to keep it,
  // database.clearPassword: true to remove it).
  async updateSettings(changes) {
    const res = await this._api.put(`${base}/settings`, changes)
    return res.data
  }

  // Tests the database connection, optionally with unsaved changes.
  async testConnection(changes) {
    const res = await this._api.post(`${base}/settings/test`, changes || {})
    return res.data
  }

  // Reads the database section of the plugin's config.yml; apply=true stores it.
  // pluginDir reads from an unsaved plugin folder; the folder name is matched
  // case-insensitively. requestOpts are passed to the client (e.g. { onError }).
  async importSettings(server, apply = false, pluginDir = '', requestOpts = {}) {
    const res = await this._api.post(`${base}/settings/import`, clean({ server, apply, pluginDir }), {}, {}, requestOpts)
    return res.data
  }

  // ---- overview

  async state(opts = {}) {
    const res = await this._api.get(`${base}/state`, clean(opts))
    return res.data
  }

  async metrics() {
    const res = await this._api.get(`${base}/metrics`)
    return res.data
  }

  // ---- players

  // opts: { search, sort: 'lastSeen'|'playtime'|'name'|'firstJoin', limit, offset }
  async listPlayers(opts = {}) {
    const res = await this._api.get(`${base}/players`, clean(opts))
    return res.data
  }

  async getPlayer(uuid) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}`)
    return res.data
  }

  async getPlayerPunishments(uuid, opts = {}) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/punishments`, clean(opts))
    return res.data
  }

  async getPlayerReports(uuid, opts = {}) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/reports`, clean(opts))
    return res.data
  }

  async getPlayerSessions(uuid, opts = {}) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/sessions`, clean(opts))
    return res.data
  }

  async getPlayerFriends(uuid) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/friends`)
    return res.data
  }

  async getPlayerSettings(uuid) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/settings`)
    return res.data
  }

  // needs beaconlabs.ips.view
  async getPlayerIps(uuid, opts = {}) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/ips`, clean(opts))
    return res.data
  }

  // Known names, 30 day session summary, logins, punishment counts, reports
  // by/against, friends and screening of one player.
  async getPlayerDetails(uuid) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/details`)
    return res.data
  }

  // needs beaconlabs.ips.view: other accounts seen on the player's IPs
  async getPlayerAlts(uuid) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/alts`)
    return res.data
  }

  // { uuid: name } for up to 100 UUIDs; remote=true also asks Mojang (cached)
  // for online mode UUIDs the plugin database has no name for.
  async resolveNames(uuids, remote = false) {
    const res = await this._api.get(`${base}/names`, clean({ uuid: (uuids || []).join(','), remote: remote ? 'true' : undefined }))
    return res.data
  }

  // needs beaconlabs.ips.view: anti-abuse cache entry, players and screening of one IP
  async getIp(ip) {
    const res = await this._api.get(`${base}/ips/${encodeURIComponent(ip)}`)
    return res.data
  }

  // days: 7, 14, 30 or 90. Daily series, logins by hour, peak online, top
  // playtime and recent events.
  async activity(days = 30) {
    const res = await this._api.get(`${base}/activity`, { days })
    return res.data
  }

  async getPlayerChatlog(uuid, opts = {}) {
    const res = await this._api.get(`${base}/players/${encodeURIComponent(uuid)}/chatlog`, clean(opts))
    return res.data
  }

  async lookupPlayer(name) {
    const res = await this._api.get(`${base}/lookup`, { name })
    return res.data
  }

  // needs beaconlabs.ips.view
  async getPlayersByIp(ip) {
    const res = await this._api.get(`${base}/ips/${encodeURIComponent(ip)}/players`)
    return res.data
  }

  // ---- punishments

  // opts: { type: 'ban'|'mute'|'kick'|'warn', active: true, search, player, limit, offset }
  async listPunishments(opts = {}) {
    const res = await this._api.get(`${base}/punishments`, clean(opts))
    return res.data
  }

  async getPunishment(id) {
    const res = await this._api.get(`${base}/punishments/${encodeURIComponent(id)}`)
    return res.data
  }

  async revokePunishment(id) {
    const res = await this._api.post(`${base}/punishments/${encodeURIComponent(id)}/revoke`)
    return res.data
  }

  async deletePunishment(id) {
    await this._api.delete(`${base}/punishments/${encodeURIComponent(id)}`)
    return true
  }

  // ---- reports

  // opts: { status: 'OPEN'|'IN_PROGRESS'|'RESOLVED'|'REJECTED', search, limit, offset }
  async listReports(opts = {}) {
    const res = await this._api.get(`${base}/reports`, clean(opts))
    return res.data
  }

  async getReport(id) {
    const res = await this._api.get(`${base}/reports/${encodeURIComponent(id)}`)
    return res.data
  }

  // ---- whitelist, legal, anti-abuse, playtime

  async listWhitelist(opts = {}) {
    const res = await this._api.get(`${base}/whitelist`, clean(opts))
    return res.data
  }

  async listLegalAcceptances(opts = {}) {
    const res = await this._api.get(`${base}/legal`, clean(opts))
    return res.data
  }

  // Reset one player (playerUuid) or everyone (all: true).
  async resetLegal({ playerUuid, all } = {}) {
    const res = await this._api.post(`${base}/legal/reset`, clean({ playerUuid, all }))
    return res.data
  }

  async antiAbuse(opts = {}) {
    const res = await this._api.get(`${base}/antiabuse`, clean(opts))
    return res.data
  }

  // needs beaconlabs.ips.view; opts: { filter: 'whitelisted'|'blacklisted'|'flagged', search, limit, offset }
  async listAbuseIps(opts = {}) {
    const res = await this._api.get(`${base}/antiabuse/ips`, clean(opts))
    return res.data
  }

  async listFlaggedPlayers(opts = {}) {
    const res = await this._api.get(`${base}/antiabuse/flagged`, clean(opts))
    return res.data
  }

  async topPlaytime(limit = 10) {
    const res = await this._api.get(`${base}/playtime/top`, { limit })
    return res.data
  }

  // ---- console actions (beaconlabs.manage)

  async listActions() {
    const res = await this._api.get(`${base}/actions`)
    return res.data
  }

  // action: { action, player, duration, reason, reasonKey, reportId, status,
  // enabled, ip, server, mode, proxyServer, waitMs }
  async runAction(action) {
    const res = await this._api.post(`${base}/actions`, action)
    return res.data
  }

  // ---- read-only live queries (beaconlabs.view, allowed in read-only mode)

  async listLiveQueries() {
    const res = await this._api.get(`${base}/live`)
    return res.data
  }

  // name from listLiveQueries(); opts: { server, waitMs }
  async runLiveQuery(name, opts = {}) {
    const res = await this._api.get(`${base}/live/${encodeURIComponent(name)}`, clean(opts))
    return res.data
  }

  // ---- config files and logs

  async listConfigFiles() {
    const res = await this._api.get(`${base}/config`)
    return res.data
  }

  async getConfigFile(name, opts = {}) {
    const res = await this._api.get(`${base}/config/${encodeURIComponent(name)}`, clean(opts))
    return res.data
  }

  // Secrets shown as "********" may be sent back unchanged to keep them.
  async updateConfigFile(name, content, opts = {}) {
    const res = await this._api.put(`${base}/config/${encodeURIComponent(name)}`, { content }, clean(opts))
    return res.data
  }

  async getBadwords(opts = {}) {
    const res = await this._api.get(`${base}/badwords`, clean(opts))
    return res.data.words
  }

  async setBadwords(words, opts = {}) {
    const res = await this._api.put(`${base}/badwords`, { words }, clean(opts))
    return res.data.words
  }

  // opts: { source: 'console'|'file', since, level, search, limit, server }.
  // To tail the console, pass the returned epoch as `since` on the next call.
  async logs(opts = {}) {
    const res = await this._api.get(`${base}/logs`, clean(opts))
    return res.data
  }
}
