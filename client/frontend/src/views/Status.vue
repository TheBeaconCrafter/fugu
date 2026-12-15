<script setup>
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { formatBytes, formatCount, formatPercent, formatRelativeTime } from '@/utils/format'
import { meterLevel } from '@/utils/serverList'
import {
  STATE_FILTERS,
  createVisibleInterval,
  filterStatusServers,
  formatDuration,
  nextSort,
  nodeStateClass,
  nodeUsage,
  secondsSince,
  serverStateClass,
  sortStatusServers,
  statusFindings,
  statusNodeName
} from '@/utils/status'

// Fugu installation status page (docs/features/status.md). One request to /api/status; the panel asks
// every node once and caches the result for a few seconds. Refreshes every 15 s while the tab is visible.
const REFRESH_INTERVAL = 15000

const { t, locale } = useI18n()
const api = inject('api')

const status = ref(null)
const loading = ref(true)
const refreshing = ref(false)
const failed = ref(false)
const receivedAt = ref(0)
const now = ref(Date.now())
const query = ref('')
const stateFilter = ref('all')
const sort = ref({ key: 'name', dir: 'asc' })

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
const findings = computed(() => statusFindings(status.value))

const stateCounts = computed(() => {
  const c = {}
  for (const f of STATE_FILTERS) c[f] = filterStatusServers(servers.value, { state: f }).length
  return c
})

const rows = computed(() => sortStatusServers(
  filterStatusServers(servers.value, { query: query.value, state: stateFilter.value }, nodesById.value),
  sort.value.key, sort.value.dir, nodesById.value, now.value
))

// "4 running, 3 stopped, 1 crashed": zero counts of the rarer states are left out
const serverParts = computed(() => {
  const tt = totals.value
  const parts = [
    { key: 'running', text: t('status.totals.Running', { count: tt.running || 0 }) },
    { key: 'stopped', text: t('status.totals.Stopped', { count: tt.stopped || 0 }) }
  ]
  if (tt.installing) parts.push({ key: 'installing', cls: 'text-warning', text: t('status.totals.Installing', { count: tt.installing }) })
  if (tt.crashed) parts.push({ key: 'crashed', cls: 'text-error', text: t('status.totals.Crashed', { count: tt.crashed }) })
  if (tt.unknown) parts.push({ key: 'unknown', text: t('status.totals.Unknown', { count: tt.unknown }) })
  return parts
})

const updatedLabel = computed(() => receivedAt.value ? formatRelativeTime(receivedAt.value, locale.value, now.value) : '')

const panelLine = computed(() => {
  if (!status.value) return ''
  const up = formatDuration(secondsSince(status.value.panel.startedAt, now.value))
  return t('status.PanelLine', { version: status.value.panel.version, uptime: up })
})

const SERVER_COLUMNS = [
  { key: 'name', label: 'status.servers.Name' },
  { key: 'state', label: 'status.servers.State' },
  { key: 'node', label: 'status.servers.Node', cls: 'hide-sm' },
  { key: 'cpu', label: 'status.servers.CPU', cls: 'num hide-sm' },
  { key: 'memory', label: 'status.servers.Memory', cls: 'num hide-sm' },
  { key: 'players', label: 'status.servers.Players', cls: 'num' },
  { key: 'uptime', label: 'status.servers.Uptime', cls: 'num hide-md' }
]

function sortBy(key) {
  sort.value = nextSort(sort.value, key)
}

function ariaSort(key) {
  if (sort.value.key !== key) return 'none'
  return sort.value.dir === 'asc' ? 'ascending' : 'descending'
}

function usage(node) {
  return nodeUsage(node)
}

function pct(value) {
  return formatPercent(value, locale.value)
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

function nodeTitle(node) {
  if (node.state === 'limited') return t('status.nodes.LimitedHint')
  if (node.state === 'offline') return node.error || ''
  return t('status.nodes.ResponseTime', { ms: node.responseMs })
}

function cpuTitle(node) {
  const h = node.host
  if (!h) return ''
  return [t('status.nodes.Cores', { count: h.cpuCores }, h.cpuCores), t('status.nodes.Load', { load: h.load1.toFixed(2) })].join(' · ')
}

function serverUptime(server) {
  return server.state === 'running' ? formatDuration(secondsSince(server.startedAt, now.value)) : ''
}

function players(server) {
  if (server.players === undefined || server.players === null) return ''
  return server.maxPlayers ? `${formatCount(server.players, locale.value)} / ${formatCount(server.maxPlayers, locale.value)}` : formatCount(server.players, locale.value)
}

function nodeName(id) {
  return statusNodeName(nodesById.value[id])
}
</script>

<template>
  <div class="page status-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('status.Status')" />
        <p v-if="status" class="page-description status-findings">
          <template v-if="findings.length">
            <span v-for="f in findings" :key="f.key" :class="['finding', 'finding-' + f.key]" v-text="t('status.findings.' + f.key, { count: f.count }, f.count)" />
          </template>
          <span v-else v-text="t('status.AllGood')" />
        </p>
      </div>
      <div class="page-actions status-meta">
        <span v-if="status" class="status-updated">
          <span v-if="failed" class="text-error" v-text="t('status.RefreshFailed', { time: updatedLabel })" />
          <span v-else v-text="t('status.Updated', { time: updatedLabel })" />
          <span class="status-panel-line" v-text="panelLine" />
        </span>
        <btn variant="icon" :tooltip="t('status.Refresh')" :disabled="refreshing" @click="load()">
          <icon name="reload" :spin="refreshing" /><span class="sr-only" v-text="t('status.Refresh')" />
        </btn>
      </div>
    </div>

    <div v-if="loading" class="card status-summary" aria-busy="true">
      <div v-for="i in 6" :key="i" class="summary-item"><span class="skeleton" style="width: 4rem" /><span class="skeleton" style="width: 2.5rem; height: 1.5rem" /></div>
    </div>

    <div v-else-if="!status" class="card empty-state">
      <icon name="status" />
      <h2 class="empty-title" v-text="t('status.LoadFailed')" />
      <btn @click="load()" v-text="t('status.Retry')" />
    </div>

    <template v-else>
      <dl class="card status-summary">
        <div class="summary-item">
          <dt v-text="t('status.totals.Servers')" />
          <dd>
            <span class="summary-value">{{ formatCount(totals.servers, locale) }}</span>
            <span class="summary-note">
              <span v-for="(part, i) in serverParts" :key="part.key" :class="part.cls">{{ part.text }}{{ i < serverParts.length - 1 ? ',' : '' }}</span>
            </span>
          </dd>
        </div>
        <div class="summary-item">
          <dt v-text="t('status.totals.Nodes')" />
          <dd>
            <span :class="['summary-value', totals.nodesOnline < totals.nodes ? 'text-error' : '']">{{ totals.nodesOnline }}<span class="summary-of"> / {{ totals.nodes }}</span></span>
          </dd>
        </div>
        <div class="summary-item">
          <dt v-text="t('status.totals.Players')" />
          <dd>
            <span v-if="totals.playersKnown" class="summary-value">{{ formatCount(totals.playersOnline, locale) }}</span>
            <span v-else class="summary-value text-subtle" :title="t('status.totals.PlayersUnknown')">-</span>
          </dd>
        </div>
        <div class="summary-item">
          <dt v-text="t('status.totals.Users')" />
          <dd><span class="summary-value">{{ formatCount(totals.users, locale) }}</span></dd>
        </div>
        <div class="summary-item">
          <dt v-text="t('status.totals.Backups')" />
          <dd><span class="summary-value">{{ formatCount(totals.activeBackups, locale) }}</span></dd>
        </div>
        <div class="summary-item">
          <dt v-text="t('status.totals.Automations')" />
          <dd><span class="summary-value">{{ formatCount(totals.activeAutomationRuns, locale) }}</span></dd>
        </div>
      </dl>

      <section class="card table-card status-section" aria-labelledby="status-nodes-title">
        <header class="status-section-header">
          <h2 id="status-nodes-title" class="status-section-title" v-text="t('status.nodes.Title')" />
        </header>
        <table class="data-table status-table status-node-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('status.nodes.Node')" />
              <th scope="col" v-text="t('status.nodes.State')" />
              <th scope="col" class="num hide-sm" v-text="t('status.nodes.CPU')" />
              <th scope="col" class="num hide-sm" v-text="t('status.nodes.Memory')" />
              <th scope="col" class="num hide-md" v-text="t('status.nodes.Disk')" />
              <th scope="col" class="num" v-text="t('status.nodes.Servers')" />
              <th scope="col" class="num hide-md" v-text="t('status.nodes.Uptime')" />
            </tr>
          </thead>
          <tbody>
            <tr v-if="nodes.length === 0"><td colspan="7" class="text-subtle" v-text="t('status.nodes.NoNodes')" /></tr>
            <tr v-for="node in nodes" :key="node.id" :data-state="node.state">
              <td class="name-cell">
                <span class="name-line">
                  <router-link :to="{ name: 'NodeView', params: { id: node.id } }" class="truncate" :title="statusNodeName(node)">{{ statusNodeName(node) }}</router-link>
                  <span v-if="node.isLocal" class="badge" v-text="t('nodes.Local')" />
                </span>
                <span class="cell-sub" :title="node.state === 'offline' ? node.error : nodeSystem(node)">{{ node.state === 'offline' ? (node.error || '-') : (nodeSystem(node) || '-') }}</span>
              </td>
              <td class="state-cell">
                <span :class="['badge', 'badge-dot', 'status-pill', nodeStateClass(node.state)]" :title="nodeTitle(node)" v-text="t('status.nodes.states.' + node.state)" />
              </td>
              <td class="num hide-sm">
                <span v-if="usage(node).cpu !== null" class="usage" :title="cpuTitle(node)">
                  <span class="value">{{ pct(usage(node).cpu) }}</span>
                  <span :class="['meter', meterLevel(usage(node).cpu)]" aria-hidden="true" :style="{ '--value': usage(node).cpu + '%' }"><span class="meter-fill" style="display: block" /></span>
                </span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num hide-sm">
                <span v-if="usage(node).memory !== null" class="usage" :title="pct(usage(node).memory)">
                  <span class="value">{{ bytes(node.host.memoryUsed) }}<span class="text-subtle"> / {{ bytes(node.host.memoryTotal) }}</span></span>
                  <span :class="['meter', meterLevel(usage(node).memory)]" aria-hidden="true" :style="{ '--value': usage(node).memory + '%' }"><span class="meter-fill" style="display: block" /></span>
                </span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num hide-md">
                <span v-if="usage(node).disk !== null" class="usage" :title="pct(usage(node).disk)">
                  <span class="value">{{ bytes(node.host.diskUsed) }}<span class="text-subtle"> / {{ bytes(node.host.diskTotal) }}</span></span>
                  <span :class="['meter', meterLevel(usage(node).disk)]" aria-hidden="true" :style="{ '--value': usage(node).disk + '%' }"><span class="meter-fill" style="display: block" /></span>
                </span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num">
                <span class="value" :title="t('status.nodes.RunningOf', { running: node.running, total: node.servers })">{{ node.running }}<span class="text-subtle"> / {{ node.servers }}</span></span>
              </td>
              <td class="num hide-md">
                <span v-if="node.host && node.host.uptimeSeconds" class="value">{{ formatDuration(node.host.uptimeSeconds) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <section class="card table-card status-section" aria-labelledby="status-servers-title">
        <header class="status-section-header">
          <h2 id="status-servers-title" class="status-section-title" v-text="t('status.servers.Title')" />
          <span class="status-section-count" v-text="t('status.servers.Count', { shown: rows.length, total: servers.length })" />
          <div class="list-toolbar status-toolbar" role="search">
            <label class="search-input">
              <icon name="search" />
              <span class="sr-only" v-text="t('status.servers.Search')" />
              <input v-model="query" type="search" :placeholder="t('status.servers.Search')" @keydown.escape="query = ''" />
            </label>
            <div class="segmented" role="radiogroup" :aria-label="t('status.servers.State')">
              <button
                v-for="f in STATE_FILTERS"
                :key="f"
                type="button"
                role="radio"
                :aria-checked="stateFilter === f"
                :class="['segment', stateFilter === f ? 'active' : '']"
                @click="stateFilter = f"
              >
                <span v-text="t('status.servers.filters.' + f)" />
                <span class="segment-count" v-text="stateCounts[f]" />
              </button>
            </div>
          </div>
        </header>
        <table class="data-table status-table status-server-table">
          <thead>
            <tr>
              <th v-for="c in SERVER_COLUMNS" :key="c.key" scope="col" :class="c.cls" :aria-sort="ariaSort(c.key)">
                <button type="button" :class="['sort-button', sort.key === c.key ? 'is-sorted' : '']" :title="t('status.servers.SortBy', { column: t(c.label) })" @click="sortBy(c.key)">{{ t(c.label) }}<icon v-if="sort.key === c.key" :name="sort.dir === 'asc' ? 'sort-asc' : 'sort-desc'" /></button>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="servers.length === 0"><td :colspan="SERVER_COLUMNS.length" class="text-subtle" v-text="t('status.servers.NoServers')" /></tr>
            <tr v-else-if="rows.length === 0"><td :colspan="SERVER_COLUMNS.length" class="text-subtle" v-text="t('status.servers.NoMatch')" /></tr>
            <tr v-for="server in rows" :key="server.id" :data-state="server.state">
              <td class="name-cell">
                <router-link :to="{ name: 'ServerView', params: { id: server.id } }" class="truncate" :title="server.name">{{ server.name }}</router-link>
                <span class="cell-sub">{{ server.type }}</span>
              </td>
              <td class="state-cell">
                <span :class="['badge', 'badge-dot', 'status-pill', serverStateClass(server.state)]" :title="server.state === 'unknown' ? t('status.servers.UnknownHint') : ''" v-text="t('status.servers.states.' + server.state)" />
                <icon v-if="server.backingUp" name="backup" class="backup-mark" :title="t('status.servers.BackingUp')" />
              </td>
              <td class="hide-sm"><span class="truncate node-cell">{{ nodeName(server.nodeId) }}</span></td>
              <td class="num hide-sm">
                <span v-if="server.cpu !== undefined && server.cpu !== null" class="value">{{ pct(server.cpu) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num hide-sm">
                <span v-if="server.memory !== undefined && server.memory !== null" class="value">{{ bytes(server.memory) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num">
                <span v-if="players(server)" class="value">{{ players(server) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
              <td class="num hide-md">
                <span v-if="serverUptime(server)" class="value">{{ serverUptime(server) }}</span>
                <span v-else class="text-subtle">-</span>
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </template>
  </div>
</template>
