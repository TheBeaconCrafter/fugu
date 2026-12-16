import { describe, it, expect } from 'vitest'
import routes from './routes'
import { canOpenRoute, filterNavRoutes, groupNavRoutes } from '@/utils/shell'

describe('routes', () => {
  it('groups operations separately and omits inaccessible sections', () => {
    const navigation = allowed => groupNavRoutes(filterNavRoutes(routes({}), true, allowed))
      .map(group => [group.id, group.routes.map(route => route.name)])
    expect(navigation(() => true)).toEqual([
      ['main', ['ServerList', 'Status', 'Network', 'BeaconLabs']],
      ['operations', ['NodeList', 'TemplateList', 'AutomationList', 'BackupAdmin']],
      ['admin', ['UserList', 'AuditLog', 'Settings']]
    ])
    expect(navigation(scope => scope === 'automations.view')).toEqual([
      ['main', ['ServerList']],
      ['operations', ['AutomationList']]
    ])
  })

  it('uses every hotkey only once', () => {
    const keys = routes({}).map(r => r.meta && r.meta.hotkey).filter(Boolean)
    expect(keys.length).toBeGreaterThan(0)
    expect(new Set(keys).size).toBe(keys.length)
  })

  it('documents every hotkey in hotkeys.json', async () => {
    const { default: hotkeys } = await import('@/lang/en_US/hotkeys.json')
    for (const r of routes({})) {
      if (r.meta && r.meta.hotkey) expect(hotkeys.Global[r.meta.hotkey], r.meta.hotkey).toBeTruthy()
    }
  })

  it('lists the Status page under Overview only for status.view', () => {
    const status = routes({}).find(r => r.name === 'Status')
    expect(status.meta.permission).toBe('status.view')
    expect(status.meta.group).toBe('main')
    const names = allowed => filterNavRoutes(routes({}), true, allowed).map(r => r.name)
    expect(names(scope => scope === 'status.view')).toContain('Status')
    expect(names(scope => scope === 'nodes.view')).not.toContain('Status')
    expect(canOpenRoute(status.meta, () => false)).toBe(false)
    expect(canOpenRoute(status.meta, scope => scope === 'status.view')).toBe(true)
  })

  it('requires the beaconlabs.view scope for the BeaconLabs page', () => {
    const bl = routes({}).find(r => r.name === 'BeaconLabs')
    expect(bl.meta.permission).toBe('beaconlabs.view')
  })
})
