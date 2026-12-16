import { describe, expect, it } from 'vitest'
import {
  catalogId,
  cleanInput,
  editableInput,
  initialValues,
  inputDefault,
  inputError,
  inputProblem,
  inputsRequest,
  parseOptions,
  variablesFrom,
  variablesRequest,
  variablesValid,
  versionSource
} from './networkBlueprintInputs'

const inputs = [
  { name: 'paperVersion', type: 'version', default: 'latest', versionOf: 'software' },
  { name: 'coreVersion', type: 'version', versionOf: 'plugin:github:TheBeaconCrafter/BeaconLabsCore' },
  { name: 'difficulty', type: 'select', options: ['peaceful', 'easy', 'normal', 'hard'], default: 'easy' },
  { name: 'gamemode', type: 'select', options: ['survival', 'creative'] },
  { name: 'pvp', type: 'bool', default: true },
  { name: 'viewDistance', type: 'number', default: 10, min: 2, max: 32 },
  { name: 'motd', type: 'string', required: true, description: 'Shown in the server list' }
]

describe('values', () => {
  it('uses the backend defaults', () => {
    expect(initialValues(inputs)).toEqual({
      paperVersion: 'latest',
      coreVersion: 'latest',
      difficulty: 'easy',
      gamemode: 'survival',
      pvp: true,
      viewDistance: 10,
      motd: ''
    })
    expect(inputDefault({ type: 'bool', default: 'false' })).toBe(false)
    expect(inputDefault({ type: 'number' })).toBe(0)
  })
  it('prefills from a member spun up before, ignoring inputs that are gone', () => {
    const v = initialValues(inputs, { difficulty: 'hard', pvp: 'false', viewDistance: '12', removed: 1 })
    expect(v.difficulty).toBe('hard')
    expect(v.pvp).toBe(false)
    expect(v.viewDistance).toBe(12)
    expect(v).not.toHaveProperty('removed')
  })
  it.each([
    [inputs[0], '1.21.4', ''],
    [inputs[0], '', ''],
    [inputs[0], '1..2', 'version'],
    [inputs[0], '-x', 'version'],
    [inputs[2], 'brutal', 'option'],
    [inputs[5], 1, 'min'],
    [inputs[5], 33, 'max'],
    [inputs[5], '', 'number'],
    [inputs[6], '', 'required'],
    [inputs[6], 'Hi', '']
  ])('checks %o = %o', (input, value, want) => expect(inputError(input, value)).toBe(want))
  it('sends only what differs from the defaults, plus required inputs', () => {
    const v = { ...initialValues(inputs), difficulty: 'hard', pvp: false, motd: 'Hello' }
    expect(inputsRequest(inputs, v)).toEqual({ difficulty: 'hard', pvp: false, motd: 'Hello' })
    expect(inputsRequest(inputs.slice(0, 3), initialValues(inputs.slice(0, 3)))).toBeUndefined()
  })
})

describe('variables', () => {
  it('turns rows into an object and back', () => {
    expect(variablesRequest([{ name: ' greeting ', value: 'Hi' }, { name: '', value: 'x' }])).toEqual({ greeting: 'Hi' })
    expect(variablesRequest([])).toBeUndefined()
    expect(variablesFrom({ a: '1' })).toEqual([{ name: 'a', value: '1' }])
  })
  it('refuses bad names, duplicates and secret references', () => {
    expect(variablesValid([{ name: 'ok_1', value: '' }, { name: '', value: '' }])).toBe(true)
    expect(variablesValid([{ name: '9x', value: '' }])).toBe(false)
    expect(variablesValid([{ name: 'a', value: '' }, { name: 'a', value: '' }])).toBe(false)
    expect(variablesValid([{ name: 'a', value: '${fugu-secret:x}' }])).toBe(false)
  })
})

it('finds where a version picker loads from', () => {
  expect(versionSource(inputs[0], 'paper')).toEqual({ kind: 'software', type: 'paper' })
  expect(versionSource(inputs[1], 'paper')).toEqual({ kind: 'plugin', source: 'github', id: 'TheBeaconCrafter/BeaconLabsCore' })
  expect(versionSource({ type: 'version' }, 'paper')).toBeNull()
  expect(versionSource({ type: 'version', versionOf: 'plugin:modrinth' }, 'paper')).toBeNull()
  expect(catalogId('github', 'TheBeaconCrafter/BeaconLabsCore')).toBe('TheBeaconCrafter:BeaconLabsCore')
  expect(catalogId('modrinth', 'luckperms')).toBe('luckperms')
})

describe('input editor', () => {
  it('keeps only the fields of the type', () => {
    const draft = { ...editableInput({ name: 'x', type: 'number', default: 5, min: 1, max: 10 }), options: ['a'], versionOf: 'software' }
    expect(cleanInput(draft)).toEqual({ name: 'x', type: 'number', default: 5, min: 1, max: 10 })
    expect(cleanInput({ ...editableInput({ name: 's', type: 'select' }), options: [' a ', '', 'b'], label: ' Mode ' })).toEqual({
      name: 's',
      type: 'select',
      label: 'Mode',
      options: ['a', 'b']
    })
    expect(cleanInput(editableInput({ name: 'b', type: 'bool', default: 'true', required: true }))).toEqual({ name: 'b', type: 'bool', default: true, required: true })
    expect(cleanInput(editableInput({ name: 'v', type: 'version', versionOf: 'software' }))).toEqual({ name: 'v', type: 'version', versionOf: 'software' })
  })
  it.each([
    [{ name: '1x', type: 'string' }, [], 'name'],
    [{ name: 'a', type: 'string' }, [{ name: 'a' }], 'unique'],
    [{ name: 's', type: 'select', options: [] }, [], 'options'],
    [{ name: 'n', type: 'number', min: 5, max: 1 }, [], 'range'],
    [{ name: 'n', type: 'number', min: 1, max: 5, default: 9 }, [], 'default'],
    [{ name: 's', type: 'select', options: ['a'], default: 'b' }, [], 'default'],
    [{ name: 'ok', type: 'select', options: ['a'], default: 'a' }, [], '']
  ])('flags %o', (input, others, want) => expect(inputProblem(input, others)).toBe(want))
  it('parses options from lines or commas', () => {
    expect(parseOptions('easy, normal\nhard\n\n')).toEqual(['easy', 'normal', 'hard'])
  })
})
