<script setup>
import { ref, reactive, computed, watch, inject, onMounted, onUnmounted, nextTick } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import StatusPill from '@/components/server/StatusPill.vue'
import { clamp, formatBytes, formatDateTime, formatPercent, formatRelativeTime, serverAddress } from '@/utils/format'
import { countByStatus, filterServers, meterLevel, nodesOf, STATUS_FILTERS, temporaryBadge } from '@/utils/serverList'
import { durationText } from '@/utils/networkTemporary'
import { debounce } from '@/utils/timing'
import { nodeDisplayName, serverRouteId } from '@/utils/identity'

const api = inject('api')
const { t, locale } = useI18n()
const router = useRouter()

const VIEW_KEY = 'fugu.serverList.view'
const STATUS_INTERVAL = 30 * 1000
const STATS_INTERVAL = 10 * 1000

const servers = ref([])
const stats = reactive({})
const statsDenied = new Set()
const loading = ref(true)
const allServersLoaded = ref(false)
const loadError = ref(false)
const sentinel = ref(null)
const searchInput = ref(null)
const firstEntry = ref(null)

const query = ref('')
// query actually sent to the api (debounced); '' = no name filter
const apiQuery = ref('')
const status = ref('all')
const node = ref('all')
const view = ref(localStorage.getItem(VIEW_KEY) === 'table' ? 'table' : 'grid')

let lastPage = 0

// the "temporary" mark of servers the network screen tears down
function temporary(server) {
  const b = temporaryBadge(server)
  if (!b) return null
  const params = {
    when: b.expiresAt ? formatRelativeTime(b.expiresAt, locale.value) : '',
    time: b.emptyMinutes ? durationText(b.emptyMinutes, locale.value) : ''
  }
  const title = []
  if (b.key === 'servers.TemporaryPaused') title.push(t('servers.TemporaryDeletePaused'))
  else if (b.expiresAt) {
    title.push(t('servers.TemporaryDeletedIn', params), formatDateTime(b.expiresAt, locale.value))
    if (b.emptyMinutes) title.push(t('servers.TemporaryOrEmpty', params))
  } else if (b.emptyMinutes) title.push(t('servers.TemporaryDeletedWhenEmpty', params))
  return { text: t(b.key, params), title: title.join(' · '), soon: b.soon }
}
let loadingPage = false
let generation = 0
let statusTimer = null
let statsTimer = null
let observer = null

const canControl = computed(() => ({
  start: api.auth.hasScope('server.start'),
  stop: api.auth.hasScope('server.stop')
}))

const filtered = computed(() => filterServers(servers.value, { query: query.value, status: status.value, node: node.value }))
const counts = computed(() => countByStatus(servers.value))
const nodes = computed(() => nodesOf(servers.value))
const hasFilters = computed(() => query.value !== '' || status.value !== 'all' || node.value !== 'all')

watch(view, v => localStorage.setItem(VIEW_KEY, v))

// background requests must not raise error toasts every few seconds
const silent = { onError: () => ({ data: null }) }

async function fetchStatus(server) {
  if (!server.canGetStatus) return
  const res = await api.get(`/api/servers/${server.id}/status`, undefined, undefined, silent)
  const data = res && res.data
  if (!data) {
    server.online = undefined
  } else if (data.installing) {
    server.online = 'installing'
  } else {
    server.online = data.running ? 'online' : 'offline'
  }
}

async function fetchStats(server) {
  if (server.online !== 'online' || statsDenied.has(server.id)) {
    delete stats[server.id]
    return
  }
  const res = await api.get(`/api/servers/${server.id}/stats`, undefined, undefined, {
    onError: (e) => {
      if (e && e.response && e.response.status === 403) statsDenied.add(server.id)
      return { data: null }
    }
  })
  if (res && res.data && Number.isFinite(res.data.cpu)) {
    stats[server.id] = { cpu: res.data.cpu, memory: res.data.memory }
  } else {
    delete stats[server.id]
  }
}

function pageVisible() {
  return typeof document === 'undefined' || document.visibilityState !== 'hidden'
}

async function refreshStatus(list = servers.value) {
  if (!pageVisible()) return
  await Promise.all(list.map(fetchStatus))
  refreshStats(list)
}

function refreshStats(list = servers.value) {
  if (!pageVisible()) return
  list.forEach(fetchStats)
}

async function loadPage(page = 1) {
  if (loadingPage) return
  loadingPage = true
  const gen = generation
  try {
    const data = await api.server.list(page, undefined, apiQuery.value || undefined)
    if (gen !== generation) return
    const added = data.servers.map(s => ({ ...s, online: s.canGetStatus ? 'loading' : undefined }))
    servers.value.push(...added)
    lastPage = data.paging.page
    allServersLoaded.value = data.paging.page * data.paging.pageSize >= (data.paging.total || 0)
    loadError.value = false
    // reactive proxies of the added servers, so status updates re-render
    refreshStatus(servers.value.slice(servers.value.length - added.length))
  } catch {
    if (gen === generation) loadError.value = true
  } finally {
    if (gen === generation) {
      loading.value = false
      loadingPage = false
      nextTick(maybeLoadMore)
    }
  }
}

function maybeLoadMore() {
  if (allServersLoaded.value || loadingPage || loadError.value || !sentinel.value) return
  const rect = sentinel.value.getBoundingClientRect()
  if (rect.top < window.innerHeight + 200) loadPage(lastPage + 1)
}

function reload() {
  generation++
  loadingPage = false
  lastPage = 0
  servers.value = []
  allServersLoaded.value = false
  loading.value = true
  loadPage(1)
}

// search: filter the loaded servers instantly; when not everything is loaded
// also ask the api (which only searches by name) after the user paused typing
const syncApiQuery = debounce((q) => {
  const next = allServersLoaded.value && apiQuery.value === '' ? '' : q.trim()
  if (next !== apiQuery.value) {
    apiQuery.value = next
    reload()
  }
}, 300)

watch(query, q => syncApiQuery(q))

function clearFilters() {
  query.value = ''
  status.value = 'all'
  node.value = 'all'
}

function serverRoute(server, hash) {
  return { name: 'ServerView', params: { id: serverRouteId(server) }, hash }
}

async function action(server, name) {
  await api.server.action(server.id, name)
  server.online = 'loading'
  setTimeout(() => fetchStatus(server).then(() => fetchStats(server)), 1500)
}

function cpuPercent(server) {
  const s = stats[server.id]
  return s ? s.cpu : 0
}

function setFirstEntry(el) {
  if (!firstEntry.value) firstEntry.value = el
}

function focusList() {
  const el = firstEntry.value && (firstEntry.value.$el || firstEntry.value)
  if (el) el.focus()
}

function onVisibility() {
  if (pageVisible()) refreshStatus()
}

onMounted(() => {
  loadPage(1)
  statusTimer = setInterval(() => refreshStatus(), STATUS_INTERVAL)
  statsTimer = setInterval(() => refreshStats(), STATS_INTERVAL)
  document.addEventListener('visibilitychange', onVisibility)
  if ('IntersectionObserver' in window) {
    observer = new IntersectionObserver(entries => {
      if (entries.some(e => e.isIntersecting)) maybeLoadMore()
    }, { rootMargin: '200px' })
    watch(sentinel, (el, old) => {
      if (old) observer.unobserve(old)
      if (el) observer.observe(el)
    }, { immediate: true })
  } else {
    window.addEventListener('scroll', maybeLoadMore, { passive: true })
  }
})

onUnmounted(() => {
  clearInterval(statusTimer)
  clearInterval(statsTimer)
  syncApiQuery.cancel()
  document.removeEventListener('visibilitychange', onVisibility)
  window.removeEventListener('scroll', maybeLoadMore)
  if (observer) observer.disconnect()
})
</script>

<template>
  <div class="page server-list-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('servers.Servers')" />
      </div>
      <div class="page-actions">
        <btn v-if="$api.auth.hasScope('server.create')" v-hotkey="'c'" color="primary" @click="router.push({ name: 'ServerCreate' })">
          <icon name="plus" />{{ t('servers.Add') }}
        </btn>
      </div>
    </div>

    <div class="list-toolbar" role="search">
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('servers.SearchPlaceholder')" />
        <input ref="searchInput" v-model="query" v-hotkey="'f'" type="search" :placeholder="t('servers.SearchPlaceholder')" @hotkey="searchInput.focus()" @keydown.escape="query = ''" />
      </label>
      <div class="segmented" role="radiogroup" :aria-label="t('servers.Status')">
        <button
          v-for="s in STATUS_FILTERS"
          :key="s"
          type="button"
          role="radio"
          :aria-checked="status === s"
          :class="['segment', status === s ? 'active' : '']"
          @click="status = s"
        >
          <span v-text="s === 'all' ? t('servers.FilterAll') : t('common.' + s.charAt(0).toUpperCase() + s.slice(1))" />
          <span class="segment-count" v-text="counts[s]" />
        </button>
      </div>
      <label v-if="nodes.length > 1" class="select-input">
        <icon name="node" />
        <span class="sr-only" v-text="t('servers.Node')" />
        <select v-model="node">
          <option value="all" v-text="t('servers.AllNodes')" />
          <option v-for="n in nodes" :key="n.key" :value="n.key" v-text="n.name" />
        </select>
      </label>
      <div class="view-toggle" role="group" :aria-label="t('servers.View')">
        <button type="button" :class="['icon-toggle', view === 'grid' ? 'active' : '']" :aria-pressed="view === 'grid'" :aria-label="t('servers.ViewGrid')" :data-tooltip="t('servers.ViewGrid')" @click="view = 'grid'"><icon name="view-grid" /></button>
        <button type="button" :class="['icon-toggle', view === 'table' ? 'active' : '']" :aria-pressed="view === 'table'" :aria-label="t('servers.ViewTable')" :data-tooltip="t('servers.ViewTable')" @click="view = 'table'"><icon name="view-list" /></button>
      </div>
    </div>

    <!-- first load: skeletons in the final geometry -->
    <ul v-if="loading && servers.length === 0" class="server-grid" aria-busy="true">
      <li v-for="i in 6" :key="i" class="server-tile is-skeleton">
        <span class="skeleton skeleton-banner" />
        <div class="server-tile-body">
          <span class="skeleton" style="width: 55%" />
          <span class="skeleton" style="width: 35%" />
        </div>
      </li>
    </ul>

    <div v-else-if="loadError && !servers.length" class="card inline-empty" role="alert">
      <icon name="offline-alert" />
      <span v-text="t('servers.LoadFailed')" />
      <btn variant="text" @click="reload()"><icon name="reload" />{{ t('servers.Retry') }}</btn>
    </div>

    <!-- nothing at all -->
    <div v-else-if="servers.length === 0 && !hasFilters && apiQuery === ''" class="card empty-state">
      <icon name="empty-servers" />
      <h2 class="empty-title" v-text="t('servers.NoServers')" />
      <p v-text="$api.auth.hasScope('server.create') ? t('servers.NoServersCreateHint') : t('servers.NoServersHint')" />
    </div>

    <!-- filters exclude everything -->
    <div v-else-if="filtered.length === 0 && !loading" class="card empty-state">
      <icon name="no-results" />
      <h2 class="empty-title" v-text="t('servers.NoMatches')" />
      <btn variant="text" @click="clearFilters()"><icon name="close" />{{ t('servers.ClearFilters') }}</btn>
    </div>

    <template v-else>
      <!-- grid of tiles -->
      <ul v-if="view === 'grid'" v-hotkey="'l'" class="server-grid" @hotkey="focusList()">
        <li v-for="server in filtered" :key="server.id" class="server-tile" :data-online="server.online">
          <router-link :ref="setFirstEntry" class="server-tile-link stretched-link" :title="[server.name, server.type, nodeDisplayName(server.node)].filter(Boolean).join(' · ')" :to="serverRoute(server)">
            <game-banner :server="server">
              <status-pill v-if="server.canGetStatus" class="banner-status" :status="server.online" />
              <div class="server-tile-title">
                <span class="server-tile-name">{{ server.name }}</span>
                <span class="server-tile-type">
                  {{ server.type }}<template v-if="nodeDisplayName(server.node)"> · <span class="sr-only">{{ t('servers.Node') }} </span>{{ nodeDisplayName(server.node) }}</template>
                </span>
              </div>
            </game-banner>
          </router-link>
          <div class="server-tile-body">
            <div class="server-tile-facts">
              <span class="address">
                <span class="sr-only" v-text="t('servers.Address')" />
                <span class="truncate">{{ serverAddress(server) }}</span>
                <copy-button class="above-link" :text="serverAddress(server)" :label="t('servers.CopyAddress')" />
              </span>
              <span v-if="temporary(server)" :class="['badge', 'server-temp', temporary(server).soon ? 'badge-warning' : '']" :title="temporary(server).title">
                <icon name="step-wait" /><span class="truncate">{{ temporary(server).text }}</span>
              </span>
              <dl v-if="stats[server.id] && server.online === 'online'" class="usage-inline">
                <div>
                  <dt v-text="t('servers.CPU')" />
                  <dd>{{ formatPercent(cpuPercent(server), locale) }}</dd>
                </div>
                <div>
                  <dt v-text="t('servers.Memory')" />
                  <dd>{{ formatBytes(stats[server.id].memory, locale, 1) }}</dd>
                </div>
              </dl>
            </div>
            <div class="server-row-actions above-link">
              <btn v-if="canControl.start && server.online === 'offline'" variant="icon" class="quick-start" :tooltip="t('servers.Start')" @click="action(server, 'start')"><icon name="play" /><span class="sr-only" v-text="t('servers.Start')" /></btn>
              <btn v-if="canControl.stop && server.online === 'online'" variant="icon" class="quick-stop" :tooltip="t('servers.Stop')" @click="action(server, 'stop')"><icon name="stop" /><span class="sr-only" v-text="t('servers.Stop')" /></btn>
              <router-link class="button icon quick-console" :to="serverRoute(server, '#console')" :data-tooltip="t('servers.OpenConsole')" :aria-label="t('servers.OpenConsole')"><icon name="console" /></router-link>
            </div>
          </div>
        </li>
      </ul>

      <!-- table -->
      <div v-else class="card table-card">
        <table v-hotkey="'l'" class="data-table server-table" @hotkey="focusList()">
          <thead>
            <tr>
              <th scope="col" v-text="t('common.Name')" />
              <th scope="col" v-text="t('servers.Status')" />
              <th scope="col" class="hide-sm" v-text="t('servers.Address')" />
              <th scope="col" class="hide-sm" v-text="t('servers.Node')" />
              <th scope="col" class="hide-md num" v-text="t('servers.CPU')" />
              <th scope="col" class="hide-md num" v-text="t('servers.Memory')" />
              <th scope="col" class="actions-col"><span class="sr-only" v-text="t('servers.Actions')" /></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="server in filtered" :key="server.id" :data-online="server.online">
              <td class="name-cell">
                <div class="server-name-wrap">
                  <game-banner :server="server" size="thumb" aria-hidden="true" />
                  <div class="server-name-text">
                    <router-link :ref="setFirstEntry" :to="serverRoute(server)" :title="server.name">{{ server.name }}</router-link>
                    <span class="text-subtle">{{ server.type }}</span>
                    <span v-if="temporary(server)" :class="['badge', 'server-temp', temporary(server).soon ? 'badge-warning' : '']" :title="temporary(server).title">
                      <icon name="step-wait" /><span class="truncate">{{ temporary(server).text }}</span>
                    </span>
                  </div>
                </div>
              </td>
              <td class="status-cell"><status-pill v-if="server.canGetStatus" :status="server.online" /></td>
              <td class="hide-sm">
                <span class="address"><span class="truncate">{{ serverAddress(server) }}</span><copy-button :text="serverAddress(server)" :label="t('servers.CopyAddress')" /></span>
              </td>
              <td class="hide-sm"><span class="truncate node-cell" :title="nodeDisplayName(server.node)">{{ nodeDisplayName(server.node) }}</span></td>
              <td class="hide-md num usage-cell">
                <span v-if="stats[server.id]" class="usage-cell-inner">
                  <span class="value">{{ formatPercent(cpuPercent(server), locale) }}</span>
                  <span :class="['meter', meterLevel(cpuPercent(server))]" role="meter" :aria-label="t('servers.CPU')" :aria-valuenow="Math.round(clamp(cpuPercent(server), 0, 100))" aria-valuemin="0" aria-valuemax="100" :style="{ '--value': clamp(cpuPercent(server), 0, 100) + '%' }"><span class="meter-fill" style="display: block" /></span>
                </span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="hide-md num">
                <span v-if="stats[server.id]" class="value">{{ formatBytes(stats[server.id].memory, locale, 1) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="actions-col">
                <div class="server-row-actions">
                  <btn v-if="canControl.start && server.online === 'offline'" variant="icon" class="quick-start" :tooltip="t('servers.Start')" @click="action(server, 'start')"><icon name="play" /><span class="sr-only" v-text="t('servers.Start')" /></btn>
                  <btn v-if="canControl.stop && server.online === 'online'" variant="icon" class="quick-stop" :tooltip="t('servers.Stop')" @click="action(server, 'stop')"><icon name="stop" /><span class="sr-only" v-text="t('servers.Stop')" /></btn>
                  <router-link class="button icon" :to="serverRoute(server, '#console')" :data-tooltip="t('servers.OpenConsole')" :aria-label="t('servers.OpenConsole')"><icon name="console" /></router-link>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <div v-if="loadError && servers.length" class="card inline-empty" role="alert">
      <icon name="offline-alert" />
      <span v-text="t('servers.LoadFailed')" />
      <btn variant="text" @click="loadPage(lastPage + 1)"><icon name="reload" />{{ t('servers.Retry') }}</btn>
    </div>
    <div v-else-if="!allServersLoaded && servers.length > 0" ref="sentinel" class="list-sentinel" aria-hidden="true">
      <span class="skeleton" />
    </div>
  </div>
</template>
