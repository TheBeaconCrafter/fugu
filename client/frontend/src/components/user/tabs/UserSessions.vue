<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { describeUserAgent } from '@/utils/users'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Sign-in sessions and OAuth2 clients of one user, each revocable.
const props = defineProps({
  user: { type: Object, required: true }
})
const { t, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')

const canEdit = api.auth.hasScope('users.sessions.edit')
const sessions = ref([])
const clients = ref([])
const loading = ref(true)
// long lists (many browsers, scripts) show the newest few until asked
const SESSION_PREVIEW = 10
const showAll = ref(false)
const visibleSessions = computed(() => showAll.value ? sessions.value : sessions.value.slice(0, SESSION_PREVIEW))
const loadError = ref(false)

async function load() {
  loading.value = true
  loadError.value = false
  try {
    const [s, c] = await Promise.all([api.user.getSessions(props.user.id), api.user.getClients(props.user.id)])
    sessions.value = (s || []).slice().sort((a, b) => (b.current ? 1 : 0) - (a.current ? 1 : 0) || String(b.createdAt || '').localeCompare(String(a.createdAt || '')))
    clients.value = c || []
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

function device(s) {
  if (s.clientId) return s.clientName || s.clientId
  return describeUserAgent(s.userAgent) || t('users.sessions.UnknownDevice')
}

function when(date) {
  return date ? formatRelativeTime(date, locale.value) : ''
}

function revokeAll() {
  events.emit(
    'confirm',
    { title: t('users.sessions.RevokeAllConfirm', { name: props.user.username }), body: t('users.sessions.RevokeAllBody') },
    {
      text: t('users.sessions.RevokeAll'),
      icon: 'logout',
      color: 'error',
      action: async () => {
        await api.user.revokeSessions(props.user.id)
        toast.success(t('users.sessions.RevokedAll'))
        load()
      }
    },
    { color: 'neutral' }
  )
}

async function revoke(s) {
  await api.user.revokeSession(props.user.id, s.id)
  toast.success(t('users.sessions.Revoked'))
  load()
}

function revokeClient(c) {
  events.emit(
    'confirm',
    { title: t('users.sessions.RevokeClientConfirm', { name: c.name || c.clientId }), body: t('users.sessions.RevokeClientBody') },
    {
      text: t('users.sessions.RevokeClient'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.user.revokeClient(props.user.id, c.clientId)
        toast.success(t('users.sessions.ClientRevoked'))
        load()
      }
    },
    { color: 'neutral' }
  )
}

onMounted(load)
</script>

<template>
  <div class="stack-sections">
    <div v-if="loadError" class="card inline-card">
      <span class="inline-error"><icon name="offline-alert" />{{ t('users.sessions.LoadError') }}</span>
      <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
    </div>

    <template v-else>
      <section class="card table-card">
        <div class="card-header table-card-header">
          <h2 class="card-title">{{ t('users.sessions.Sessions') }} <span v-if="!loading" class="title-count" v-text="sessions.length" /></h2>
          <btn v-if="canEdit && sessions.length > 0" color="error" variant="text" @click="revokeAll()"><icon name="logout" />{{ t('users.sessions.RevokeAll') }}</btn>
        </div>
        <table class="data-table session-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('users.sessions.Device')" />
              <th scope="col" class="hide-sm" v-text="t('users.audit.Ip')" />
              <th scope="col" class="hide-sm" v-text="t('users.sessions.Started')" />
              <th scope="col" class="hide-md" v-text="t('users.sessions.Expires')" />
              <th v-if="canEdit" scope="col" class="actions-col"><span class="sr-only" v-text="t('users.sessions.Revoke')" /></th>
            </tr>
          </thead>
          <tbody v-if="loading" aria-busy="true">
            <tr v-for="i in 2" :key="i"><td colspan="5"><span class="skeleton" style="width: 40%" /></td></tr>
          </tbody>
          <tbody v-else>
            <tr v-for="s in visibleSessions" :key="s.id">
              <td class="name-cell">
                <span class="device-line">
                  <span class="truncate value" :title="s.userAgent || ''" v-text="device(s)" />
                  <span v-if="s.current" class="badge badge-dot badge-success" v-text="t('users.sessions.ThisSession')" />
                  <span v-if="s.clientId" class="badge" v-text="t('users.sessions.Client')" />
                </span>
                <span class="cell-sub show-sm" v-text="[s.ip, when(s.createdAt)].filter(Boolean).join(', ')" />
              </td>
              <td class="hide-sm"><span class="value" v-text="s.ip || '–'" /></td>
              <td class="hide-sm"><span class="value" :title="s.createdAt ? formatDateTime(s.createdAt, locale) : ''" v-text="when(s.createdAt) || '–'" /></td>
              <td class="hide-md"><span class="value" :title="formatDateTime(s.expiresAt, locale)" v-text="when(s.expiresAt)" /></td>
              <td v-if="canEdit" class="actions-col">
                <btn variant="text" @click="revoke(s)">{{ t('users.sessions.Revoke') }}</btn>
              </td>
            </tr>
            <tr v-if="sessions.length === 0" class="empty-row">
              <td colspan="5" v-text="t('users.sessions.None')" />
            </tr>
          </tbody>
        </table>
        <div v-if="!loading && sessions.length > SESSION_PREVIEW" class="table-more">
          <btn variant="text" @click="showAll = !showAll">{{ showAll ? t('users.sessions.ShowFewer') : t('users.sessions.ShowAll', { count: sessions.length }) }}</btn>
        </div>
      </section>

      <section class="card table-card">
        <div class="card-header table-card-header">
          <h2 class="card-title">{{ t('users.sessions.Clients') }} <span v-if="!loading" class="title-count" v-text="clients.length" /></h2>
        </div>
        <table class="data-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('common.Name')" />
              <th scope="col" class="hide-sm" v-text="t('users.sessions.ClientId')" />
              <th v-if="canEdit" scope="col" class="actions-col"><span class="sr-only" v-text="t('users.sessions.RevokeClient')" /></th>
            </tr>
          </thead>
          <tbody v-if="!loading">
            <tr v-for="c in clients" :key="c.clientId">
              <td class="name-cell">
                <span class="truncate value" v-text="c.name || c.clientId" />
                <span class="cell-sub truncate" v-text="c.description || (c.serverId ? t('users.sessions.ForServer', { id: c.serverId }) : t('users.sessions.AccountClient'))" />
              </td>
              <td class="hide-sm"><span class="value truncate" v-text="c.clientId" /></td>
              <td v-if="canEdit" class="actions-col">
                <btn variant="text" @click="revokeClient(c)">{{ t('users.sessions.RevokeClient') }}</btn>
              </td>
            </tr>
            <tr v-if="clients.length === 0" class="empty-row">
              <td colspan="3" v-text="t('users.sessions.NoClients')" />
            </tr>
          </tbody>
        </table>
      </section>
    </template>
  </div>
</template>
