import { describe, expect, it } from 'vitest'
import { checkImportText, exportFileName, importErrorText, MAX_IMPORT_BYTES, summarizeImport } from './automationTransfer'
import { AutomationApi } from '../../../api/src/automations.js'

const day = new Date('2026-12-16T10:00:00Z')

describe('exportFileName', () => {
  it.each([
    [[], 'fugu-automations-2026-12-16.yaml'],
    [[{ name: 'A' }, { name: 'B' }], 'fugu-automations-2026-12-16.yaml'],
    [[{ name: 'Nightly Restart (EU)' }], 'automation-nightly-restart-eu-2026-12-16.yaml'],
    [[{ name: '!!!' }], 'fugu-automations-2026-12-16.yaml'],
    [null, 'fugu-automations-2026-12-16.yaml']
  ])('%j', (list, name) => {
    expect(exportFileName(list, day)).toBe(name)
  })

  it('keeps long names short', () => {
    expect(exportFileName([{ name: 'x'.repeat(200) }], day).length).toBeLessThan(90)
  })
})

describe('summarizeImport', () => {
  it('counts actions and collects notes', () => {
    const s = summarizeImport({
      items: [
        { name: 'a', action: 'create' },
        { name: 'b', action: 'update', notes: ['server x was not found, used "Lobby" by name'] },
        { name: 'c', action: 'unchanged' },
        { name: 'd', action: 'unchanged' },
        { name: 'e', action: 'weird' }
      ]
    })
    expect(s).toMatchObject({ create: 1, update: 1, unchanged: 2, total: 5, changes: 2 })
    expect(s.notes).toEqual(['b: server x was not found, used "Lobby" by name'])
  })

  it('handles an empty result', () => {
    expect(summarizeImport(null)).toMatchObject({ total: 0, changes: 0, notes: [] })
  })
})

describe('checkImportText', () => {
  const ok = 'apiVersion: fugu.automations/v1\nkind: AutomationList\nitems: []\n'
  it.each([
    ['', 'automations.ImportEmpty'],
    ['   \n', 'automations.ImportEmpty'],
    ['apiVersion: fugu.network/v1\nkind: Network\n', 'automations.ImportNotAutomations'],
    [ok, null],
    ['# comment\nkind:   AutomationList  \n', null]
  ])('%j', (text, key) => {
    expect(checkImportText(text)).toBe(key)
  })

  it('refuses files over the server limit', () => {
    expect(checkImportText(ok + '#'.repeat(MAX_IMPORT_BYTES))).toBe('automations.ImportTooLarge')
  })
})

describe('importErrorText', () => {
  it('uses the field the server named (raw axios error)', () => {
    const err = { response: { status: 400, data: { error: { code: 'ErrAutomationInvalid', msg: '${field}: ${reason}', metadata: { field: 'items[1].triggers[0].cron', reason: 'expected exactly 5 fields' } } } } }
    expect(importErrorText(err)).toBe('items[1].triggers[0].cron: expected exactly 5 fields')
  })

  it('reads the api client error shape', () => {
    expect(importErrorText({ response: { error: { msg: 'missing server.start on server abc' } }, msg: 'x' })).toBe('missing server.start on server abc')
  })

  it('falls back to the message', () => {
    expect(importErrorText(new Error('Network Error'))).toBe('Network Error')
    expect(importErrorText(null)).toBe('')
  })
})

describe('AutomationApi export and import', () => {
  function fakeClient(reply) {
    const calls = []
    return {
      calls,
      get: async (url, params, headers, options) => {
        calls.push({ method: 'get', url, params, options })
        return { data: reply }
      },
      post: async (url, data, params, headers, options) => {
        calls.push({ method: 'post', url, data, options })
        if (options && options.onError) {
          const err = { response: { status: 400 } }
          expect(() => options.onError(err)).toThrow()
          expect(options.onError({ response: { status: 500 } })).toBeUndefined()
        }
        return { data: reply }
      }
    }
  }

  it('exports all or some automations as text', async () => {
    const client = fakeClient('kind: AutomationList\n')
    const api = new AutomationApi(client)
    expect(await api.exportYaml()).toBe('kind: AutomationList\n')
    await api.exportYaml([3, 5])
    expect(client.calls[0]).toMatchObject({ url: '/api/automations/export', params: {} })
    expect(client.calls[1].params).toEqual({ ids: '3,5' })
    expect(client.calls[1].options.responseType).toBe('text')
    expect(client.calls[1].options.transformResponse[0]('{"a":1}')).toBe('{"a":1}')
  })

  it('imports with a dry run flag and keeps 400 errors for the caller', async () => {
    const client = fakeClient({ dryRun: true, items: [] })
    const api = new AutomationApi(client)
    expect(await api.importYaml('yaml', true)).toEqual({ dryRun: true, items: [] })
    expect(client.calls[0]).toMatchObject({ method: 'post', url: '/api/automations/import', data: { yaml: 'yaml', dryRun: true } })
    await api.importYaml('yaml')
    expect(client.calls[1].data.dryRun).toBe(false)
  })
})
