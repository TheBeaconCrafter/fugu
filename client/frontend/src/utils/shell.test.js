import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import {
  canOpenRoute,
  buildBreadcrumbs,
  filterNavRoutes,
  findNavSection,
  groupNavRoutes,
  inDefinitionOrder,
  isNavActive,
  navGroupOf,
  navLabelKey
} from './shell'

// mirrors the relevant parts of router/routes.js
const routes = [
  { path: '/', name: undefined, meta: {} },
  { path: '/auth/login', name: 'Login', meta: { noAuth: true } },
  { path: '/servers', name: 'ServerList', meta: { tkey: 'servers.Servers', permission: true, icon: 'server' } },
  { path: '/servers/new', name: 'ServerCreate', meta: {} },
  { path: '/servers/view/:id', name: 'ServerView', meta: {} },
  { path: '/nodes', name: 'NodeList', meta: { tkey: 'nodes.Nodes', permission: 'nodes.view', icon: 'node' } },
  { path: '/users', name: 'UserList', meta: { tkey: 'users.Users', permission: 'users.info.view', icon: 'users' } },
  { path: '/templates', name: 'TemplateList', meta: { tkey: 'templates.Templates', permission: 'templates.view', icon: 'template' } },
  { path: '/settings', name: 'Settings', meta: { tkey: 'settings.Settings', permission: 'settings.edit', icon: 'settings' } },
  { path: '/self', name: 'Self', meta: {} }
]

const allScopes = () => true
const nav = filterNavRoutes(routes, true, allScopes)

describe('filterNavRoutes', () => {
  it.each([
    ['logged out', false, () => true, ['ServerList']],
    ['no scopes', true, () => false, ['ServerList']],
    ['nodes only', true, s => s === 'nodes.view', ['ServerList', 'NodeList']],
    ['admin', true, allScopes, ['ServerList', 'NodeList', 'UserList', 'TemplateList', 'Settings']]
  ])('%s', (_, loggedIn, hasScope, expected) => {
    expect(filterNavRoutes(routes, loggedIn, hasScope).map(r => r.name)).toEqual(expected)
  })
})

describe('navGroupOf / groupNavRoutes', () => {
  it.each([
    [{ meta: { permission: true } }, 'main'],
    [{ meta: { permission: 'nodes.view' } }, 'admin'],
    [{ meta: { permission: 'nodes.view', group: 'main' } }, 'main'],
    [{ meta: { permission: true, group: 'admin' } }, 'admin'],
    [{ meta: { permission: true, group: 'bogus' } }, 'main'],
    [{}, 'admin']
  ])('%j -> %s', (route, group) => {
    expect(navGroupOf(route)).toBe(group)
  })

  it('groups in order and keeps route order', () => {
    expect(groupNavRoutes(nav).map(g => [g.id, g.routes.map(r => r.name)])).toEqual([
      ['main', ['ServerList']],
      ['admin', ['NodeList', 'UserList', 'TemplateList', 'Settings']]
    ])
  })

  it('omits empty groups', () => {
    expect(groupNavRoutes(filterNavRoutes(routes, true, () => false)).map(g => g.id)).toEqual(['main'])
  })
})

describe('navLabelKey', () => {
  it('prefers meta.tkey', () => {
    expect(navLabelKey(routes[2])).toBe('servers.Servers')
  })
  it('falls back to common.navigation.<name>', () => {
    expect(navLabelKey({ name: 'Foo', meta: {} })).toBe('common.navigation.Foo')
  })
})

describe('isNavActive / findNavSection', () => {
  const servers = routes[2]
  it.each([
    ['/servers', true],
    ['/servers/', true],
    ['/servers/new', true],
    ['/servers/view/abc', true],
    ['/serversx', false],
    ['/nodes', false],
    ['/', false]
  ])('%s -> %s', (path, active) => {
    expect(isNavActive(servers, path)).toBe(active)
  })

  it('root nav route only matches root', () => {
    expect(isNavActive({ path: '/' }, '/')).toBe(true)
    expect(isNavActive({ path: '/' }, '/servers')).toBe(false)
  })

  it('finds the longest matching section', () => {
    const nested = [...nav, { path: '/servers/view', name: 'X', meta: { permission: true } }]
    expect(findNavSection(nested, '/servers/view/1').name).toBe('X')
    expect(findNavSection(nav, '/self')).toBeUndefined()
  })
})

describe('buildBreadcrumbs', () => {
  it.each([
    ['section page', { name: 'ServerList', path: '/servers' }, undefined,
      [{ key: 'servers.Servers' }]],
    ['create page', { name: 'ServerCreate', path: '/servers/new' }, undefined,
      [{ key: 'servers.Servers', to: { name: 'ServerList' } }, { key: 'common.Add' }]],
    ['detail without title', { name: 'ServerView', path: '/servers/view/abc' }, undefined,
      [{ key: 'servers.Servers' }]],
    ['detail with title', { name: 'ServerView', path: '/servers/view/abc' }, 'Minecraft',
      [{ key: 'servers.Servers', to: { name: 'ServerList' } }, { label: 'Minecraft' }]],
    ['account page', { name: 'Self', path: '/self' }, undefined,
      [{ key: 'common.shell.Account' }]],
    ['page outside nav with title', { name: 'Other', path: '/other' }, 'Hello',
      [{ label: 'Hello' }]],
    ['unknown page', { name: 'Other', path: '/other' }, undefined, []],
    ['no route', undefined, undefined, []]
  ])('%s', (_, current, title, expected) => {
    expect(buildBreadcrumbs(current, nav, title)).toEqual(expected)
  })

  it('does not link to a section the user can not see', () => {
    const limited = filterNavRoutes(routes, true, () => false)
    expect(buildBreadcrumbs({ name: 'NodeView', path: '/nodes/view/1' }, limited, 'node1')).toEqual([{ label: 'node1' }])
  })
})

describe('canOpenRoute', () => {
  const has = (...scopes) => s => scopes.includes(s)
  it('blocks a scoped route without the scope', () => {
    expect(canOpenRoute({ permission: 'beaconlabs.view' }, has('servers.view'))).toBe(false)
  })
  it('allows a scoped route with the scope', () => {
    expect(canOpenRoute({ permission: 'beaconlabs.view' }, has('beaconlabs.view'))).toBe(true)
  })
  it('allows routes without a scope or with permission: true', () => {
    expect(canOpenRoute({}, has())).toBe(true)
    expect(canOpenRoute(undefined, has())).toBe(true)
    expect(canOpenRoute({ permission: true }, has())).toBe(true)
  })
})

describe('inDefinitionOrder', () => {
  const component = { render: () => null }
  const main = { permission: true, group: 'main' }
  const defined = [
    { path: '/', name: 'Home', component },
    { path: '/servers', name: 'ServerList', component, meta: main },
    { path: '/status', name: 'Status', component, meta: main },
    { path: '/network/:section?', name: 'Network', component, meta: main },
    { path: '/beaconlabs/:tab?', name: 'BeaconLabs', component, meta: main },
    { path: '/nodes', name: 'NodeList', component, meta: { permission: true, group: 'operations' } }
  ]

  it('puts the sidebar back in the order routes.js defines', () => {
    const router = createRouter({ history: createMemoryHistory(), routes: defined })
    const names = rs => rs.map(r => r.name)
    // the reason for the helper: vue-router reorders by path score
    expect(names(router.getRoutes())).not.toEqual(names(defined))
    const ordered = inDefinitionOrder(router.getRoutes(), router.options.routes)
    expect(names(ordered)).toEqual(names(defined))
    expect(groupNavRoutes(filterNavRoutes(ordered, true, () => true))[0].routes.map(r => r.name))
      .toEqual(['ServerList', 'Status', 'Network', 'BeaconLabs'])
  })

  it('keeps unknown routes last in their given order', () => {
    const routes = [{ name: 'X' }, { name: 'Status' }, { path: '/y' }, { name: 'ServerList' }]
    expect(inDefinitionOrder(routes, defined).map(r => r.name || r.path)).toEqual(['ServerList', 'Status', 'X', '/y'])
    expect(inDefinitionOrder(routes, undefined)).toEqual(routes)
  })
})
