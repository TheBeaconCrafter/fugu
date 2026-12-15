import { describe, expect, it } from 'vitest'
import {
  apiError, cleanParams, countTargets, defaultParams, elapsed, fieldVisible, findStepType, formatDuration,
  groupStepTypes, isDuration, isRunActive, isTargetEmpty, moveItem, newStep, parseDuration, parseErrorField,
  prettyGoDuration, resolveTargets, serverTypes, statusIcon, statusTone, stepFields, stepSummary,
  targetSummary, toEditorState, toInput, triggerParts, eventKey
} from './automations'

const DUR = { type: 'string', format: 'duration', pattern: '^...$' }
const schema = {
  stepTypes: [
    {
      type: 'command', category: 'console',
      schema: {
        properties: {
          commands: { type: 'array', items: { type: 'string' }, title: 'Commands' },
          interval: { ...DUR, title: 'Interval' },
          vars: { type: 'object', additionalProperties: { type: 'string' } }
        },
        required: ['commands']
      }
    },
    { type: 'wait', category: 'flow', schema: { properties: { duration: { ...DUR } }, required: ['duration'] } },
    { type: 'power', category: 'power', schema: { properties: { action: { type: 'string', enum: ['start', 'stop', 'restart', 'kill'], default: 'restart' } }, required: ['action'] } },
    { type: 'backup', category: 'data', schema: { properties: { name: { type: 'string', default: '{{automation.name}} {{datetime}}' } }, required: [] } },
    {
      type: 'condition', category: 'flow',
      schema: {
        properties: {
          check: { type: 'string', enum: ['online', 'offline', 'players'], default: 'online' },
          onFalse: { type: 'string', enum: ['skipRemaining', 'skipNext', 'fail'], default: 'skipRemaining' },
          operator: { type: 'string', enum: ['eq', 'lt'], default: 'eq' },
          skipCount: { type: 'integer', default: 1, minimum: 1 },
          value: { type: 'integer', default: 0, minimum: 0 },
          whenUnknown: { type: 'string', enum: ['true', 'false'], default: 'false' }
        },
        required: ['check']
      }
    },
    { type: 'runAutomation', category: 'flow', schema: { properties: { automationId: { type: 'integer', minimum: 1 }, target: { type: 'string', enum: ['current', 'own'], default: 'current' } }, required: ['automationId'] } }
  ]
}
const st = type => findStepType(schema, type)

describe('durations', () => {
  it.each([
    ['30s', 30000], ['4m', 240000], ['1h30m', 5400000], ['1.5s', 1500], ['250ms', 250], ['2h0m0s', 7200000],
    ['', NaN], ['5', NaN], ['5 m', NaN], ['-1s', NaN]
  ])('parse %s', (text, ms) => {
    expect(parseDuration(text)).toBe(ms)
    expect(isDuration(text)).toBe(!Number.isNaN(ms))
  })

  it.each([[500, '500ms'], [1000, '1s'], [90000, '1m 30s'], [3600000, '1h'], [3780000, '1h 3m'], [0, '0ms'], [-1, ''], [NaN, '']])('format %s', (ms, out) => {
    expect(formatDuration(ms)).toBe(out)
  })

  it('prettifies go durations', () => {
    expect(prettyGoDuration('1m0s')).toBe('1m')
    expect(prettyGoDuration('2h0m0s')).toBe('2h')
    expect(prettyGoDuration('weird')).toBe('weird')
    expect(prettyGoDuration('')).toBe('')
  })
})

describe('step schema', () => {
  it('groups step types by category in palette order', () => {
    expect(groupStepTypes(schema.stepTypes).map(g => g.category)).toEqual(['power', 'console', 'flow', 'data'])
    expect(groupStepTypes([{ type: 'x', category: 'zzz' }, { type: 'p', category: 'power' }]).map(g => g.category)).toEqual(['power', 'zzz'])
  })

  it('derives field kinds, required first and maps last', () => {
    expect(stepFields(st('command')).map(f => [f.key, f.kind, f.required])).toEqual([
      ['commands', 'list', true], ['interval', 'duration', false], ['vars', 'map', false]
    ])
    expect(stepFields(st('runAutomation')).map(f => f.kind)).toEqual(['automation', 'select'])
    expect(stepFields(st('condition')).find(f => f.key === 'value').kind).toBe('number')
    expect(stepFields(undefined)).toEqual([])
  })

  it('builds default params', () => {
    expect(defaultParams(st('command'))).toEqual({ commands: [''] })
    expect(defaultParams(st('wait'))).toEqual({ duration: '' })
    expect(defaultParams(st('power'))).toEqual({ action: 'restart' })
    expect(defaultParams(st('backup'))).toEqual({})
    expect(defaultParams(st('runAutomation'))).toEqual({ automationId: 1, target: 'current' })
    expect(defaultParams(st('condition'))).toMatchObject({ check: 'online', onFalse: 'skipRemaining', skipCount: 1, value: 0 })
  })

  it('newStep has a key and is open', () => {
    const s = newStep(st('wait'))
    expect(s.type).toBe('wait')
    expect(s._key).toMatch(/^s/)
    expect(s._open).toBe(true)
    expect(newStep(st('wait'))._key).not.toBe(s._key)
  })

  it.each([
    ['condition', 'operator', { check: 'online' }, false],
    ['condition', 'operator', { check: 'players' }, true],
    ['condition', 'value', { check: 'players' }, true],
    ['condition', 'skipCount', { onFalse: 'skipNext' }, true],
    ['condition', 'skipCount', { onFalse: 'fail' }, false],
    ['wait', 'duration', {}, true]
  ])('fieldVisible %s.%s', (type, key, params, visible) => {
    expect(fieldVisible(type, key, params)).toBe(visible)
  })

  it('cleans params for strict validation', () => {
    expect(cleanParams(st('command'), { commands: ['say hi', ' ', ''], interval: '', vars: {} })).toEqual({ commands: ['say hi'] })
    expect(cleanParams(st('command'), { commands: ['a'], interval: '2s', vars: { ' x ': 1, '': 'y' } })).toEqual({ commands: ['a'], interval: '2s', vars: { x: '1' } })
    expect(cleanParams(st('condition'), { check: 'online', operator: 'eq', value: 0, onFalse: 'skipRemaining', skipCount: 1 })).toEqual({ check: 'online', onFalse: 'skipRemaining' })
    expect(cleanParams(st('condition'), { check: 'players', operator: 'lt', value: '3', onFalse: 'skipNext', skipCount: '2' }))
      .toEqual({ check: 'players', operator: 'lt', value: 3, onFalse: 'skipNext', skipCount: 2 })
    expect(cleanParams(st('runAutomation'), { automationId: '7', target: 'own', bogus: 1 })).toEqual({ automationId: 7, target: 'own' })
    expect(cleanParams(st('backup'), { name: '  ' })).toEqual({})
  })
})

describe('editor state', () => {
  const automation = {
    id: 3, name: 'Nightly', description: 'd', enabled: false,
    triggers: [{ type: 'cron', cron: '0 4 * * *', timezone: 'Europe/Berlin' }, { type: 'event', event: 'panel.startup' }],
    targets: { servers: ['a1'], types: ['minecraft-java'] },
    steps: [{ id: 'x', type: 'power', name: 'Stop', params: { action: 'stop' } }, { type: 'wait', timeout: '1m', onError: 'continue', params: { duration: '30s' } }],
    options: { targetMode: 'parallel', maxParallel: 2 },
    variables: { minutes: '5' }
  }

  it('round trips an automation', () => {
    const state = toEditorState(automation)
    expect(state.steps[0]._key).toBe('x')
    expect(state.targets).toEqual({ all: false, servers: ['a1'], nodes: [], types: ['minecraft-java'] })
    const input = toInput(state, schema)
    expect(input).toEqual({
      name: 'Nightly', description: 'd', enabled: false,
      triggers: [{ type: 'cron', cron: '0 4 * * *', timezone: 'Europe/Berlin' }, { type: 'event', event: 'panel.startup' }],
      targets: { servers: ['a1'], types: ['minecraft-java'] },
      steps: [{ id: 'x', type: 'power', name: 'Stop', params: { action: 'stop' } }, { type: 'wait', timeout: '1m', onError: 'continue', params: { duration: '30s' } }],
      options: { targetMode: 'parallel', maxParallel: 2 },
      variables: { minutes: '5' }
    })
  })

  it('defaults for an empty automation and drops noise', () => {
    const state = toEditorState(undefined)
    expect(state.enabled).toBe(true)
    expect(state.options.targetMode).toBe('sequential')
    state.name = '  A  '
    state.options.maxParallel = 4 // ignored for sequential
    state.targets.nodes = ['0']
    state.variables = { '': 'x', y: 2 }
    state.steps = [{ type: 'wait', name: ' ', onError: 'abort', timeout: '', params: { duration: '5s' } }]
    expect(toInput(state, schema)).toEqual({
      name: 'A', description: '', enabled: true, triggers: [], targets: { nodes: [0] },
      steps: [{ type: 'wait', params: { duration: '5s' } }], options: { targetMode: 'sequential' }, variables: { y: '2' }
    })
  })

  it('does not share params with the source', () => {
    const state = toEditorState(automation)
    state.steps[0].params.action = 'kill'
    expect(automation.steps[0].params.action).toBe('stop')
  })
})

describe('moveItem', () => {
  it.each([
    [[1, 2, 3], 0, 2, [2, 3, 1]],
    [[1, 2, 3], 2, 0, [3, 1, 2]],
    [[1, 2, 3], 1, 9, [1, 3, 2]],
    [[1, 2, 3], 5, 0, [1, 2, 3]]
  ])('%j %i->%i', (arr, from, to, out) => {
    expect(moveItem(arr, from, to)).toEqual(out)
    expect(arr).toEqual([1, 2, 3])
  })
})

describe('errors', () => {
  it.each([
    ['steps[2].params.duration', { section: 'steps', index: 2, param: 'duration' }],
    ['steps[0].params.commands[1]', { section: 'steps', index: 0, param: 'commands' }],
    ['steps[1].timeout', { section: 'steps', index: 1, field: 'timeout' }],
    ['triggers[0].cron', { section: 'triggers', index: 0, field: 'cron' }],
    ['name', { section: 'name' }],
    ['targets.servers', { section: 'targets', field: 'servers' }],
    ['', null]
  ])('%s', (field, out) => {
    expect(parseErrorField(field)).toEqual(out)
  })

  it('reads the api client error shape', () => {
    const thrown = { status: 400, code: 'ErrAutomationInvalid', msg: 'x', response: { error: { code: 'ErrAutomationInvalid', metadata: { field: 'name', reason: 'required' } } } }
    expect(apiError(thrown)).toMatchObject({ status: 400, code: 'ErrAutomationInvalid', field: 'name', reason: 'required' })
    expect(apiError({ response: { status: 403, data: { error: { code: 'ErrAutomationTargetPermission', metadata: { server: 'a1', scope: 'server.start' } } } } }))
      .toMatchObject({ status: 403, server: 'a1', scope: 'server.start' })
    expect(apiError(undefined)).toMatchObject({ code: '', field: '' })
  })
})

describe('targets', () => {
  const servers = [
    { id: 'a', type: 'minecraft-java', node: { id: 0 } },
    { id: 'b', type: 'terraria', node: { id: 1 } },
    { id: 'c', type: 'minecraft-java', node: { id: 1 } },
    { id: 'd', type: 'valheim', node: { id: 2 } }
  ]
  it.each([
    [{ all: true }, ['a', 'b', 'c', 'd']],
    [{ servers: ['d'] }, ['d']],
    [{ nodes: [1] }, ['b', 'c']],
    [{ types: ['minecraft-java'] }, ['a', 'c']],
    [{ servers: ['a'], nodes: [2] }, ['a', 'd']],
    [{}, []],
    [undefined, []]
  ])('resolve %j', (targets, ids) => {
    expect(resolveTargets(targets, servers).map(s => s.id)).toEqual(ids)
  })

  it('summarises and detects empty selections', () => {
    expect(targetSummary({ all: true })).toEqual([{ key: 'all' }])
    expect(targetSummary({ servers: ['a', 'b'], nodes: [1], types: ['x'] })).toEqual([{ key: 'servers', n: 2 }, { key: 'nodes', n: 1 }, { key: 'type', value: 'x' }])
    expect(targetSummary({ types: ['x', 'y'] })).toEqual([{ key: 'types', n: 2 }])
    expect(targetSummary({})).toEqual([{ key: 'none' }])
    expect(isTargetEmpty({ servers: [] })).toBe(true)
    expect(isTargetEmpty({ nodes: [0] })).toBe(false)
    expect(serverTypes(servers)).toEqual(['minecraft-java', 'terraria', 'valheim'])
  })
})

describe('run status', () => {
  it.each([
    ['queued', true, ''], ['running', true, 'accent'], ['succeeded', false, 'success'], ['failed', false, 'error'],
    ['cancelled', false, 'warning'], ['interrupted', false, 'warning'], ['skipped', false, '']
  ])('%s', (status, active, tone) => {
    expect(isRunActive(status)).toBe(active)
    expect(statusTone(status)).toBe(tone)
    expect(statusIcon(status)).toBeTruthy()
  })

  it('continued-on-error steps read as warnings', () => {
    expect(statusTone('failed', true)).toBe('warning')
    expect(statusIcon('failed', true)).toBe('alert-outline')
  })

  it('elapsed', () => {
    expect(elapsed('2026-01-01T00:00:00Z', '2026-01-01T00:01:30Z')).toBe(90000)
    expect(elapsed('2026-01-01T00:00:00Z', null, Date.parse('2026-01-01T00:00:10Z'))).toBe(10000)
    expect(elapsed(null)).toBeNaN()
  })

  it('counts targets', () => {
    expect(countTargets({ targets: [{ status: 'succeeded' }, { status: 'failed' }, { status: 'succeeded' }] })).toEqual({ succeeded: 2, failed: 1 })
    expect(countTargets(null)).toEqual({})
  })
})

describe('stepSummary', () => {
  it.each([
    [{ type: 'command', params: { commands: ['save-all', 'stop'] } }, 'save-all · stop'],
    [{ type: 'broadcast', params: { message: 'Hi' } }, 'Hi'],
    [{ type: 'wait', params: { duration: '4m' } }, '4m'],
    [{ type: 'waitUntil', params: { state: 'offline', timeout: '5m' } }, 'offline · 5m'],
    [{ type: 'power', params: { action: 'stop' } }, 'stop'],
    [{ type: 'condition', params: { check: 'online' } }, 'online'],
    [{ type: 'condition', params: { check: 'players', operator: 'lte', value: 2 } }, 'players ≤ 2'],
    [{ type: 'runAutomation', params: { automationId: 4 } }, 'Other'],
    [{ type: 'runAutomation', params: { automationId: 9 } }, '#9'],
    [{ type: 'unknown' }, '']
  ])('%j', (step, out) => {
    expect(stepSummary(step, [{ id: 4, name: 'Other' }])).toBe(out)
  })
})

describe('triggers', () => {
  it.each([
    ['manual', { key: 'manual' }],
    ['cron', { key: 'cron' }],
    ['automation', { key: 'automation' }],
    ['event:server.started', { key: 'event', event: 'server.started' }],
    ['weird', { key: 'other', value: 'weird' }],
    [undefined, { key: 'other', value: '' }]
  ])('%s', (trigger, out) => {
    expect(triggerParts(trigger)).toEqual(out)
  })

  it('event keys', () => {
    expect(eventKey('server.started')).toBe('server_started')
    expect(eventKey(undefined)).toBe('')
  })
})
