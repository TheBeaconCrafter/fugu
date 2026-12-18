import { describe, expect, it } from 'vitest'
import {
  softwareStatusRetry,
  bigVersion, canReview, compactNumber, defaultRestart, installRequest, isMods, planItems, samePlan, softwareErrorKey, updateReason, isProxy, jobError, jobProgress, jobState, jobTitle, nextVersion, pluginState,
  pluginsRequest, removeRequest, reviewJob, showSoftwareTab, softwareLabel, softwareName, softwareRequest, shortVersion, sortPlugins, switchOnly, switchOptions,
  updatablePlugins, updateLabel, versionLabel, withChoices
} from './serverSoftware'

describe('names and labels', () => {
  it('names the software', () => {
    expect(softwareName('paper')).toBe('Paper')
    expect(softwareName('neoforge')).toBe('NeoForge')
    expect(softwareName('somecore')).toBe('Somecore')
    expect(softwareName('')).toBe('')
    expect(isProxy('velocity')).toBe(true)
    expect(isProxy('paper')).toBe(false)
  })

  it('labels versions with their build', () => {
    expect(versionLabel('26.3', '123')).toBe('26.3 · build 123')
    expect(versionLabel('26.3', '')).toBe('26.3')
    expect(versionLabel('', '123')).toBe('')
    expect(softwareLabel({ software: 'paper', version: '26.3', build: '123' })).toBe('Paper 26.3 · build 123')
    expect(softwareLabel({ software: 'fabric', version: '' })).toBe('Fabric')
  })
})

describe('showSoftwareTab', () => {
  const has = list => s => list.includes(s)
  it('needs an eligible server and the scope', () => {
    expect(showSoftwareTab({ eligible: true }, has(['server.software.view']))).toBe(true)
    expect(showSoftwareTab({ eligible: true }, has(['server.console']))).toBe(false)
    expect(showSoftwareTab({ eligible: false }, has(['server.software.view']))).toBe(false)
    expect(showSoftwareTab(null, has(['server.software.view']))).toBe(false)
    expect(showSoftwareTab({ eligible: true }, undefined)).toBe(false)
  })
})

describe('plugins', () => {
  const lp = { id: 'luckperms', name: 'LuckPerms', version: '5.4.100', status: 'update', target: { number: '5.4.145' }, latest: { number: '5.4.145' } }
  const via = { id: 'viaversion', name: 'ViaVersion', version: '5.0.0', status: 'held', latest: { number: '8.0.1', version: 'v8.0.1' } }
  const ess = { id: 'essentials', name: 'essentials', version: '2.20', status: 'current' }
  const odd = { id: 'odd', name: 'Odd', version: '1', status: 'unresolved' }
  const broken = { id: 'broken.jar', name: 'broken.jar', status: 'error', message: 'not a zip' }

  it('maps the update status to a row state', () => {
    expect(pluginState(lp)).toBe('update')
    expect(pluginState(via)).toBe('held')
    expect(pluginState(ess)).toBe('current')
    expect(pluginState(odd)).toBe('unknown')
    expect(pluginState({ status: 'none' })).toBe('unknown')
    expect(pluginState(broken)).toBe('error')
    expect(pluginState({ status: 'error', source: { source: 'modrinth' } })).toBe('unknown', 'a failed lookup is not a broken jar')
  })

  it('picks the version an update installs', () => {
    expect(nextVersion(lp)).toBe('5.4.145')
    expect(nextVersion(via)).toBe('8.0.1')
    expect(nextVersion({ status: 'update', target: { version: 'v2' } })).toBe('v2')
    expect(nextVersion(ess)).toBe('')
    expect(bigVersion(via)).toBe('8.0')
    expect(bigVersion({})).toBe('')
  })

  it('puts updates first, then held ones, then the rest by name', () => {
    expect(sortPlugins([ess, broken, via, odd, lp]).map(p => p.id)).toEqual(['luckperms', 'viaversion', 'broken.jar', 'essentials', 'odd'])
    expect(updatablePlugins([ess, lp, via])).toEqual([lp])
    expect(sortPlugins(null)).toEqual([])
  })
})

describe('requests', () => {
  it('builds software requests', () => {
    expect(softwareRequest()).toEqual({ kind: 'software' })
    expect(softwareRequest({ version: '26.4', newMinecraft: true })).toEqual({ kind: 'software', version: '26.4', newMinecraft: true })
    expect(softwareRequest({ software: 'purpur', version: '26.3', build: '2400' })).toEqual({ kind: 'software', software: 'purpur', version: '26.3', build: '2400' })
  })

  it('builds plugin requests', () => {
    expect(pluginsRequest('all')).toEqual({ kind: 'plugins', all: true })
    expect(pluginsRequest('luckperms')).toEqual({ kind: 'plugins', plugins: ['luckperms'] })
    expect(pluginsRequest(['a', 'b'], true)).toEqual({ kind: 'plugins', plugins: ['a', 'b'], allowMajor: true })
    expect(installRequest({ plugin: 'luckperms', source: null })).toEqual({ kind: 'install', plugin: 'luckperms' })
    expect(installRequest({ name: 'Chunky', source: { source: 'modrinth', id: 'chunky' } }))
      .toEqual({ kind: 'install', source: { source: 'modrinth', id: 'chunky' } })
    expect(removeRequest({ id: 'viaversion', name: 'ViaVersion' })).toEqual({ kind: 'remove', plugin: 'viaversion' })
  })

  it('adds the confirmation choices', () => {
    expect(withChoices({ kind: 'plugins', all: true }, { backup: true, restart: 'now' }))
      .toEqual({ kind: 'plugins', all: true, backup: true, restart: 'now' })
    expect(withChoices({ kind: 'software' })).toEqual({ kind: 'software', backup: false, restart: 'next' })
    expect(withChoices({ kind: 'software' }, { restart: 'whenever' }).restart).toBe('next')
  })
})

describe('jobs', () => {
  const done = { id: 3, status: 'success', summary: 'Software: update LuckPerms to 5.4.145', rollbackAvailable: true, total: 1, done: 1,
    steps: [{ status: 'success' }] }
  const running = { id: 4, status: 'running', total: 1, done: 0, steps: [{ status: 'running' }] }
  const undone = { id: 2, status: 'success', rollbackAvailable: false, steps: [{ status: 'rolled-back' }] }
  const confirmed = { ...done, id: 1, rollbackAvailable: false, finalizedAt: '2026-12-16T10:00:00Z' }
  const failed = { id: 5, status: 'failed', rollbackAvailable: false, steps: [{ status: 'failed', message: 'download failed' }] }

  it('names the state of a job', () => {
    expect(jobState(done)).toBe('done')
    expect(jobState(running)).toBe('running')
    expect(jobState({ status: 'pending' })).toBe('running')
    expect(jobState(undone)).toBe('undone')
    expect(jobState(failed)).toBe('failed')
    expect(jobState({ status: 'interrupted' })).toBe('failed')
    expect(jobState({ status: 'partial' })).toBe('partial')
    expect(jobState({ status: 'success', steps: [{ status: 'skipped' }] })).toBe('done')
    expect(jobState(null)).toBe('')
  })

  it('offers looks good and undo only while the rollback is kept', () => {
    expect(canReview(done)).toBe(true)
    expect(canReview(running)).toBe(false)
    expect(canReview(confirmed)).toBe(false)
    expect(canReview(undone)).toBe(false)
    expect(reviewJob([running, done, confirmed])).toBe(done)
    expect(reviewJob([confirmed])).toBe(null)
  })

  it('describes a job in plain words', () => {
    expect(jobTitle(done)).toBe('Update LuckPerms to 5.4.145')
    expect(jobTitle({})).toBe('')
    expect(jobError(failed)).toBe('download failed')
    expect(jobError(done)).toBe('')
    expect(jobProgress(running)).toBe(0)
    expect(jobProgress(done)).toBe(1)
    expect(jobProgress({ status: 'success', total: 0 })).toBe(1)
  })
})

describe('the tab', () => {
  it('words plugins or mods', () => {
    expect(isMods({ addons: 'mods' })).toBe(true)
    expect(isMods({ addons: 'plugins' })).toBe(false)
    expect(isMods(null)).toBe(false)
  })

  it('restarts right away unless players are online', () => {
    expect(defaultRestart({ running: true, players: 0 })).toBe('now')
    expect(defaultRestart({ running: true, players: 3 })).toBe('next')
    expect(defaultRestart({ running: false })).toBe('now')
    expect(defaultRestart({ running: true })).toBe('now')
  })

  it('maps error codes to plain messages', () => {
    expect(softwareErrorKey({ code: 'ErrServerSoftwareBusy' })).toBe('busy')
    expect(softwareErrorKey({ code: 'ErrNetworkJobRunning' })).toBe('busy')
    expect(softwareErrorKey({ code: 'ErrNetworkPlanChanged' })).toBe('changed')
    expect(softwareErrorKey({ code: 'ErrServerSoftwareBackupDenied' })).toBe('backup')
    expect(softwareErrorKey({ code: 'ErrNetworkNothingToUndo' })).toBe('undo')
    expect(softwareErrorKey({ code: 'ErrUnknownError' })).toBe('')
    expect(softwareErrorKey(undefined)).toBe('')
  })

  it('compares plans by their changes', () => {
    const a = { hash: '1', items: [{ change: 'update', name: 'LuckPerms', from: '5.4.100', to: '5.4.145' }], skipped: [] }
    expect(samePlan(a, { ...a, hash: '2', backup: true })).toBe(true)
    expect(samePlan(a, { ...a, items: [{ ...a.items[0], to: '5.4.146' }] })).toBe(false)
    expect(samePlan(a, null)).toBe(false)
  })

  it('names the software in plan items', () => {
    expect(planItems({ items: [{ change: 'software', name: 'paper', to: '1.21.5 build 7' }, { change: 'install', name: 'Chunky' }] }).map(i => i.label))
      .toEqual(['Paper', 'Chunky'])
    expect(planItems(null)).toEqual([])
  })

  it('explains why the software cannot be updated', () => {
    expect(updateReason({ supported: true, available: true })).toBe('')
    expect(updateReason({ supported: false, reason: 'installer' })).toBe('installer')
    expect(updateReason({ supported: false })).toBe('unavailable')
    expect(updateReason({ supported: true, error: 'timeout' })).toBe('error')
    expect(updateReason(null)).toBe('')
  })
})

describe('compactNumber', () => {
  it('shortens download counts', () => {
    expect(compactNumber(1234567)).toBe('1.2M')
    expect(compactNumber(950, 'en_US')).toBe('950')
    expect(compactNumber(0)).toBe('')
    expect(compactNumber('x')).toBe('')
  })
})

describe('updateLabel', () => {
  it('names the update', () => {
    expect(updateLabel({ version: '26.3', update: { available: true, latest: { version: '26.3', build: '130' } } })).toBe('build 130')
    expect(updateLabel({ version: '1.21.4', update: { available: true, latest: { version: '1.21.5', build: '7' } } })).toBe('1.21.5 build 7')
    expect(updateLabel({ version: '3.4.0', update: { available: true, latest: { version: '3.4.1' } } })).toBe('3.4.1')
    expect(updateLabel({ version: '26.3', update: { available: false, latest: { version: '26.3', build: '123' } } })).toBe('')
    expect(updateLabel(null)).toBe('')
  })
})

describe('switchOnly', () => {
  it('offers only the software list when the software cannot be updated but can switch', () => {
    const spigot = { software: 'spigot', update: { supported: false, reason: 'buildtools', switch: [{ software: 'paper', version: '26.3', build: '40' }] } }
    expect(switchOnly(spigot)).toBe(true)
    expect(switchOnly({ ...spigot, update: { ...spigot.update, switch: [] } })).toBe(false)
    expect(switchOnly({ software: 'paper', update: { supported: true, switch: [{ software: 'purpur', version: '26.3' }] } })).toBe(false)
    expect(switchOnly(null)).toBe(false)
  })
})

describe('switchOptions', () => {
  it('lists the other compatible software', () => {
    const view = { software: 'asp', update: { switch: [{ software: 'paper', version: '26.3', build: '40' }, { software: 'asp' }, null] } }
    expect(switchOptions(view)).toEqual([{ software: 'paper', version: '26.3', build: '40' }])
  })
  it('is empty without a view or options', () => {
    expect(switchOptions(null)).toEqual([])
    expect(switchOptions({ software: 'paper', update: {} })).toEqual([])
  })
  it('names ASP', () => {
    expect(softwareName('asp')).toBe('ASP')
  })
})

describe('shortVersion', () => {
  it('shortens commit hashes only', () => {
    expect(shortVersion('fbf3b28a711c8f67cbec1b5afd6f304eed563d7e')).toBe('fbf3b28a')
    expect(shortVersion('5.4.145')).toBe('5.4.145')
    expect(shortVersion('202612170930')).toBe('202612170930')
    expect(shortVersion(undefined)).toBe(undefined)
  })
})

describe('softwareStatusRetry', () => {
  it('retries only an unreachable daemon or a failed call, three times', () => {
    expect(softwareStatusRetry({ reason: 'unreachable' }, 0)).toBe(3000)
    expect(softwareStatusRetry({ reason: 'unreachable' }, 2)).toBe(12000)
    expect(softwareStatusRetry({ reason: 'unreachable' }, 3)).toBe(0)
    expect(softwareStatusRetry(null, 1)).toBe(6000)
    expect(softwareStatusRetry({ reason: 'not-minecraft' }, 0)).toBe(0)
    expect(softwareStatusRetry({ eligible: true }, 0)).toBe(0)
  })
})
