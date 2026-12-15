<script setup>
import { ref, computed, inject, onMounted, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Tabs from '@/components/ui/Tabs.vue'
import Tab from '@/components/ui/Tab.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import UserStatusBadge from '@/components/user/UserStatusBadge.vue'
import StatusDialog from '@/components/user/StatusDialog.vue'
import UserProfile from '@/components/user/tabs/UserProfile.vue'
import UserPermissions from '@/components/user/tabs/UserPermissions.vue'
import UserServers from '@/components/user/tabs/UserServers.vue'
import UserSessions from '@/components/user/tabs/UserSessions.vue'
import UserSecurity from '@/components/user/tabs/UserSecurity.vue'
import UserAudit from '@/components/user/tabs/UserAudit.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { isBlocked } from '@/utils/users'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const pageTitle = inject('pageTitle', null)

const user = ref(null)
const loadError = ref(false)
const selfId = ref(null)
const statusKind = ref(null)
const activeTab = ref('')
// tabs load their data the first time they are shown
const visited = ref(new Set())

const id = computed(() => route.params.id)
const isSelf = computed(() => user.value && selfId.value === user.value.id)
const has = s => api.auth.hasScope(s)

const tabAccess = computed(() => ({
  profile: has('users.info.view'),
  permissions: has('users.perms.view'),
  servers: has('users.perms.view'),
  sessions: has('users.sessions.view'),
  security: has('users.status.edit') || has('users.security.edit') || has('users.info.edit'),
  audit: has('audit.view')
}))

async function load() {
  loadError.value = false
  try {
    let u
    try {
      u = await api.user.getDetails(id.value)
    } catch (e) {
      // details need the same scope as the upstream endpoint; fall back so the
      // page still works against a panel without the extended API
      u = await api.user.get(id.value)
    }
    user.value = u
    if (pageTitle) pageTitle.value = u.username
  } catch {
    loadError.value = true
  }
}

function onTabChanged(key) {
  activeTab.value = key
  if (!visited.value.has(key)) visited.value = new Set([...visited.value, key])
}

function deleteUser() {
  events.emit(
    'confirm',
    { title: t('users.ConfirmDelete', { name: user.value.username }), body: t('users.security.DeleteBody') },
    {
      text: t('users.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.user.delete(id.value)
        toast.success(t('users.DeleteSuccess'))
        router.push({ name: 'UserList' })
      }
    },
    { color: 'neutral' }
  )
}

async function reactivate() {
  await api.user.activate(id.value)
  toast.success(t('users.security.Reactivated'))
  load()
}

const blocked = computed(() => user.value && isBlocked(user.value))

watch(id, () => {
  user.value = null
  visited.value = new Set(activeTab.value ? [activeTab.value] : [])
  load()
})

onMounted(() => {
  load()
  api.self.get().then(u => { selfId.value = u.id }).catch(() => {})
})
</script>

<template>
  <div class="page userview-page">
    <router-link class="page-back" :to="{ name: 'UserList' }"><icon name="back" />{{ t('users.Users') }}</router-link>

    <div v-if="loadError" class="card inline-card">
      <span class="inline-error"><icon name="offline-alert" />{{ t('users.UserLoadError') }}</span>
      <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
    </div>

    <template v-else>
      <div class="page-header">
        <div class="user-header page-heading">
          <user-avatar v-if="user" :name="user.username" :email="user.email" :avatar="user.avatar" :size="40" />
          <span v-else class="skeleton" style="width: 2.5rem; height: 2.5rem; border-radius: 50%; flex: none" />
          <div class="page-heading">
            <h1 class="page-title user-title">
              <template v-if="user">
                <span class="truncate" v-text="user.username" />
                <user-status-badge v-if="user.status" :user="user" />
                <span v-if="user.admin" class="badge badge-accent" v-text="t('users.AdminBadge')" />
                <span v-if="isSelf" class="you-mark" v-text="t('users.You')" />
              </template>
              <span v-else class="skeleton" style="width: 10rem; height: 1.25rem; display: inline-block" />
            </h1>
            <p v-if="user" class="user-meta">
              <span class="user-meta-email truncate" v-text="user.email" />
              <span v-if="user.lastLoginAt" class="user-meta-login hide-sm" :title="formatDateTime(user.lastLoginAt, locale)" v-text="t('users.LastLoginAgo', { time: formatRelativeTime(user.lastLoginAt, locale) })" />
              <span v-else-if="'lastLoginAt' in user" class="user-meta-login hide-sm" v-text="t('users.LastLogin') + ' · ' + t('users.NeverLoggedIn')" />
            </p>
          </div>
        </div>
        <div v-if="user" class="page-actions">
          <template v-if="has('users.status.edit') && user.status && !isSelf">
            <btn v-if="blocked" :aria-label="t('users.security.Reactivate')" @click="reactivate()"><icon name="user-reactivate" /><span class="hide-sm">{{ t('users.security.Reactivate') }}</span></btn>
            <btn v-else :aria-label="t('users.security.Suspend')" @click="statusKind = 'suspended'"><icon name="user-suspend" /><span class="hide-sm">{{ t('users.security.Suspend') }}</span></btn>
          </template>
          <btn v-if="has('users.info.edit') && !isSelf" color="error" :aria-label="t('users.Delete')" @click="deleteUser()"><icon name="remove" /><span class="hide-sm">{{ t('users.Delete') }}</span></btn>
        </div>
      </div>

      <p v-if="user && user.status === 'suspended' && user.statusReason" class="status-note">
        <icon name="info" />
        <span>{{ t('users.security.SuspendedBecause', { reason: user.statusReason }) }}</span>
      </p>

      <tabs v-if="user" anchors class="user-tabs" @tabChanged="onTabChanged">
        <tab v-if="tabAccess.profile" id="profile" :title="t('users.tabs.Profile')">
          <user-profile :user="user" @changed="load()" />
        </tab>
        <tab v-if="tabAccess.permissions" id="permissions" :title="t('users.tabs.Permissions')">
          <user-permissions v-if="visited.has('permissions')" :user="user" :is-self="isSelf" @changed="load()" />
        </tab>
        <tab v-if="tabAccess.servers" id="servers" :title="t('users.tabs.Servers')">
          <user-servers v-if="visited.has('servers')" :user="user" />
        </tab>
        <tab v-if="tabAccess.sessions" id="sessions" :title="t('users.tabs.Sessions')">
          <user-sessions v-if="visited.has('sessions')" :user="user" />
        </tab>
        <tab v-if="tabAccess.security" id="security" :title="t('users.tabs.Security')">
          <user-security v-if="visited.has('security')" :user="user" :is-self="isSelf" @changed="load()" @suspend="statusKind = $event" @delete="deleteUser()" />
        </tab>
        <tab v-if="tabAccess.audit" id="audit" :title="t('users.tabs.Audit')">
          <user-audit v-if="visited.has('audit')" :user="user" />
        </tab>
      </tabs>
    </template>

    <status-dialog v-if="statusKind && user" :user="user" :status="statusKind" @close="statusKind = null" @done="statusKind = null; load()" />
  </div>
</template>
