<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatCount } from '@/utils/format'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { scopeKey } from '@/utils/users'

// Which servers the user can reach and with what: GET /api/users/:id/servers.
const props = defineProps({
  user: { type: Object, required: true }
})
const { t, te, locale } = useI18n()
const n = v => formatCount(v, locale.value)
const api = inject('api')

const access = ref(null)
const loading = ref(true)
const loadError = ref(false)
const query = ref('')

async function load() {
  loading.value = true
  loadError.value = false
  try {
    access.value = await api.user.getServerAccess(props.user.id)
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

const servers = computed(() => {
  const list = (access.value && access.value.servers) || []
  const q = query.value.trim().toLowerCase()
  if (!q) return list
  return list.filter(s => [s.serverName, s.serverId, s.nodeName].join(' ').toLowerCase().includes(q))
})

function scopeLabel(scope) {
  const key = 'scopes.name.' + scopeKey(scope)
  return te(key) ? t(key) : scope
}

function scopeSummary(s) {
  const scopes = s.scopes || []
  if (scopes.includes('server.admin')) return t('users.servers.FullAccess')
  return scopes.map(scopeLabel).join(', ')
}

onMounted(load)
</script>

<template>
  <div class="stack-sections">
    <div v-if="loadError" class="card inline-card">
      <span class="inline-error"><icon name="offline-alert" />{{ t('users.servers.LoadError') }}</span>
      <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
    </div>

    <template v-else>
      <p v-if="access && access.allServers" class="status-note">
        <icon name="info" />
        <span v-text="access.admin ? t('users.servers.AllServersAdmin') : t('users.servers.AllServersGlobal')" />
      </p>

      <div v-if="access && (access.servers || []).length > 6" class="list-toolbar">
        <label class="search-input">
          <icon name="search" />
          <span class="sr-only" v-text="t('users.servers.Search')" />
          <input v-model="query" type="search" :placeholder="t('users.servers.Search')" />
        </label>
      </div>

      <div class="card table-card">
        <table class="data-table access-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('users.servers.Server')" />
              <th scope="col" class="hide-sm" v-text="t('users.servers.Node')" />
              <th scope="col" v-text="t('users.servers.Permissions')" />
            </tr>
          </thead>
          <tbody v-if="loading" aria-busy="true">
            <tr v-for="i in 3" :key="i">
              <td><span class="skeleton" style="width: 9rem" /></td>
              <td class="hide-sm"><span class="skeleton" style="width: 5rem" /></td>
              <td><span class="skeleton" style="width: 12rem" /></td>
            </tr>
          </tbody>
          <tbody v-else>
            <tr v-for="s in servers" :key="s.serverId" class="access-row">
              <td class="name-cell">
                <router-link class="stretched-link truncate" :to="{ name: 'ServerView', params: { id: s.serverId } }" v-text="s.serverName || s.serverId" />
                <span class="cell-sub" v-text="s.serverId" />
              </td>
              <td class="hide-sm"><span class="truncate" v-text="s.nodeName || '–'" /></td>
              <td class="scope-cell">
                <span class="truncate" :title="scopeSummary(s)" v-text="scopeSummary(s)" />
                <span class="cell-sub" v-text="t('users.servers.ScopeCount', { n: n((s.scopes || []).length) }, (s.scopes || []).length)" />
              </td>
            </tr>
            <tr v-if="servers.length === 0" class="empty-row">
              <td colspan="3" v-text="query ? t('users.NoMatches') : (access && access.allServers ? t('users.servers.NoneListedAll') : t('users.servers.None'))" />
            </tr>
          </tbody>
        </table>
      </div>

      <section v-if="access && (access.globalScopes || []).length" class="card">
        <div class="card-header">
          <h2 class="card-title" v-text="t('users.servers.Global')" />
        </div>
        <p class="scope-list" v-text="access.globalScopes.map(scopeLabel).join(', ')" />
      </section>
    </template>
  </div>
</template>
