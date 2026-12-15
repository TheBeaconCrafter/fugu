import { describe, expect, it } from 'vitest'
import { pickerCandidates, transferReady, transferSummary, transferTo } from './userTransfer'

describe('transferSummary', () => {
  const users = [{ id: 1, username: 'alice' }, { id: 2, username: 'bob' }, { id: 3, username: 'carol' }]

  it('flattens and sorts the servers of every user', () => {
    const s = transferSummary(users, {
      1: { servers: [{ serverId: 'b1', serverName: 'Survival', nodeName: 'node-1' }] },
      2: { servers: [{ serverId: 'a1', serverName: 'Creative' }, { serverId: 'b1', serverName: 'Survival' }] },
      3: { servers: [], allServers: true, admin: true }
    })
    expect(s.servers.map(x => x.serverName + '/' + x.username)).toEqual(['Creative/bob', 'Survival/alice', 'Survival/bob'])
    expect(s.distinct).toBe(2)
    expect(s.allServers).toEqual(['carol'])
    expect(s.missing).toBe(0)
    expect(s.servers[1]).toMatchObject({ key: '1:b1', userId: 1, nodeName: 'node-1' })
  })

  it('counts users whose access could not be loaded', () => {
    const s = transferSummary(users, { 1: { servers: [] }, 2: null })
    expect(s.missing).toBe(2)
    expect(s.servers).toEqual([])
  })

  it('falls back to the server id as name', () => {
    expect(transferSummary([users[0]], { 1: { servers: [{ serverId: 'x9' }] } }).servers[0].serverName).toBe('x9')
  })
})

describe('transferTo and transferReady', () => {
  it.each([
    [{ mode: 'transfer', target: { id: 7 } }, 7, true],
    [{ mode: 'transfer', target: null }, undefined, false],
    [{ mode: 'drop', target: { id: 7 } }, undefined, true],
    [null, undefined, true]
  ])('%j', (choice, id, ready) => {
    expect(transferTo(choice)).toBe(id)
    expect(transferReady(choice)).toBe(ready)
  })
})

describe('pickerCandidates', () => {
  it('drops the users being deleted', () => {
    expect(pickerCandidates([{ id: 1 }, { id: 2 }, { id: 3 }, null], [2]).map(u => u.id)).toEqual([1, 3])
  })
})
