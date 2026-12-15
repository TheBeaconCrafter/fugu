<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { describeUserAgent } from '@/utils/users'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// The signed-in user's own sessions, with "sign out everywhere else".
const { t, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')

const sessions = ref([])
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
    const s = await api.self.getSessions()
    sessions.value = (s || []).slice().sort((a, b) => (b.current ? 1 : 0) - (a.current ? 1 : 0) || String(b.createdAt || '').localeCompare(String(a.createdAt || '')))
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

function revokeOthers() {
  events.emit(
    'confirm',
    { title: t('users.sessions.RevokeOthersConfirm'), body: t('users.sessions.RevokeOthersBody') },
    {
      text: t('users.sessions.RevokeOthers'),
      icon: 'logout',
      color: 'error',
      action: async () => {
        await api.self.revokeOtherSessions()
        toast.success(t('users.sessions.RevokedAll'))
        load()
      }
    },
    { color: 'neutral' }
  )
}

async function revoke(s) {
  await api.self.revokeSession(s.id)
  toast.success(t('users.sessions.Revoked'))
  load()
}

onMounted(load)
</script>

<template>
  <section class="card table-card self-sessions">
    <div class="card-header table-card-header">
      <h2 class="card-title">{{ t('users.sessions.Sessions') }} <span v-if="!loading && !loadError" class="title-count" v-text="sessions.length" /></h2>
      <btn v-if="sessions.some(s => !s.current)" color="error" variant="text" @click="revokeOthers()"><icon name="logout" />{{ t('users.sessions.RevokeOthers') }}</btn>
    </div>
    <div v-if="loadError" class="inline-card">
      <span class="inline-error"><icon name="offline-alert" />{{ t('users.sessions.LoadError') }}</span>
      <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
    </div>
    <table v-else class="data-table session-table">
      <thead>
        <tr>
          <th scope="col" v-text="t('users.sessions.Device')" />
          <th scope="col" class="hide-sm" v-text="t('users.audit.Ip')" />
          <th scope="col" class="hide-sm" v-text="t('users.sessions.Started')" />
          <th scope="col" class="hide-md" v-text="t('users.sessions.Expires')" />
          <th scope="col" class="actions-col"><span class="sr-only" v-text="t('users.sessions.Revoke')" /></th>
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
            </span>
            <span class="cell-sub show-sm" v-text="[s.ip, when(s.createdAt)].filter(Boolean).join(', ')" />
          </td>
          <td class="hide-sm"><span class="value" v-text="s.ip || '–'" /></td>
          <td class="hide-sm"><span class="value" :title="s.createdAt ? formatDateTime(s.createdAt, locale) : ''" v-text="when(s.createdAt) || '–'" /></td>
          <td class="hide-md"><span class="value" :title="s.expiresAt ? formatDateTime(s.expiresAt, locale) : ''" v-text="when(s.expiresAt) || '–'" /></td>
          <td class="actions-col">
            <btn v-if="!s.current" variant="text" @click="revoke(s)">{{ t('users.sessions.Revoke') }}</btn>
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
</template>
