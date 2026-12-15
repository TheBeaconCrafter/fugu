<script setup>
import { ref, reactive, computed, inject, onMounted } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import { normalizeQuery } from '@/utils/serverList'
import { nodeDisplayName } from '@/utils/identity'

const { t } = useI18n()
const api = inject('api')
const router = useRouter()
const nodesLoaded = ref(false)
const nodes = ref([])
const features = reactive({})
const query = ref('')
const firstEntry = ref(null)

const filtered = computed(() => {
  const q = normalizeQuery(query.value)
  if (!q) return nodes.value
  return nodes.value.filter(n => [n.nickname, n.name, n.publicHost, String(n.publicPort)].join(' ').toLowerCase().indexOf(q) !== -1)
})

onMounted(async () => {
  try {
    nodes.value = (await api.node.list()) || []
  } finally {
    nodesLoaded.value = true
  }
  // reachability is fetched per node in the background
  nodes.value.forEach(async node => {
    features[node.id] = { state: 'loading' }
    try {
      const f = await api.node.features(node.id)
      features[node.id] = { state: 'online', os: f.os, arch: f.arch, docker: f.features.indexOf('docker') !== -1 }
    } catch {
      features[node.id] = { state: 'offline' }
    }
  })
})

// second line under the name: the technical name when a nickname hides it,
// then "Linux · ARM 64bit · Docker" once the node answered
function systemLine(node) {
  const parts = []
  if (node.nickname && node.name && node.name !== nodeDisplayName(node)) parts.push(node.name)
  const f = features[node.id]
  if (f && f.state === 'online') {
    parts.push(t('nodes.features.os.' + f.os), t('nodes.features.arch.' + f.arch))
    if (f.docker) parts.push(t('env.docker.name'))
  }
  return parts.join(' · ')
}

function address(node) {
  return node.publicHost + ':' + node.publicPort
}

function setFirstEntry(el) {
  if (!firstEntry.value) firstEntry.value = el
}

function focusList() {
  const el = firstEntry.value && (firstEntry.value.$el || firstEntry.value)
  if (el) el.focus()
}
</script>

<template>
  <div class="page nodelist-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('nodes.Nodes')" />
        <p class="page-description" v-text="t('nodes.ListDescription')" />
      </div>
      <div class="page-actions">
        <btn v-if="$api.auth.hasScope('nodes.create')" v-hotkey="'c'" color="primary" @click="router.push({ name: 'NodeCreate' })"><icon name="plus" />{{ t('nodes.Add') }}</btn>
      </div>
    </div>

    <div v-if="nodes.length > 5" class="list-toolbar" role="search">
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('nodes.SearchPlaceholder')" />
        <input v-model="query" type="search" :placeholder="t('nodes.SearchPlaceholder')" @keydown.escape="query = ''" />
      </label>
    </div>

    <div v-if="!nodesLoaded" class="card table-card" aria-busy="true">
      <table class="data-table node-table">
        <tbody>
          <tr v-for="i in 3" :key="i">
            <td><span class="skeleton" style="width: 40%" /></td>
            <td><span class="skeleton" style="width: 4rem" /></td>
            <td class="hide-sm"><span class="skeleton" style="width: 60%" /></td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-else-if="nodes.length === 0" class="card empty-state">
      <icon name="node" />
      <h2 class="empty-title" v-text="t('nodes.NoNodes')" />
      <btn v-if="$api.auth.hasScope('nodes.create')" color="primary" @click="router.push({ name: 'NodeCreate' })"><icon name="plus" />{{ t('nodes.Add') }}</btn>
    </div>
    <div v-else-if="filtered.length === 0" class="card empty-state">
      <icon name="no-results" />
      <h2 class="empty-title" v-text="t('common.NoResults')" />
    </div>
    <div v-else class="card table-card">
      <table v-hotkey="'l'" class="data-table node-table" @hotkey="focusList()">
        <thead>
          <tr>
            <th scope="col" v-text="t('common.Name')" />
            <th scope="col" v-text="t('nodes.Status')" />
            <th scope="col" class="hide-sm" v-text="t('nodes.Address')" />
            <th scope="col" class="hide-sm num" v-text="t('nodes.SftpPort')" />
            <th scope="col" class="chevron-col"><span class="sr-only" v-text="t('nodes.Edit')" /></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="node in filtered" :key="node.id" class="node-row">
            <td class="node-name-cell">
              <div class="node-name-line">
                <router-link :ref="setFirstEntry" class="node-name stretched-link" :to="{ name: 'NodeView', params: { id: node.id } }" :title="nodeDisplayName(node)">{{ nodeDisplayName(node) }}</router-link>
                <span v-if="node.isLocal" class="badge" v-text="t('nodes.Local')" />
              </div>
              <span class="node-system" :title="systemLine(node)">{{ systemLine(node) || '-' }}</span>
            </td>
            <td class="status-cell">
              <span v-if="!features[node.id] || features[node.id].state === 'loading'" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('nodes.Checking')" />
              <span v-else-if="features[node.id].state === 'online'" class="badge badge-dot badge-success" :title="t('nodes.Reachable')" v-text="t('common.Online')" />
              <span v-else class="badge badge-dot badge-error" :title="t('nodes.Unreachable')" v-text="t('common.Offline')" />
            </td>
            <td class="hide-sm">
              <span class="address"><span class="truncate">{{ address(node) }}</span><copy-button class="above-link" :text="address(node)" /></span>
            </td>
            <td class="hide-sm num">{{ node.sftpPort }}</td>
            <td class="chevron-col"><icon name="chevron-right" /></td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
