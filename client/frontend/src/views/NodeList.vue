<script setup>
import { ref, reactive, computed, inject, onMounted } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import { normalizeQuery } from '@/utils/serverList'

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
  return nodes.value.filter(n => [n.name, n.publicHost, String(n.publicPort)].join(' ').toLowerCase().indexOf(q) !== -1)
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

    <ul v-if="!nodesLoaded" class="server-collection" aria-busy="true">
      <li v-for="i in 3" :key="i" class="card entity-card is-skeleton">
        <span class="skeleton" style="width: 50%; height: 1.25rem" />
        <span class="skeleton" style="width: 70%" />
      </li>
    </ul>
    <div v-else-if="nodes.length === 0" class="card empty-state">
      <icon name="node" />
      <h2 class="empty-title" v-text="t('nodes.NoNodes')" />
    </div>
    <div v-else-if="filtered.length === 0" class="card empty-state">
      <icon name="no-results" />
      <h2 class="empty-title" v-text="t('common.NoResults')" />
    </div>
    <ul v-else v-hotkey="'l'" class="server-collection" @hotkey="focusList()">
      <li v-for="node in filtered" :key="node.id" class="card entity-card node">
        <div class="entity-head">
          <span class="entity-icon"><icon name="node" /></span>
          <div class="entity-title">
            <router-link :ref="setFirstEntry" class="stretched-link title" :to="{ name: 'NodeView', params: { id: node.id } }">{{ node.name }}</router-link>
            <span v-if="features[node.id] && features[node.id].state === 'online'" class="text-subtle entity-sub">
              {{ t('nodes.features.os.' + features[node.id].os) }} · {{ t('nodes.features.arch.' + features[node.id].arch) }}<template v-if="features[node.id].docker"> · {{ t('env.docker.name') }}</template>
            </span>
          </div>
          <span v-if="!features[node.id] || features[node.id].state === 'loading'" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('common.Loading')" />
          <span v-else-if="features[node.id].state === 'online'" class="badge badge-dot badge-success" v-text="t('nodes.Reachable')" />
          <span v-else class="badge badge-dot badge-error" v-text="t('nodes.Unreachable')" />
        </div>
        <dl class="server-facts">
          <div class="fact">
            <dt><icon name="address" /><span class="sr-only" v-text="t('nodes.PublicHost')" /></dt>
            <dd class="address text-mono"><span class="truncate">{{ address(node) }}</span><copy-button class="above-link" :text="address(node)" /></dd>
          </div>
          <div class="fact">
            <dt><icon name="sftp" /><span class="sr-only" v-text="t('nodes.SftpPort')" /></dt>
            <dd class="text-mono">{{ t('nodes.SftpPort') }}: {{ node.sftpPort }}</dd>
          </div>
        </dl>
      </li>
    </ul>
  </div>
</template>
