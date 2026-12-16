import { describe, expect, it, vi } from 'vitest'
import { readFileSync, readdirSync } from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import { useLiveQueries } from './liveQueries'

const dir = path.dirname(fileURLToPath(import.meta.url))

function fakeBl(queries = [{ name: 'players' }, { name: 'proxies' }]) {
  const fetch = vi.fn(async p => {
    if (p === '/live') return queries
    return { command: 'glist', output: ['3 players'] }
  })
  const runAction = vi.fn()
  return { fetch, runAction }
}

describe('useLiveQueries', () => {
  it('lists the queries without running any', async () => {
    const bl = fakeBl()
    const live = useLiveQueries(bl)
    await live.load()
    expect(bl.fetch).toHaveBeenCalledTimes(1)
    expect(bl.fetch).toHaveBeenCalledWith('/live')
    expect(bl.runAction).not.toHaveBeenCalled()
    expect(live.live.value).toBeNull()
    expect(live.query.value).toBe('players')
  })

  it('runs a query only when asked', async () => {
    const bl = fakeBl()
    const live = useLiveQueries(bl)
    await live.load()
    await live.run('proxies')
    expect(bl.fetch).toHaveBeenLastCalledWith('/live/proxies', { waitMs: 1000 }, { proxy: true })
    expect(live.live.value.output).toEqual(['3 players'])
    expect(live.query.value).toBe('proxies')
  })

  it('picks the first query when there is no players query', async () => {
    const live = useLiveQueries(fakeBl([{ name: 'version' }]))
    await live.load()
    expect(live.query.value).toBe('version')
  })

  it('keeps errors for the view', async () => {
    const bl = { fetch: vi.fn(async () => { throw { status: 502 } }) }
    const live = useLiveQueries(bl)
    await live.run('players')
    expect(live.liveError.value).toEqual({ status: 502 })
    expect(live.liveRunning.value).toBe(false)
  })
})

// The BeaconLabs views must not send console commands to the proxy when they open:
// no live query and no action in any onMounted hook (reading the database is fine).
describe('BeaconLabs views on mount', () => {
  const consoleCalls = /runLive\(|\.run\(|runAction\(|\/live\/|\/actions/

  function mountedBodies(src) {
    const bodies = []
    let i = src.indexOf('onMounted(')
    while (i !== -1) {
      let depth = 0
      let j = i + 'onMounted'.length
      for (; j < src.length; j++) {
        if (src[j] === '(') depth++
        else if (src[j] === ')' && --depth === 0) break
      }
      let body = src.slice(i, j + 1)
      // a named hook (onMounted(load)): check that function too
      const named = /^onMounted\((\w+)\)$/.exec(body)
      if (named) {
        const fn = new RegExp('(?:async\\s+)?function\\s+' + named[1] + '\\s*\\([^)]*\\)\\s*\\{').exec(src)
        if (fn) body = src.slice(fn.index, src.indexOf('\n}\n', fn.index))
      }
      bodies.push(body)
      i = src.indexOf('onMounted(', j)
    }
    return bodies
  }

  const files = readdirSync(dir).filter(f => f.endsWith('.vue')).concat(['../../views/BeaconLabs.vue'])
  it.each(files)('%s sends no console command on mount', file => {
    const src = readFileSync(path.join(dir, file), 'utf8')
    for (const body of mountedBodies(src)) {
      expect(body).not.toMatch(consoleCalls)
    }
  })

  it('the overview lists live queries on mount but does not run them', () => {
    const src = readFileSync(path.join(dir, 'BlOverview.vue'), 'utf8')
    const [body] = mountedBodies(src)
    expect(body).toContain('loadQueries()')
    expect(body).not.toMatch(consoleCalls)
  })
})
