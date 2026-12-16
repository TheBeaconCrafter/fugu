import { describe, it, expect, vi, beforeEach } from 'vitest'
import { featureFlags, refreshFeatureFlags } from './featureFlags'

function fakeApi({ loggedIn = true, scopes = [], responses = {} } = {}) {
  return {
    auth: { isLoggedIn: () => loggedIn, hasScope: s => scopes.includes(s) },
    get: vi.fn(async (url, params, headers, options) => {
      const r = responses[url]
      if (r instanceof Error) return options.onError(r)
      return r
    })
  }
}

describe('refreshFeatureFlags', () => {
  beforeEach(() => {
    featureFlags.beaconlabs = true
    featureFlags.network = true
  })

  it('turns every flag off when logged out', async () => {
    const api = fakeApi({ loggedIn: false })
    await refreshFeatureFlags(api)
    expect(featureFlags).toEqual({ beaconlabs: false, network: false })
    expect(api.get).not.toHaveBeenCalled()
  })

  it('asks only for features the user may see', async () => {
    const api = fakeApi({ scopes: ['network.view'], responses: { '/api/network/status': { data: { enabled: true } } } })
    await refreshFeatureFlags(api)
    expect(featureFlags.network).toBe(true)
    expect(featureFlags.beaconlabs).toBe(false)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get.mock.calls[0][0]).toBe('/api/network/status')
  })

  it('follows the enabled flag and treats errors as off', async () => {
    const api = fakeApi({
      scopes: ['network.view', 'beaconlabs.view'],
      responses: { '/api/network/status': { data: { enabled: false } }, '/api/beaconlabs/status': new Error('404') }
    })
    await refreshFeatureFlags(api)
    expect(featureFlags).toEqual({ beaconlabs: false, network: false })
  })
})
