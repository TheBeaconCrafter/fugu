import { describe, expect, it, vi } from 'vitest'
import { NetworkApi } from '../../../api/src/network.js'

// the network API keeps the last answer of the screen's list requests (stale-while-revalidate)
function fakeClient() {
  const calls = []
  const answers = {}
  const client = {
    calls,
    answers,
    get: vi.fn((url) => {
      calls.push(url)
      const a = answers[url]
      return a instanceof Promise ? a : Promise.resolve({ data: structuredClone(a) })
    }),
    post: vi.fn(async () => ({ data: { id: 1 } })),
    put: vi.fn(async () => ({ data: {} })),
    delete: vi.fn(async () => ({ data: [] }))
  }
  return client
}

describe('NetworkApi cache', () => {
  it('keeps the last answer per list and params, as a copy', async () => {
    const c = fakeClient()
    c.answers['/api/network/plugins'] = { plugins: [{ id: 'a' }] }
    c.answers['/api/network/jobs'] = [{ id: 1 }]
    const net = new NetworkApi(c)
    expect(net.cached('getPlugins')).toBeUndefined()
    const got = await net.getPlugins()
    expect(got).toEqual({ plugins: [{ id: 'a' }] })
    got.plugins.push({ id: 'changed by the page' })
    expect(net.cached('getPlugins')).toEqual({ plugins: [{ id: 'a' }] })
    net.cached('getPlugins').plugins.length = 0
    expect(net.cached('getPlugins').plugins).toHaveLength(1)
    await net.getJobs({ limit: 50 })
    expect(net.cached('getJobs', { limit: 50 })).toEqual([{ id: 1 }])
    expect(net.cached('getJobs')).toBeUndefined()
    // a new answer replaces the kept one
    c.answers['/api/network/plugins'] = { plugins: [] }
    await net.getPlugins()
    expect(net.cached('getPlugins')).toEqual({ plugins: [] })
  })

  it('shares overlapping requests of the same list', async () => {
    const c = fakeClient()
    let answer
    c.answers['/api/network/plugins/updates'] = new Promise((resolve) => (answer = resolve))
    const net = new NetworkApi(c)
    const a = net.getPluginUpdates()
    const b = net.getPluginUpdates()
    answer({ data: { items: [1] } })
    const [ra, rb] = await Promise.all([a, b])
    expect(c.calls).toEqual(['/api/network/plugins/updates'])
    expect(ra).toEqual({ items: [1] })
    expect(rb).toEqual({ items: [1] })
    expect(ra).not.toBe(rb)
    // after it answered, a new call asks again
    c.answers['/api/network/plugins/updates'] = { items: [2] }
    expect(await net.getPluginUpdates()).toEqual({ items: [2] })
    expect(c.calls).toHaveLength(2)
  })

  it('drops everything on writes, also answers that arrive after the write', async () => {
    const c = fakeClient()
    c.answers['/api/network'] = { members: [] }
    c.answers['/api/network/blueprints'] = [{ id: 1 }]
    const net = new NetworkApi(c)
    await net.getOverview()
    await net.getBlueprints()
    expect(net.cached('getOverview')).toEqual({ members: [] })
    await net.deleteBlueprint(1)
    expect(net.cached('getOverview')).toBeUndefined()
    expect(net.cached('getBlueprints')).toBeUndefined()

    let answer
    c.answers['/api/network/blueprints'] = new Promise((resolve) => (answer = resolve))
    const before = net.getBlueprints()
    await net.updateBlueprint(1, {})
    // a call after the write does not share the request started before it
    c.answers['/api/network/blueprints'] = [{ id: 2 }]
    expect(await net.getBlueprints()).toEqual([{ id: 2 }])
    answer({ data: [{ id: 1, stale: true }] })
    expect(await before).toEqual([{ id: 1, stale: true }])
    expect(net.cached('getBlueprints')).toEqual([{ id: 2 }])
    expect(c.put).toHaveBeenCalled()
  })

  it('passes errors through and keeps nothing for them', async () => {
    const c = fakeClient()
    c.answers['/api/network/access'] = Promise.reject(Object.assign(new Error('down'), { status: 500 }))
    const net = new NetworkApi(c)
    await expect(net.getAccess()).rejects.toThrow('down')
    expect(net.cached('getAccess')).toBeUndefined()
  })
})
