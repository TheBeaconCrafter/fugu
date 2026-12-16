import defaultRoute from './defaultRoute'

export default (api) => [
  {
    path: '/',
    redirect: () => defaultRoute(api)
  },
  {
    path: '/auth/login',
    component: () => import('@/views/Login.vue'),
    name: 'Login',
    meta: {
      noAuth: true
    }
  },
  {
    path: '/auth/register',
    component: () => import('@/views/Registration.vue'),
    name: 'Register',
    meta: {
      noAuth: true
    }
  },
  {
    path: '/auth/invite',
    component: () => import('@/views/Invite.vue'),
    name: 'Invite',
    meta: {
      noAuth: true
    }
  },
  {
    path: '/auth/reset-password',
    component: () => import('@/views/ResetPassword.vue'),
    name: 'ResetPassword',
    meta: {
      noAuth: true,
      // opening a link while signed in (e.g. an admin checking it) still works
      anyAuth: true
    }
  },
  {
    path: '/auth/change-password',
    component: () => import('@/views/ForcePasswordChange.vue'),
    name: 'ForcePasswordChange',
    meta: {
      noAuth: true,
      anyAuth: true
    }
  },
  {
    path: '/servers',
    component: () => import('@/views/ServerList.vue'),
    name: 'ServerList',
    meta: {
      tkey: 'servers.Servers',
      permission: true,
      icon: 'server',
      hotkey: 'g s'
    }
  },
  {
    // Fugu: installation status page (all nodes and servers), see docs/features/status.md
    path: '/status',
    component: () => import('@/views/Status.vue'),
    name: 'Status',
    meta: {
      tkey: 'status.Status',
      permission: 'status.view',
      group: 'main',
      icon: 'status',
      hotkey: 'g h'
    }
  },
  {
    path: '/network/:section?',
    name: 'Network',
    component: () => import('@/views/Network.vue'),
    meta: { tkey: 'network.title', permission: 'network.view', feature: 'network', group: 'main', icon: 'network' }
  },
  {
    // Fugu: optional BeaconLabs (BeaconLabsVelocity) page, see docs/features/beaconlabs.md.
    // Listed in the sidebar only while the integration is switched on.
    path: '/beaconlabs/:tab?',
    component: () => import('@/views/BeaconLabs.vue'),
    name: 'BeaconLabs',
    meta: {
      tkey: 'beaconlabs.BeaconLabs',
      permission: 'beaconlabs.view',
      group: 'main',
      feature: 'beaconlabs',
      icon: 'beaconlabs',
      hotkey: 'g v'
    }
  },
  {
    path: '/servers/new',
    component: () => import('@/views/ServerCreate.vue'),
    name: 'ServerCreate'
  },
  {
    path: '/servers/view/:id',
    component: () => import('@/views/ServerView.vue'),
    name: 'ServerView'
  },
  {
    path: '/nodes',
    component: () => import('@/views/NodeList.vue'),
    name: 'NodeList',
    meta: {
      tkey: 'nodes.Nodes',
      permission: 'nodes.view',
      group: 'operations',
      icon: 'node',
      hotkey: 'g n'
    }
  },
  {
    path: '/nodes/new',
    component: () => import('@/views/NodeCreate.vue'),
    name: 'NodeCreate'
  },
  {
    path: '/nodes/view/:id',
    component: () => import('@/views/NodeView.vue'),
    name: 'NodeView'
  },
  {
    path: '/users',
    component: () => import('@/views/UserList.vue'),
    name: 'UserList',
    meta: {
      tkey: 'users.Users',
      permission: 'users.info.view',
      icon: 'users',
      hotkey: 'g u'
    }
  },
  {
    path: '/users/new',
    component: () => import('@/views/UserCreate.vue'),
    name: 'UserCreate'
  },
  {
    path: '/users/view/:id',
    component: () => import('@/views/UserView.vue'),
    name: 'UserView'
  },
  {
    path: '/users/roles',
    component: () => import('@/views/RoleList.vue'),
    name: 'RoleList'
  },
  {
    path: '/audit',
    component: () => import('@/views/AuditLog.vue'),
    name: 'AuditLog',
    meta: {
      tkey: 'users.audit.Title',
      permission: 'audit.view',
      icon: 'audit',
      hotkey: 'g l'
    }
  },
  {
    path: '/templates',
    component: () => import('@/views/TemplateList.vue'),
    name: 'TemplateList',
    meta: {
      tkey: 'templates.Templates',
      permission: 'templates.view',
      group: 'operations',
      icon: 'template',
      hotkey: 'g t'
    }
  },
  {
    path: '/templates/new',
    component: () => import('@/views/TemplateCreate.vue'),
    name: 'TemplateCreate'
  },
  {
    path: '/templates/view/:repo/:id',
    component: () => import('@/views/TemplateView.vue'),
    name: 'TemplateView'
  },
  {
    path: '/automations',
    component: () => import('@/views/AutomationList.vue'),
    name: 'AutomationList',
    meta: {
      tkey: 'automations.Automations',
      permission: 'automations.view',
      group: 'operations',
      icon: 'automation',
      hotkey: 'g w'
    }
  },
  {
    path: '/automations/new',
    component: () => import('@/views/AutomationEdit.vue'),
    name: 'AutomationCreate'
  },
  {
    path: '/automations/view/:id',
    component: () => import('@/views/AutomationView.vue'),
    name: 'AutomationView'
  },
  {
    path: '/automations/edit/:id',
    component: () => import('@/views/AutomationEdit.vue'),
    name: 'AutomationEdit'
  },
  {
    path: '/automations/runs/:runId',
    component: () => import('@/views/AutomationRun.vue'),
    name: 'AutomationRun'
  },
  {
    path: '/backups',
    component: () => import('@/views/BackupAdmin.vue'),
    name: 'BackupAdmin',
    meta: {
      tkey: 'backups.Backups',
      permission: 'backups.targets.view',
      group: 'operations',
      icon: 'backup',
      hotkey: 'g b'
    }
  },
  {
    path: '/settings',
    component: () => import('@/views/Settings.vue'),
    name: 'Settings',
    meta: {
      tkey: 'settings.Settings',
      permission: 'settings.edit',
      icon: 'settings',
      hotkey: 'g c'
    }
  },
  {
    path: '/self',
    component: () => import('@/views/Self.vue'),
    name: 'Self'
  }
]
