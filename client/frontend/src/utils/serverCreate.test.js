import { describe, expect, it } from 'vitest'
import {
  CREATE_STEPS,
  buildCreateRequest,
  filterRepos,
  getDockerLimits,
  incompatibility,
  missingRequired,
  nodeEnvironments,
  runsSomewhere,
  setDockerLimits,
  sharedEnvironments,
  templateEnvironment,
  splitVariables,
  stepState,
  subsetVariables,
  summarizePorts,
  templateEnvironments,
  validServerName,
  variableStep
} from './serverCreate'

const linuxDocker = { os: 'linux', arch: 'amd64', environments: ['host', 'docker', 'tty'], features: ['docker'] }
const linuxNoDocker = { os: 'linux', arch: 'arm64', environments: ['host', 'docker', 'standard'], features: [] }
const windows = { os: 'windows', arch: 'amd64', environments: ['host'], features: [] }

describe('stepState', () => {
  it('marks steps before, at and after the current one', () => {
    expect(CREATE_STEPS.map(s => stepState(CREATE_STEPS, 'resources', s)))
      .toEqual(['done', 'done', 'current', 'next', 'next', 'next'])
  })
})

describe('nodeEnvironments', () => {
  it.each([
    [linuxDocker, ['docker', 'host']],
    [linuxNoDocker, ['host']],
    [windows, ['host']],
    [null, []],
    [{}, []]
  ])('%j', (features, expected) => {
    expect(nodeEnvironments(features)).toEqual(expected)
  })
})

describe('template environments', () => {
  it('falls back to the default environment', () => {
    expect(templateEnvironments({ environment: { type: 'host' } })).toEqual([{ type: 'host' }])
    expect(templateEnvironments({ supportedEnvironments: [], environment: { type: 'docker' } })).toEqual([{ type: 'docker' }])
    expect(templateEnvironments({})).toEqual([])
    expect(templateEnvironments(null)).toEqual([])
  })

  it('intersects with the node', () => {
    const tpl = { supportedEnvironments: [{ type: 'docker' }, { type: 'host' }] }
    expect(sharedEnvironments(tpl, linuxDocker)).toEqual(['docker', 'host'])
    expect(sharedEnvironments({ supportedEnvironments: [{ type: 'docker' }] }, linuxNoDocker)).toEqual([])
  })

  it('treats standard and tty as host', () => {
    const tpl = { supportedEnvironments: [{ type: 'standard' }] }
    expect(sharedEnvironments(tpl, linuxNoDocker)).toEqual(['host'])
    expect(templateEnvironment(tpl, 'host')).toEqual({ type: 'standard' })
    expect(templateEnvironment({ environment: { type: 'tty' } }, 'host')).toEqual({ type: 'tty' })
    expect(templateEnvironment(tpl, 'docker')).toBeUndefined()
  })
})

describe('incompatibility', () => {
  const tpl = (requirements, envs = ['host']) => ({ requirements, supportedEnvironments: envs.map(type => ({ type })) })
  it.each([
    [tpl({}), linuxDocker, null],
    [tpl({ os: 'linux' }), windows, 'os'],
    [tpl({ arch: 'amd64' }), linuxNoDocker, 'arch'],
    [tpl({}, ['docker']), linuxNoDocker, 'env'],
    [tpl({}, ['docker']), linuxDocker, null],
    [tpl({ os: 'linux' }), undefined, null]
  ])('%#', (template, features, expected) => {
    expect(incompatibility(template, features)).toBe(expected)
  })
})

describe('runsSomewhere', () => {
  const dockerOnly = { supportedEnvironments: [{ type: 'docker' }] }
  it('is true while nothing is known', () => {
    expect(runsSomewhere(dockerOnly, {})).toBe(true)
    expect(runsSomewhere(dockerOnly, { 1: null })).toBe(true)
  })
  it('is true while a node is still loading', () => {
    expect(runsSomewhere(dockerOnly, { 0: linuxNoDocker, 1: undefined })).toBe(true)
  })
  it('checks every node that answered', () => {
    expect(runsSomewhere(dockerOnly, { 0: linuxNoDocker, 1: null })).toBe(false)
    expect(runsSomewhere(dockerOnly, { 0: linuxNoDocker, 1: linuxDocker })).toBe(true)
  })
})

describe('filterRepos', () => {
  const repos = [
    { id: 1, name: 'community', templates: [{ name: 'paper', display: 'Paper', type: 'minecraft-java' }, { name: 'terraria', display: 'Terraria', type: 'terraria' }] },
    { id: 2, name: 'local', templates: [{ name: 'valheim', display: 'Valheim', type: 'valheim' }] }
  ]
  it('keeps repos with matches and sorts templates', () => {
    expect(filterRepos(repos, '').map(r => r.templates.map(t => t.name))).toEqual([['paper', 'terraria'], ['valheim']])
    expect(filterRepos(repos, 'minecraft').map(r => r.name)).toEqual(['community'])
    expect(filterRepos(repos, 'VAL')[0].templates[0].name).toBe('valheim')
    expect(filterRepos(repos, 'nothing')).toEqual([])
    expect(filterRepos(undefined, 'x')).toEqual([])
  })
})

describe('variableStep', () => {
  it.each([
    ['port', {}, 'ports'],
    ['queryport', {}, 'ports'],
    ['rcon_port', {}, 'ports'],
    ['ip', {}, 'ports'],
    ['zipfile', {}, 'variables'],
    ['custom', { display: 'Game Port' }, 'ports'],
    ['memory', {}, 'resources'],
    ['maxram', {}, 'resources'],
    ['xmx', {}, 'resources'],
    ['heap', {}, 'resources'],
    ['heap_size', {}, 'resources'],
    ['jvm', { display: 'Memory (MB)' }, 'resources'],
    ['program', {}, 'variables'],
    ['framerate', {}, 'variables'],
    ['motd', {}, 'variables'],
    ['version', {}, 'variables'],
    ['players', { display: 'Max players' }, 'variables'],
    ['cpus', {}, 'resources'],
    ['cpuset', {}, 'variables']
  ])('%s', (name, v, expected) => {
    expect(variableStep(name, v)).toBe(expected)
  })
})

describe('splitVariables', () => {
  it('sorts variables over the steps and drops internal ones', () => {
    const data = {
      memory: { display: 'Memory' },
      port: { type: 'integer' },
      ip: {},
      motd: {},
      secret: { internal: true },
      gone: null
    }
    expect(splitVariables(data)).toEqual({ resources: ['memory'], ports: ['port', 'ip'], variables: ['motd'] })
    expect(splitVariables(undefined)).toEqual({ resources: [], ports: [], variables: [] })
  })
})

describe('subsetVariables', () => {
  it('shares variable objects and drops empty groups', () => {
    const data = { a: { value: 1 }, b: { value: 2 }, c: { value: 3 } }
    const groups = [{ order: 1, variables: ['a', 'b'] }, { order: 2, variables: ['c'] }]
    const sub = subsetVariables(data, groups, ['a'])
    expect(sub.data).toEqual({ a: { value: 1 } })
    expect(sub.data.a).toBe(data.a)
    expect(sub.groups).toEqual([{ order: 1, variables: ['a'] }])
    expect(subsetVariables(data, undefined, ['c']).groups).toBeUndefined()
  })
})

describe('docker limits', () => {
  it('reads limits from hostConfig', () => {
    expect(getDockerLimits({ hostConfig: { Memory: 2048 * 1024 * 1024, NanoCpus: 1.5e9 } })).toEqual({ memoryMiB: 2048, cpus: 1.5 })
    expect(getDockerLimits({ type: 'docker' })).toEqual({ memoryMiB: 0, cpus: 0 })
    expect(getDockerLimits(null)).toEqual({ memoryMiB: 0, cpus: 0 })
  })

  it('writes limits and keeps other hostConfig keys', () => {
    const env = { type: 'docker', image: 'x', hostConfig: { Privileged: false } }
    const next = setDockerLimits(env, { memoryMiB: '1024', cpus: '2' })
    expect(next.hostConfig).toEqual({ Privileged: false, Memory: 1024 * 1024 * 1024, NanoCpus: 2e9 })
    expect(next.image).toBe('x')
    expect(env.hostConfig).toEqual({ Privileged: false })
  })

  it('removes limits set to zero or nonsense', () => {
    const env = { type: 'docker', hostConfig: { Memory: 5, NanoCpus: 5 } }
    expect(setDockerLimits(env, { memoryMiB: 0, cpus: 'abc' })).toEqual({ type: 'docker' })
    expect(setDockerLimits(env, { memoryMiB: -5, cpus: -1 })).toEqual({ type: 'docker' })
  })

  it('round trips', () => {
    const limits = { memoryMiB: 768, cpus: 0.25 }
    expect(getDockerLimits(setDockerLimits({ type: 'docker' }, limits))).toEqual(limits)
  })
})

describe('missingRequired', () => {
  it('ignores booleans, internal values and integer zero', () => {
    const data = {
      a: { required: true, value: '' },
      b: { required: true, type: 'boolean', value: false },
      c: { required: true, type: 'integer', value: 0 },
      d: { required: true, internal: true, value: '' },
      e: { required: false, value: '' },
      f: { required: true, value: 'x' },
      g: { required: true }
    }
    expect(missingRequired(data)).toEqual(['a', 'g'])
    expect(missingRequired(undefined)).toEqual([])
  })
})

describe('validServerName', () => {
  it.each([['Survival', true], ['  padded  ', true], ['', false], ['   ', false], ['Café', false], [undefined, false]])('%j', (name, ok) => {
    expect(validServerName(name)).toBe(ok)
  })
})

describe('buildCreateRequest', () => {
  it('fills in the choices and types the values', () => {
    const template = { name: 'paper', display: 'Paper', type: 'minecraft-java', run: { command: 'x' }, data: { old: true } }
    const data = {
      eula: { type: 'boolean', value: 'false' },
      online: { type: 'boolean', value: 'true' },
      port: { type: 'integer', value: '25565' },
      motd: { type: 'string', value: 'hi' }
    }
    const req = buildCreateRequest({ template, name: ' SMP ', nodeId: 3, environment: { type: 'docker' }, users: ['admin'], data })
    expect(req.name).toBe('SMP')
    expect(req.node).toBe(3)
    expect(req.environment).toEqual({ type: 'docker' })
    expect(req.users).toEqual(['admin'])
    expect(req.run).toEqual({ command: 'x' })
    expect(req.data.eula.value).toBe(false)
    expect(req.data.online.value).toBe(true)
    expect(req.data.port.value).toBe(25565)
    expect(req.data.motd.value).toBe('hi')
    expect(data.port.value).toBe('25565')
    expect(template.name).toBe('paper')
  })
})

describe('summarizePorts', () => {
  it('lists port variables and docker host ports once', () => {
    const data = { port: { value: '25565' }, ip: { value: '0.0.0.0' }, query: { value: 25565 } }
    const env = { portBindings: ['0.0.0.0:25575:25575/tcp', '19132:19132/udp', '25565:25565'] }
    expect(summarizePorts(data, ['port', 'ip', 'query'], env)).toEqual(['25565', '25575', '19132'])
    expect(summarizePorts({}, [], undefined)).toEqual([])
  })
})
