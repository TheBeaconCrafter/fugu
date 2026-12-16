import { expect, it } from 'vitest'
import { canSpinAgain, nextName, prefillFrom, spinAgainRoute } from './networkCreate'

const member = {
  serverId: 'a1',
  name: 'Bedwars 1',
  proxyName: 'bedwars01',
  nodeId: 2,
  groups: ['minigames'],
  blueprintId: 3,
  createdByNetwork: true,
  spinUp: { inputs: { difficulty: 'hard', pvp: false }, variables: { greeting: 'Hi' } }
}

it('offers "create another" for blueprint members to users who may spin up', () => {
  expect(canSpinAgain(member)).toBe(true)
  expect(canSpinAgain({ ...member, blueprintId: undefined })).toBe(false)
  expect(canSpinAgain(member, (s) => s !== 'server.create')).toBe(false)
  expect(spinAgainRoute(member)).toEqual({ path: '/network/spinup', query: { like: 'a1' } })
})

it('prefills the blueprint, node, groups, inputs and variables', () => {
  expect(prefillFrom(member)).toEqual({
    blueprintId: 3,
    nodeId: 2,
    groups: ['minigames'],
    inputs: { difficulty: 'hard', pvp: false },
    variables: [{ name: 'greeting', value: 'Hi' }],
    name: 'bedwars02'
  })
  expect(prefillFrom({ ...member, spinUp: undefined }).inputs).toEqual({})
  expect(prefillFrom({ serverId: 'x' })).toBeNull()
})

it.each([
  ['bedwars01', 'bedwars02'],
  ['lobby', 'lobby-2'],
  ['mg-9', 'mg-10'],
  ['Event Server', 'event-server-2'],
  ['', '']
])('next name after %s', (name, want) => expect(nextName(name)).toBe(want))
