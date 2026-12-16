import { describe, it, expect, vi } from 'vitest'
import { searchPanel, nextResult, cachedSource, SOURCE_TTL } from './panelSearch'

describe('panel search', () => {
  it('normalizes queries and skips inaccessible sources', async () => {
    const api = { auth: { hasScope: () => false }, server: { list: vi.fn().mockResolvedValue({ servers: [1] }) } }
    expect(await searchPanel(api, ' Foo ')).toEqual({ servers: [1], users: [], nodes: [], templates: [] })
    expect(api.server.list).toHaveBeenCalledWith(1, 5, 'foo')
  })

  it('deduplicates users, includes nicknames and preserves the template catalog', async () => {
    const templates = [{ name: 'mc', display: 'Minecraft' }, { name: 'rust', display: 'Rust' }]
    const repo = { templates }
    const api = {
      auth: { hasScope: () => true },
      server: { list: async () => ({ servers: [] }) },
      user: { search: async () => [{ id: 1 }], searchEmail: async () => [{ id: 1 }, { id: 2 }] },
      node: { list: async () => [{ nickname: 'Mine' }, { name: 'host' }] },
      template: { listAllTemplates: async () => [repo] }
    }
    const result = await searchPanel(api, 'mine')
    expect(result.users).toEqual([{ id: 1 }, { id: 2 }])
    expect(result.nodes).toEqual([{ nickname: 'Mine' }])
    expect(result.templates[0].templates).toEqual([templates[0]])
    expect(repo.templates).toHaveLength(2)
  })

  it('skips template repos that failed or are empty and templates without a display name', async () => {
    const api = {
      auth: { hasScope: scope => scope === 'templates.view' },
      server: { list: async () => ({ servers: [] }) },
      template: { listAllTemplates: async () => [
        { id: 0, templates: undefined, error: { msg: 'unknown value' } },
        { id: 1, templates: null },
        { id: 2, templates: [{ name: 'unturned' }, { name: 'paper', display: 'Paper' }] }
      ] }
    }
    const result = await searchPanel(api, 'turn')
    expect(result.templates).toEqual([{ id: 2, templates: [{ name: 'unturned' }] }])
  })

  it('wraps at both ends and stays put with no results', () => {
    expect(nextResult(0, -1, 3)).toBe(2)
    expect(nextResult(2, 1, 3)).toBe(0)
    expect(nextResult(0, -1, 0)).toBe(0)
  })

  it('fetches nodes and templates once for the queries of one search', async () => {
    const api = {
      auth: { hasScope: () => true },
      server: { list: vi.fn(async () => ({ servers: [] })) },
      user: { search: async () => [], searchEmail: async () => [] },
      node: { list: vi.fn(async () => [{ name: 'alpha' }, { name: 'beta' }]) },
      template: { listAllTemplates: vi.fn(async () => [{ id: 1, templates: [{ name: 'paper', display: 'Paper' }] }]) }
    }
    expect((await searchPanel(api, 'al')).nodes).toEqual([{ name: 'alpha' }])
    expect((await searchPanel(api, 'be')).nodes).toEqual([{ name: 'beta' }])
    expect((await searchPanel(api, 'pap')).templates[0].templates).toEqual([{ name: 'paper', display: 'Paper' }])
    expect(api.node.list).toHaveBeenCalledTimes(1)
    expect(api.template.listAllTemplates).toHaveBeenCalledTimes(1)
    // servers are searched by the api for every query
    expect(api.server.list).toHaveBeenCalledTimes(3)
  })

  it('reloads cached sources after the ttl and after a failure', async () => {
    const api = {}
    const load = vi.fn(async () => 1)
    await cachedSource(api, 'x', load, 0)
    await cachedSource(api, 'x', load, SOURCE_TTL - 1)
    expect(load).toHaveBeenCalledTimes(1)
    await cachedSource(api, 'x', load, SOURCE_TTL)
    expect(load).toHaveBeenCalledTimes(2)

    const failing = vi.fn().mockRejectedValueOnce(new Error('down')).mockResolvedValue(2)
    await expect(cachedSource(api, 'y', failing, 0)).rejects.toThrow('down')
    expect(await cachedSource(api, 'y', failing, 1)).toBe(2)
    expect(failing).toHaveBeenCalledTimes(2)
  })
})
