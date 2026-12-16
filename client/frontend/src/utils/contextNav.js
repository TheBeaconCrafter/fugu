// Contextual sidebar: which navigation the sidebar shows for the current
// route, and the section lists of the server and account pages. Kept free of
// Vue so it can be unit tested, see contextNav.test.js.
//
// The section lists are the single source of truth for both the in-page tab
// bar (classic mode) and the sidebar (contextual mode, also the navigation
// drawer on phones and tablets), so the two can never disagree about what a
// user is allowed to open.

export const SIDEBAR_MODES = ['contextual', 'classic']
export const DEFAULT_SIDEBAR_MODE = 'contextual'

export function normalizeSidebarMode(value) {
  return SIDEBAR_MODES.indexOf(value) !== -1 ? value : DEFAULT_SIDEBAR_MODE
}

// 'server' | 'account' | 'main'
export function sidebarContextFor(route, mode) {
  if (route?.name === 'Network') return 'network'
  if (normalizeSidebarMode(mode) !== 'contextual' || !route) return 'main'
  if (route.name === 'ServerView') return 'server'
  if (route.name === 'Self') return 'account'
  return 'main'
}

// Server page sections in display order. `visible(has, ctx)` gets the server's
// scope check (server.hasScope) and what is known about the server (ctx, e.g.
// { software: true } once the Software tab's status call said it is eligible)
// and decides whether the user sees the tab.
export const SERVER_SECTIONS = [
  { id: 'console', tkey: 'servers.Console', icon: 'console', hotkey: 't c', visible: has => has('server.console') || has('server.console.send') },
  { id: 'files', tkey: 'servers.Files', icon: 'files', hotkey: 't f', visible: has => has('server.files.view') },
  { id: 'stats', tkey: 'servers.Statistics', icon: 'stats', hotkey: 't i', visible: has => has('server.stats') },
  { id: 'backups', tkey: 'backup.Backup', icon: 'backup', hotkey: 't 7', visible: has => has('server.backup.view') },
  // Fugu: only for supported Minecraft servers (GET /api/servers/:id/software/status)
  { id: 'software', tkey: 'software.Software', icon: 'software', hotkey: 't p', visible: (has, ctx) => !!ctx.software && has('server.software.view') },
  { id: 'settings', tkey: 'servers.Settings', icon: 'settings', hotkey: 't s', visible: has => has('server.data.view') || has('server.flags.view') },
  { id: 'users', tkey: 'users.Users', icon: 'users', hotkey: 't u', visible: has => has('server.users.view') },
  // currently disabled upstream because tasks are broken
  { id: 'tasks', tkey: 'servers.Tasks', icon: 'tasks', hotkey: 't t', visible: () => false },
  { id: 'sftp', tkey: 'servers.SFTPInfo', icon: 'sftp', hotkey: 't 6', visible: has => has('server.sftp') },
  { id: 'admin', tkey: 'servers.Admin', icon: 'admin', hotkey: 't a', visible: has => has('server.definition.view') || has('server.delete') }
]

// Account page sections. `always` sections only need a login; the others
// need the scope. Ids are kept from the old page so /self#security etc.
// keep working.
export const ACCOUNT_SECTIONS = [
  { id: 'account', group: 'personal', tkey: 'users.Profile', icon: 'account', hotkey: 't a' },
  { id: 'preferences', group: 'personal', tkey: 'users.Preferences', icon: 'settings', hotkey: 't s' },
  { id: 'appearance', group: 'personal', tkey: 'users.profile.Appearance', icon: 'theme', hotkey: 't l' },
  { id: 'console', group: 'personal', tkey: 'users.profile.ConsoleTitle', icon: 'console', hotkey: 't c' },
  { id: 'notifications', group: 'personal', tkey: 'users.profile.Notifications', icon: 'notifications', hotkey: 't n' },
  { id: 'changepassword', group: 'security', tkey: 'users.Password', icon: 'lock', hotkey: 't p', scope: 'self.edit' },
  { id: 'security', group: 'security', tkey: 'users.Security', icon: '2fa', hotkey: 't 2', scope: 'self.edit' },
  { id: 'sessions', group: 'security', tkey: 'users.sessions.Sessions', icon: 'sessions', scope: 'login' },
  { id: 'oauth', group: 'security', tkey: 'oauth.Clients', icon: 'api', hotkey: 't o', scope: 'self.clients' }
]

export const ACCOUNT_GROUPS = ['personal', 'security']

function strip({ visible, ...rest }) { // eslint-disable-line no-unused-vars
  return rest
}

export function serverSections(hasScope, ctx = {}) {
  const has = typeof hasScope === 'function' ? s => !!hasScope(s) : () => false
  return SERVER_SECTIONS.filter(s => s.visible(has, ctx || {})).map(strip)
}

export function accountSections(hasScope) {
  const has = typeof hasScope === 'function' ? s => !!hasScope(s) : () => false
  return ACCOUNT_SECTIONS.filter(s => !s.scope || has(s.scope))
}

// -> [{ id: 'personal', sections: [...] }, ...], empty groups omitted
export function groupAccountSections(sections) {
  return ACCOUNT_GROUPS
    .map(id => ({ id, sections: sections.filter(s => s.group === id) }))
    .filter(g => g.sections.length > 0)
}

// The section a location hash points to, or the first section. Unknown
// hashes fall back to the first section like the tab bar does.
export function activeSectionId(hash, sections) {
  if (!Array.isArray(sections) || sections.length === 0) return ''
  const key = typeof hash === 'string' ? hash.replace(/^#/, '') : ''
  const found = sections.find(s => s.id === key)
  return found ? found.id : sections[0].id
}
