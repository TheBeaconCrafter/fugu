<script setup>
import { ref, computed, inject, watch, onMounted, onUnmounted, defineAsyncComponent } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import BlState from '@/components/beaconlabs/BlState.vue'
import BlSetup from '@/components/beaconlabs/BlSetup.vue'
import BlPlayerDrawer from '@/components/beaconlabs/BlPlayerDrawer.vue'
const BlIpDrawer = defineAsyncComponent(() => import('@/components/beaconlabs/BlIpDrawer.vue'))
import { provideBeaconLabs } from '@/components/beaconlabs/context'
import { metricRows, setupState, tabOrDefault, visibleTabs } from '@/utils/beaconlabs'
import { featureFlags } from '@/plugins/featureFlags'

const tabComponents = {
  overview: defineAsyncComponent(() => import('@/components/beaconlabs/BlOverview.vue')),
  players: defineAsyncComponent(() => import('@/components/beaconlabs/BlPlayers.vue')),
  punishments: defineAsyncComponent(() => import('@/components/beaconlabs/BlPunishments.vue')),
  reports: defineAsyncComponent(() => import('@/components/beaconlabs/BlReports.vue')),
  whitelist: defineAsyncComponent(() => import('@/components/beaconlabs/BlWhitelist.vue')),
  legal: defineAsyncComponent(() => import('@/components/beaconlabs/BlLegal.vue')),
  antiabuse: defineAsyncComponent(() => import('@/components/beaconlabs/BlAntiAbuse.vue')),
  config: defineAsyncComponent(() => import('@/components/beaconlabs/BlConfig.vue')),
  logs: defineAsyncComponent(() => import('@/components/beaconlabs/BlLogs.vue'))
}
const tabIcons = {
  overview: 'beaconlabs',
  players: 'bl-players',
  punishments: 'bl-punishments',
  reports: 'bl-reports',
  whitelist: 'bl-whitelist',
  legal: 'bl-legal',
  antiabuse: 'bl-antiabuse',
  config: 'bl-config',
  logs: 'bl-logs'
}

const { t } = useI18n()
const api = inject('api')
const events = inject('events')
const route = useRoute()
const router = useRouter()
const bl = provideBeaconLabs(api, events)
const { ctx } = bl

const loading = ref(true)
const error = ref(null)
const stateError = ref(null)

const setup = computed(() => setupState(ctx.status))
const tables = computed(() => (ctx.state && ctx.state.database && ctx.state.database.ok ? ctx.state.database.tables : undefined))
const tabs = computed(() => visibleTabs(tables.value))
const tab = computed(() => tabOrDefault(route.query.tab, tabs.value))
// same figure as the overview: open plus in progress
const openReports = computed(() => { const m = metricRows(ctx.metrics).find(r => r.key === 'openReports'); return m ? m.value || 0 : 0 })

async function load() {
  loading.value = true
  error.value = null
  try {
    await bl.loadStatus()
    featureFlags.beaconlabs = !!ctx.status.enabled
    if (route.query.proxy && bl.proxies.value.some(p => p.identifier === route.query.proxy)) ctx.server = route.query.proxy
    if (setup.value.state === 'ready') {
      bl.loadMetrics().catch(() => {})
      await loadState()
    }
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}

async function loadState() {
  stateError.value = null
  try {
    await bl.loadState()
  } catch (e) {
    // the page still works from the database when the proxy files are unreachable
    stateError.value = e
  }
}

function selectTab(id) {
  const query = { ...route.query, tab: id === 'overview' ? undefined : id }
  // detail drawers belong to their tab
  delete query.player
  delete query.punishment
  delete query.report
  delete query.ip
  router.push({ query })
}

function closeDetail(key) {
  const query = { ...route.query }
  delete query[key]
  router.push({ query })
}

function selectProxy(id) {
  ctx.server = id
  router.replace({ query: { ...route.query, proxy: id } })
  loadState()
}

let off = null
onMounted(() => {
  load()
  off = events.on('beaconlabs:changed', action => {
    if (['maintenance', 'whitelist', 'antiAbuseMode', 'featherDebug', 'reloadProxy'].indexOf(action) !== -1) loadState()
    bl.loadMetrics().catch(() => {})
  })
})
onUnmounted(() => off && off())
watch(() => route.query.tab, () => window.scrollTo({ top: 0 }))
</script>

<template>
  <div class="page bl-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('beaconlabs.BeaconLabs')" />
        <p v-if="setup.state === 'ready'" class="page-description truncate">
          <template v-if="setup.state === 'ready' && bl.proxyName.value">{{ t('beaconlabs.DescriptionOn', { proxy: bl.proxyName.value }) }}</template>
          <template v-else>{{ t('beaconlabs.Description') }}</template>
        </p>
      </div>
      <div v-if="setup.state === 'ready'" class="page-actions bl-header-actions">
        <span v-if="bl.readOnly.value" class="badge badge-dot badge-warning" :title="t('beaconlabs.ReadOnlyHint')" v-text="t('beaconlabs.ReadOnly')" />
        <label v-if="bl.proxies.value.length > 1" class="select-input bl-proxy-select">
          <icon name="server" />
          <span class="sr-only" v-text="t('beaconlabs.Proxy')" />
          <select :value="ctx.server" @change="selectProxy($event.target.value)">
            <option v-for="p in bl.proxies.value" :key="p.identifier" :value="p.identifier" v-text="p.name || p.identifier" />
          </select>
        </label>
      </div>
    </div>

    <!-- first load -->
    <div v-if="loading" class="card bl-skeleton" aria-busy="true">
      <span class="skeleton" style="width: 40%" />
      <span class="skeleton" style="width: 70%" />
      <span class="skeleton" style="width: 55%" />
    </div>

    <div v-else-if="error" class="card">
      <bl-state :error="error" @retry="load()" />
    </div>

    <!-- switched off in the settings -->
    <div v-else-if="setup.state === 'disabled'" class="card empty-state">
      <icon name="beaconlabs" />
      <h2 class="empty-title" v-text="t('beaconlabs.DisabledTitle')" />
      <p v-text="bl.canSettings.value ? t('beaconlabs.DisabledHintAdmin') : t('beaconlabs.DisabledHint')" />
      <router-link v-if="bl.canSettings.value" class="button primary" :to="{ name: 'Settings', hash: '#integrations' }"><icon name="settings" />{{ t('beaconlabs.OpenSettings') }}</router-link>
    </div>

    <!-- on, but not configured yet -->
    <bl-setup v-else-if="setup.state === 'setup'" :missing="setup.missing" @changed="load()" />

    <template v-else>
      <div v-if="bl.readOnly.value" class="bl-notice" role="status">
        <icon name="lock" />
        <span class="bl-notice-text">{{ t('beaconlabs.ReadOnlyNotice') }}</span>
        <router-link v-if="bl.canSettings.value" class="bl-notice-action" :to="{ name: 'Settings', hash: '#integrations' }" v-text="t('beaconlabs.ChangeInSettings')" />
      </div>
      <div v-if="stateError" class="bl-notice" role="status">
        <icon name="offline-alert" />
        <span class="bl-notice-text">{{ t('beaconlabs.StateUnavailable') }}</span>
        <button type="button" class="bl-notice-action" @click="loadState()" v-text="t('beaconlabs.Retry')" />
      </div>

      <nav class="bl-tabs" :aria-label="t('beaconlabs.Sections')">
        <button
          v-for="id in tabs"
          :key="id"
          type="button"
          :class="['bl-tab', tab === id ? 'active' : '']"
          :aria-current="tab === id ? 'page' : undefined"
          @click="selectTab(id)"
        >
          <icon :name="tabIcons[id]" />
          <span v-text="t('beaconlabs.tabs.' + id)" />
          <span v-if="id === 'reports' && openReports > 0" class="bl-tab-count" :title="t('beaconlabs.OpenReportsCount', { n: openReports })" v-text="openReports" />
        </button>
      </nav>

      <component :is="tabComponents[tab]" :key="tab + ctx.server" @navigate="selectTab" @close-detail="closeDetail" />
      <bl-player-drawer :uuid="typeof route.query.player === 'string' ? route.query.player : ''" @close="closeDetail('player')" />
      <bl-ip-drawer v-if="bl.canIps.value && typeof route.query.ip === 'string'" :ip="route.query.ip" @close="closeDetail('ip')" />
    </template>
  </div>
</template>
