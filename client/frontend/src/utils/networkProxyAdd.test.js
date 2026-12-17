import { describe, expect, it } from 'vitest'
import { isProxyMember, missingProxies, needsRestart, proxyKey, proxyRegisterRequest, validProxyName } from './networkProxyAdd'

const proxies = [
  { serverId: 'na', name: 'Proxy NA', running: true, beaconlabs: { runtimeRegister: true } },
  { serverId: 'eu', name: 'Proxy EU', running: true },
  { serverId: 'old', name: 'Old', running: false }
]

describe('proxyKey', () => {
  it('keeps a valid proxy name', () => {
    expect(proxyKey({ name: 'Survival', proxyName: 'survival' })).toBe('survival')
  })
  it('makes one from the name', () => {
    expect(proxyKey({ name: 'Build Event #2!', proxyName: 'Build Event #2!' })).toBe('build-event-2')
    expect(proxyKey({ name: '!!!', serverId: 'ABC123' })).toBe('abc123')
    expect(proxyKey({ name: 'x'.repeat(80) })).toHaveLength(64)
  })
  it('validates names', () => {
    expect(validProxyName('ok_name-1')).toBe(true)
    expect(validProxyName('Not ok')).toBe(false)
    expect(validProxyName('')).toBe(false)
  })
})

describe('missingProxies', () => {
  it('lists the proxies the server is not on', () => {
    expect(missingProxies({ serverId: 's', onProxies: ['na'] }, proxies).map((p) => p.serverId)).toEqual(['eu', 'old'])
  })
  it('has nothing for proxies themselves', () => {
    expect(isProxyMember({ software: 'velocity' })).toBe(true)
    expect(missingProxies({ serverId: 'na', role: 'proxy' }, proxies)).toEqual([])
    expect(missingProxies(null, proxies)).toEqual([])
  })
})

describe('needsRestart', () => {
  it('is true for a running proxy without runtime register', () => {
    expect(needsRestart(proxies, ['na'])).toBe(false)
    expect(needsRestart(proxies, ['na', 'eu'])).toBe(true)
    expect(needsRestart(proxies, ['old'])).toBe(false)
  })
})

describe('proxyRegisterRequest', () => {
  const member = { serverId: 'ev1', name: 'Build Event', proxyName: 'Build Event' }
  it('builds the request', () => {
    expect(proxyRegisterRequest(member, { proxies: ['na'], name: 'build-event' })).toEqual({
      selector: { servers: ['ev1'] },
      proxies: ['na'],
      name: 'build-event'
    })
    expect(proxyRegisterRequest({ ...member, proxyName: 'event' }, { proxies: ['na', 'eu'], name: 'event', tryList: true, restart: 'when-empty' })).toEqual({
      selector: { servers: ['ev1'] },
      proxies: ['na', 'eu'],
      try: true,
      restartProxies: 'when-empty'
    })
  })
  it('refuses unusable input', () => {
    expect(proxyRegisterRequest(member, { proxies: [] })).toBeNull()
    expect(proxyRegisterRequest(member, { proxies: ['na'], name: 'Bad name' })).toBeNull()
    expect(proxyRegisterRequest(null, { proxies: ['na'] })).toBeNull()
  })
})
