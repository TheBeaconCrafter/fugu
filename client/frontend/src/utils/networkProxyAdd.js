// Adding an existing server to proxies from the network screen (action
// proxy-register, docs/features/network.md).

const NAME = /^[a-z0-9_-]{1,64}$/
const PROXY_SOFTWARE = ['velocity', 'bungeecord', 'waterfall']

export const isProxyMember = (m) => m?.role === 'proxy' || PROXY_SOFTWARE.includes(m?.software)

export const validProxyName = (name) => NAME.test(String(name || ''))

// the key in the proxies' server lists, like proxyNameFor in
// network/action_proxy.go: the proxy name, else the name made safe
export function proxyKey(member) {
  if (validProxyName(member?.proxyName)) return member.proxyName
  const name = String(member?.name || '')
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 64)
    .replace(/-+$/, '')
  return name || String(member?.serverId || '').toLowerCase()
}

// the proxies the server is not on yet
export function missingProxies(member, proxies = []) {
  if (!member || isProxyMember(member)) return []
  const on = new Set(member.onProxies || [])
  return proxies.filter((p) => !on.has(p.serverId))
}

// true when one of the chosen proxies can't register servers at runtime, so
// the restart choice matters
export function needsRestart(proxies = [], chosen = []) {
  return proxies.some((p) => chosen.includes(p.serverId) && p.running && !p.beaconlabs?.runtimeRegister)
}

// the proxy-register request, or null when the form is not usable
export function proxyRegisterRequest(member, { proxies = [], name = '', tryList = false, restart = '' } = {}) {
  if (!member || !proxies.length) return null
  const key = String(name || '').trim()
  if (key && !validProxyName(key)) return null
  const req = { selector: { servers: [member.serverId] }, proxies: [...proxies] }
  if (key && key !== proxyKey(member)) req.name = key
  else if (key && !validProxyName(member.proxyName)) req.name = key
  if (tryList) req.try = true
  if (restart && restart !== 'none') req.restartProxies = restart
  return req
}
