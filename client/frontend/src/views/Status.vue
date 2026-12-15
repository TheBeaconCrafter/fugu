<script setup>
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Sparkline from '@/components/server/Sparkline.vue'
import { formatBytes, formatCount, formatRelativeTime } from '@/utils/format'
import { meterLevel } from '@/utils/serverList'
import {
  STATE_FILTERS,
  attentionItems,
  createVisibleInterval,
  filterStatusServers,
  formatDuration,
  isHighCpu,
  nextSort,
  nodeUsage,
  recordHistory,
  secondsSince,
  sortStatusServers,
  statusNodeName
} from '@/utils/status'

// Fugu installation status page (docs/features/status.md). One request to /api/status; the panel asks
// every node once and caches the result for a few seconds. Refreshes every 15 s while the tab is visible;
// the sparklines are the samples of this visit, kept in memory only.
const REFRESH_INTERVAL = 15000
const ROW_LIMIT = 8

const { t, locale } = useI18n()
const api = inject('api')

const status = ref(null)
const history = ref(recordHistory(undefined, null))
const loading = ref(true)
const refreshing = ref(false)
const failed = ref(false)
const receivedAt = ref(0)
const now = ref(Date.now())
const query = ref('')
const stateFilter = ref('running')
const sort = ref({ key: 'cpu', dir: 'desc' })
const showAll = ref(false)

let stopPolling = null
let clock = null
let requestId = 0

async function load() {
  const id = ++requestId
  refreshing.value = true
  try {
    const data = await api.status.get()
    if (id !== requestId) return
    status.value = data
    history.value = recordHistory(history.value, data)
    receivedAt.value = Date.now()
    failed.value = false
  } catch {
    if (id === requestId) failed.value = true
  } finally {
    if (id === requestId) {
      loading.value = false
      refreshing.value = false
      now.value = Date.now()
    }
  }
}

onMounted(() => {
  load()
  stopPolling = createVisibleInterval(load, REFRESH_INTERVAL)
  // only drives the relative times ("updated 10 seconds ago", uptimes)
  clock = setInterval(() => {
    if (document.visibilityState !== 'hidden') now.value = Date.now()
  }, 5000)
})

onUnmounted(() => {
  if (stopPolling) stopPolling()
  clearInterval(clock)
  requestId++
})

const nodes = computed(() => (status.value && status.value.nodes) || [])
const servers = computed(() => (status.value && status.value.servers) || [])
const totals = computed(() => (status.value && status.value.totals) || {})
const nodesById = computed(() => Object.fromEntries(nodes.value.map(n => [n.id, n])))
const attention = computed(() => attentionItems(status.value))
const localNode = computed(() => nodes.value.find(n => n.isLocal && n.host))

const stateCounts = computed(() => {
  const c = {}
  for (const f of STATE_FILTERS) c[f] = filterStatusServers(servers.value, { state: f }).length
  return c
})

const allRows = computed(() => sortStatusServers(
  filterStatusServers(servers.value, { query: query.value, state: stateFilter.value }, nodesById.value),
  sort.value.key, sort.value.dir, nodesById.value, now.value
))
const rows = computed(() => (showAll.value || query.value) ? allRows.value : allRows.value.slice(0, ROW_LIMIT))

const updatedLabel = computed(() => receivedAt.value ? formatRelativeTime(receivedAt.value, locale.value, now.value) : '')

const metaLine = computed(() => {
  if (!status.value) return ''
  const tt = totals.value
  const parts = [
    t('status.meta.Panel', { version: status.value.panel.version, uptime: formatDuration(secondsSince(status.value.panel.startedAt, now.value)) }),
    t('status.meta.Users', { count: tt.users }, tt.users)
  ]
  if (tt.activeBackups) parts.push(t('status.meta.Backups', { count: tt.activeBackups }, tt.activeBackups))
  if (tt.activeAutomationRuns) parts.push(t('status.meta.Automations', { count: tt.activeAutomationRuns }, tt.activeAutomationRuns))
  return parts.join(' · ')
})

const SERVER_COLUMNS = [
  { key: 'name', label: 'status.servers.Name' },
  { key: 'node', label: 'status.servers.Node', cls: 'hide-sm' },
  { key: 'cpu', label: 'status.servers.CPU', cls: 'num' },
  { key: 'memory', label: 'status.servers.Memory', cls: 'num hide-sm' },
  { key: 'players', label: 'status.servers.Players', cls: 'num' },
  { key: 'uptime', label: 'status.servers.Uptime', cls: 'num hide-md' }
]

function setFilter(f) {
  stateFilter.value = f
  showAll.value = false
  sort.value = f === 'problems' ? { key: 'state', dir: 'asc' } : f === 'all' ? { key: 'name', dir: 'asc' } : { key: 'cpu', dir: 'desc' }
}

function sortBy(key) {
  sort.value = nextSort(sort.value, key)
}

function ariaSort(key) {
  if (sort.value.key !== key) return 'none'
  return sort.value.dir === 'asc' ? 'ascending' : 'descending'
}

function pct(value) {
  return Math.round(value) + '%'
}

function bytes(value) {
  return formatBytes(value, locale.value, 1)
}

function nodeSystem(node) {
  const parts = []
  if (node.version) parts.push(node.version)
  if (node.os) parts.push(t('nodes.features.os.' + node.os))
  if (node.arch) parts.push(t('nodes.features.arch.' + node.arch))
  return parts.join(' · ')
}

function attentionText(item) {
  const value = item.value !== undefined ? pct(item.value) : ''
  return t('status.attention.' + item.kind, { detail: item.detail, value })
}

function attentionRoute(item) {
  if (item.serverId) return { name: 'ServerView', params: { id: item.serverId } }
  return { name: 'NodeView', params: { id: item.nodeId } }
}

function serverUptime(server) {
  return server.state === 'running' ? formatDuration(secondsSince(server.startedAt, now.value)) : ''
}

function nodeName(id) {
  return statusNodeName(nodesById.value[id])
}

const hasValue = v => v !== undefined && v !== null
</script>

<template>
  <div class="page status-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('status.Status')" />
        <p v-if="status" class="page-description status-meta-line" v-text="metaLine" />
      </div>
      <div class="page-actions status-refresh">
        <span v-if="status" :class="['status-updated', failed ? 'is-failed' : '']" v-text="failed ? t('status.RefreshFailed', { time: updatedLabel }) : t('status.Updated', { time: updatedLabel })" />
        <btn variant="icon" :tooltip="t('status.Refresh')" :disabled="refreshing" @click="load()">
          <icon name="reload" :spin="refreshing" /><span class="sr-only" v-text="t('status.Refresh')" />
        </btn>
      </div>
    </div>

    <div v-if="loading" class="status-strip" aria-busy="true">
      <div v-for="i in 4" :key="i" class="strip-cell"><span class="skeleton" style="width: 5rem" /><span class="skeleton" style="width: 3rem; height: 1.25rem" /></div>
    </div>

    <div v-else-if="!status" class="card empty-state">
      <icon name="status" />
      <h2 class="empty-title" v-text="t('status.LoadFailed')" />
      <btn @click="load()" v-text="t('status.Retry')" />
    </div>

    <template v-else>
      <!-- the first answers: is everything up, how busy is it -->
      <dl class="status-strip">
        <div class="strip-cell">
          <dt v-text="t('status.strip.Servers')" />
          <dd><span class="strip-value">{{ totals.running }}</span><span class="strip-of">/ {{ totals.servers }}</span></dd>
        </div>
        <div class="strip-cell">
          <dt v-text="t('status.strip.Nodes')" />
          <dd><span :class="['strip-value', totals.nodesOnline < totals.nodes ? 'is-error' : '']">{{ totals.nodesOnline }}</span><span class="strip-of">/ {{ totals.nodes }}</span></dd>
        </div>
        <div class="strip-cell">
          <dt v-text="t('status.strip.Players')" />
          <dd>
            <span v-if="totals.playersKnown" class="strip-value">{{ formatCount(totals.playersOnline, locale) }}</span>
            <span v-else class="strip-value is-muted" :title="t('status.strip.PlayersUnknown')">-</span>
            <sparkline v-if="history.players.length > 1" class="strip-spark" :values="history.players" />
          </dd>
        </div>
        <div v-if="localNode" class="strip-cell">
          <dt v-text="t('status.strip.PanelHost')" />
          <dd>
            <span class="strip-value">{{ pct(nodeUsage(localNode).cpu) }}</span>
            <span class="strip-unit" v-text="t('status.strip.Cpu')" />
            <template v-if="nodeUsage(localNode).memory !== null">
              <span class="strip-value strip-value-sm">{{ pct(nodeUsage(localNode).memory) }}</span>
              <span class="strip-unit" v-text="t('status.strip.Memory')" />
            </template>
          </dd>
        </div>
      </dl>

      <!-- only when something is wrong -->
      <section v-if="attention.length" class="status-attention" aria-labelledby="status-attention-title">
        <h2 id="status-attention-title" class="status-heading">{{ t('status.attention.Title') }} <span class="status-heading-count">{{ attention.length }}</span></h2>
        <ul class="attention-list card">
          <li v-for="item in attention" :key="item.id" :class="['attention-item', 'is-' + item.severity]">
            <icon :name="item.severity === 'error' ? 'offline-alert' : 'info'" class="attention-icon" />
            <router-link :to="attentionRoute(item)" class="attention-name">{{ item.name }}</router-link>
            <span class="attention-text" :title="attentionText(item)">{{ attentionText(item) }}</span>
          </li>
        </ul>
      </section>

      <section class="status-block" aria-labelledby="status-nodes-title">
        <h2 id="status-nodes-title" class="status-heading">{{ t('status.nodes.Title') }} <span class="status-heading-count">{{ nodes.length }}</span></h2>
        <div class="card table-card">
          <table class="data-table status-table status-node-table">
            <thead>
              <tr>
                <th scope="col" v-text="t('status.nodes.Node')" />
                <th scope="col" class="metric-col" v-text="t('status.nodes.CPU')" />
                <th scope="col" class="metric-col hide-sm" v-text="t('status.nodes.Memory')" />
                <th scope="col" class="metric-col hide-md" v-text="t('status.nodes.Disk')" />
                <th scope="col" class="num" v-text="t('status.nodes.Servers')" />
                <th scope="col" class="num hide-sm" v-text="t('status.nodes.Players')" />
              </tr>
            </thead>
            <tbody>
              <tr v-if="nodes.length === 0" class="empty-row"><td colspan="6" v-text="t('status.nodes.NoNodes')" /></tr>
              <tr v-for="node in nodes" :key="node.id" :data-state="node.state">
                <td class="node-cell">
                  <span class="name-line">
                    <router-link :to="{ name: 'NodeView', params: { id: node.id } }" class="truncate" :title="nodeSystem(node) || statusNodeName(node)">{{ statusNodeName(node) }}</router-link>
                    <span v-if="node.isLocal" class="badge" v-text="t('nodes.Local')" />
                    <span v-if="node.state !== 'online'" :class="['state-word', 'is-' + node.state]" v-text="t('status.nodes.states.' + node.state)" />
                    <span v-if="!node.host" class="node-note" :title="node.state === 'limited' ? t('status.nodes.LimitedHint') : node.error">{{ node.state === 'limited' ? nodeSystem(node) : node.error }}</span>
                  </span>
                </td>
                <template v-if="node.host">
                  <td class="metric-col">
                    <span class="inline-metric" :title="t('status.nodes.Cores', { count: node.host.cpuCores }, node.host.cpuCores) + ' · ' + t('status.nodes.Load', { load: node.host.load1.toFixed(2) })">
                      <sparkline class="metric-spark" :values="history.nodes[node.id] || [nodeUsage(node).cpu]" :suggested-max="100" />
                      <span class="metric-value">{{ pct(nodeUsage(node).cpu) }}</span>
                    </span>
                  </td>
                  <td class="metric-col hide-sm">
                    <span v-if="nodeUsage(node).memory !== null" class="inline-metric" :title="bytes(node.host.memoryUsed) + ' / ' + bytes(node.host.memoryTotal)">
                      <span :class="['meter', meterLevel(nodeUsage(node).memory)]" aria-hidden="true" :style="{ '--value': nodeUsage(node).memory + '%' }"><span class="meter-fill" style="display: block" /></span>
                      <span class="metric-value">{{ pct(nodeUsage(node).memory) }}</span>
                    </span>
                  </td>
                  <td class="metric-col hide-md">
                    <span v-if="nodeUsage(node).disk !== null" class="inline-metric" :title="bytes(node.host.diskUsed) + ' / ' + bytes(node.host.diskTotal)">
                      <span :class="['meter', meterLevel(nodeUsage(node).disk)]" aria-hidden="true" :style="{ '--value': nodeUsage(node).disk + '%' }"><span class="meter-fill" style="display: block" /></span>
                      <span class="metric-value">{{ pct(nodeUsage(node).disk) }}</span>
                    </span>
                  </td>
                </template>
                <template v-else>
                  <td class="metric-col"><span class="text-subtle">-</span></td>
                  <td class="metric-col hide-sm"><span class="text-subtle">-</span></td>
                  <td class="metric-col hide-md"><span class="text-subtle">-</span></td>
                </template>
                <td class="num"><span class="metric-value">{{ node.running }}</span><span class="text-subtle"> / {{ node.servers }}</span></td>
                <td class="num hide-sm"><span v-if="node.state === 'online'" class="metric-value">{{ formatCount(node.players, locale) }}</span><span v-else class="text-subtle">-</span></td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section class="status-block" aria-labelledby="status-servers-title">
        <div class="status-block-head">
          <h2 id="status-servers-title" class="status-heading" v-text="t('status.servers.Title')" />
          <div class="segmented" role="radiogroup" :aria-label="t('status.servers.Show')">
            <button
              v-for="f in STATE_FILTERS"
              :key="f"
              type="button"
              role="radio"
              :aria-checked="stateFilter === f"
              :class="['segment', stateFilter === f ? 'active' : '']"
              @click="setFilter(f)"
            >
              <span v-text="t('status.servers.filters.' + f)" />
              <span class="segment-count" v-text="stateCounts[f]" />
            </button>
          </div>
          <label class="search-input status-search">
            <icon name="search" />
            <span class="sr-only" v-text="t('status.servers.Search')" />
            <input v-model="query" type="search" :placeholder="t('status.servers.Search')" @keydown.escape="query = ''" />
          </label>
        </div>
        <div class="card table-card">
          <table class="data-table status-table status-server-table">
            <thead>
              <tr>
                <th v-for="c in SERVER_COLUMNS" :key="c.key" scope="col" :class="c.cls" :aria-sort="ariaSort(c.key)">
                  <button type="button" :class="['sort-button', sort.key === c.key ? 'is-sorted' : '']" :title="t('status.servers.SortBy', { column: t(c.label) })" @click="sortBy(c.key)">{{ t(c.label) }}<icon v-if="sort.key === c.key" :name="sort.dir === 'asc' ? 'sort-asc' : 'sort-desc'" /></button>
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="rows.length === 0" class="empty-row"><td :colspan="SERVER_COLUMNS.length" v-text="servers.length === 0 ? t('status.servers.NoServers') : (query ? t('status.servers.NoMatch.all') : t('status.servers.NoMatch.' + stateFilter))" /></tr>
              <tr v-for="server in rows" :key="server.id" :data-state="server.state">
                <td class="server-cell">
                  <span class="name-line">
                    <router-link :to="{ name: 'ServerView', params: { id: server.id } }" class="truncate" :title="server.name + ' · ' + server.type">{{ server.name }}</router-link>
                    <span v-if="server.state !== 'running'" :class="['state-word', 'is-' + server.state]" :title="server.state === 'unknown' ? t('status.servers.UnknownHint') : undefined" v-text="t('status.servers.states.' + server.state)" />
                    <icon v-if="server.backingUp" name="backup" class="backup-mark" :title="t('status.servers.BackingUp')" />
                  </span>
                </td>
                <td class="hide-sm"><span class="truncate node-name">{{ nodeName(server.nodeId) }}</span></td>
                <td class="num">
                  <span v-if="hasValue(server.cpu)" :class="['inline-metric', 'is-end', isHighCpu(server) ? 'is-hot' : '']">
                    <span :class="['meter', meterLevel(Math.min(server.cpu, 100))]" aria-hidden="true" :style="{ '--value': Math.min(server.cpu, 100) + '%' }"><span class="meter-fill" style="display: block" /></span>
                    <span class="metric-value">{{ pct(server.cpu) }}</span>
                  </span>
                  <span v-else class="text-subtle">-</span>
                </td>
                <td class="num hide-sm">
                  <span v-if="hasValue(server.memory)" class="metric-value">{{ bytes(server.memory) }}</span>
                  <span v-else class="text-subtle">-</span>
                </td>
                <td class="num">
                  <span v-if="hasValue(server.players)" class="metric-value">{{ formatCount(server.players, locale) }}<span v-if="server.maxPlayers" class="text-subtle"> / {{ formatCount(server.maxPlayers, locale) }}</span></span>
                  <span v-else class="text-subtle">-</span>
                </td>
                <td class="num hide-md">
                  <span v-if="serverUptime(server)" class="metric-value">{{ serverUptime(server) }}</span>
                  <span v-else class="text-subtle">-</span>
                </td>
              </tr>
            </tbody>
          </table>
          <button v-if="!showAll && !query && allRows.length > ROW_LIMIT" type="button" class="status-more" @click="showAll = true" v-text="t('status.servers.ShowAll', { count: allRows.length })" />
        </div>
      </section>
    </template>
  </div>
</template>
