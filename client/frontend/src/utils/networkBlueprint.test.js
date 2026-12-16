import { describe, expect, it } from 'vitest'
import { blueprintSummary, configPatches, removePatch } from './networkBlueprint'

const spec = () => ({
  config: [
    { path: 'server.properties', patches: [{ op: 'set', path: 'motd', value: 'hi' }, { op: 'set', path: 'max-players', value: 20 }] },
    { path: 'config.yml', content: 'a: 1', patches: [{ op: 'set', path: 'a', value: '2' }] },
    { path: 'raw.txt', content: 'x' }
  ]
})

describe('blueprintSummary', () => {
  it('summarises the spec', () => {
    expect(blueprintSummary({ spec: { software: { type: 'paper', version: 'latest' }, plugins: [{}, {}], autoUpdate: { enabled: true } } })).toEqual({
      software: 'paper',
      version: 'latest',
      plugins: 2,
      files: 0,
      autoUpdate: true,
      temporary: false
    })
    expect(blueprintSummary().software).toBe('')
  })
})

describe('configPatches', () => {
  it('flattens patches and stringifies values', () => {
    const files = configPatches(spec())
    expect(files[0].patches[1]).toEqual({ index: 1, op: 'set', key: 'max-players', value: '20' })
    expect(files[2]).toEqual({ path: 'raw.txt', patches: [], other: true })
    expect(configPatches(null)).toEqual([])
  })
})

describe('removePatch', () => {
  it('removes a patch and an empty file entry', () => {
    const s = spec()
    expect(removePatch(s, 'server.properties', 0)).toBe(true)
    expect(s.config[0].patches).toHaveLength(1)
    removePatch(s, 'server.properties', 0)
    expect(s.config.map((f) => f.path)).toEqual(['config.yml', 'raw.txt'])
  })
  it('keeps a file entry that has content', () => {
    const s = spec()
    removePatch(s, 'config.yml', 0)
    expect(s.config[1]).toEqual({ path: 'config.yml', content: 'a: 1', patches: [] })
    expect(removePatch(s, 'raw.txt', 0)).toBe(false)
    expect(removePatch(s, 'missing', 0)).toBe(false)
  })
})
