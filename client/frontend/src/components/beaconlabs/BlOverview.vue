<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlState from './BlState.vue'
import BlTables from './BlTables.vue'
import { useBeaconLabs } from './context'
import { formatHours, metricRows, stripAnsi } from '@/utils/beaconlabs'
import { formatRelativeTime } from '@/utils/format'

const emit = defineEmits(['navigate'])
const { t, locale } = useI18n()
const bl = useBeaconLabs()
const { ctx } = bl

const metrics = computed(() => metricRows(ctx.metrics))
const plugin = computed(() => (ctx.state && ctx.state.plugin) || null)
const database = computed(() => (ctx.state && ctx.state.database) || null)
const tableCount = computed(() => {
  const tables = (database.value && database.value.tables) || {}
  const names = Object.keys(tables)
  return { found: names.filter(n => tables[n]).length, total: names.length }
})
const showTables = ref(false)

// open reports, newest first
const reports = ref([])
const reportsError = ref(null)
const reportsTotal = ref(0)
async function loadReports() {
  reportsError.value = null
  try {
    const res = await bl.fetch('/reports', { status: 'OPEN', limit: 5 })
    reports.value = res.items || []
    reportsTotal.value = res.total || 0
  } catch (e) {
    reportsError.value = e
  }
}

const top = ref([])
const topError = ref(null)
async function loadTop() {
  topError.value = null
  try {
    top.value = (await bl.fetch('/playtime/top', { limit: 5 })) || []
  } catch (e) {
    topError.value = e
  }
}

// live console queries
const queries = ref([])
const query = ref('players')
const live = ref(null)
const liveError = ref(null)
const liveRunning = ref(false)
async function runLive(name = query.value) {
  query.value = name
  liveRunning.value = true
  liveError.value = null
  try {
    live.value = await bl.fetch('/live/' + encodeURIComponent(name), { waitMs: 1000 }, { proxy: true })
  } catch (e) {
    live.value = null
    liveError.value = e
  } finally {
    liveRunning.value = false
  }
}

// toggles and quick actions
const dialog = ref({ open: false, action: '', preset: {} })
function openAction(action, preset = {}) {
  dialog.value = { open: true, action, preset }
}
function onDone() {
  loadReports()
}

function onOff(v) {
  return v ? t('beaconlabs.On') : t('beaconlabs.Off')
}

onMounted(async () => {
  loadReports()
  loadTop()
  try {
    queries.value = (await bl.fetch('/live')) || []
  } catch {
    queries.value = []
  }
  if (queries.value.length) runLive(queries.value.some(q => q.name === 'players') ? 'players' : queries.value[0].name)
})
</script>

<template>
  <div class="bl-overview">
    <!-- headline figures -->
    <section class="card bl-metrics" :aria-label="t('beaconlabs.overview.Figures')">
      <template v-if="ctx.metrics">
        <div v-for="m in metrics" :key="m.key" class="bl-metric">
          <span class="bl-metric-label" v-text="t('beaconlabs.metrics.' + m.key)" />
          <button v-if="m.key === 'openReports' && m.value > 0" type="button" class="bl-metric-value is-link" @click="emit('navigate', 'reports')" v-text="m.value.toLocaleString()" />
          <span v-else class="bl-metric-value" v-text="m.value === null ? '-' : m.value.toLocaleString()" />
        </div>
      </template>
      <div v-else class="bl-metric-empty">
        <span class="text-muted" v-text="t('beaconlabs.overview.NoFigures')" />
      </div>
    </section>

    <div class="bl-overview-grid">
      <!-- network switches and plugin state -->
      <section class="card bl-network">
        <div class="card-header">
          <h2 class="card-title" v-text="t('beaconlabs.overview.Network')" />
          <btn :disabled="!bl.canAct.value" @click="openAction('broadcast')"><icon name="bl-broadcast" />{{ t('beaconlabs.actions.broadcast') }}</btn>
        </div>
        <dl v-if="plugin" class="bl-facts">
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.Maintenance')" />
            <dd>
              <span :class="['badge', 'badge-dot', plugin.maintenanceEnabled ? 'badge-warning' : '']" v-text="onOff(plugin.maintenanceEnabled)" />
              <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="openAction('maintenance', { enabled: !plugin.maintenanceEnabled })" v-text="plugin.maintenanceEnabled ? t('beaconlabs.TurnOff') : t('beaconlabs.TurnOn')" />
            </dd>
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.Whitelist')" />
            <dd>
              <span :class="['badge', 'badge-dot', plugin.whitelistEnabled ? 'badge-info' : '']" v-text="onOff(plugin.whitelistEnabled)" />
              <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="openAction('whitelist', { enabled: !plugin.whitelistEnabled })" v-text="plugin.whitelistEnabled ? t('beaconlabs.TurnOff') : t('beaconlabs.TurnOn')" />
            </dd>
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.AntiAbuse')" />
            <dd>
              <span v-if="!plugin.abuseModuleEnabled" class="badge" v-text="t('beaconlabs.Off')" />
              <span v-else :class="['badge', 'badge-dot', plugin.defenseMode === 'attack' ? 'badge-error' : plugin.defenseMode === 'elevated' ? 'badge-warning' : 'badge-success']" v-text="t('beaconlabs.mode.' + (plugin.defenseMode || 'normal'))" />
            </dd>
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.Legal')" />
            <dd v-text="onOff(plugin.legalEnabled)" />
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.LobbyLimbo')" />
            <dd class="truncate" v-text="[plugin.lobbyServer || '-', plugin.limboServer || '-'].join(' / ')" />
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.CrossProxy')" />
            <dd class="truncate" v-text="plugin.redisEnabled ? t('beaconlabs.overview.RedisAs', { id: plugin.proxyId || '-' }) : t('beaconlabs.Off')" />
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.Feather')" />
            <dd v-text="onOff(plugin.featherEnabled)" />
          </div>
          <div class="bl-fact">
            <dt v-text="t('beaconlabs.overview.Database')" />
            <dd>
              <span v-if="database && database.ok" class="badge badge-dot badge-success" v-text="t('beaconlabs.Connected')" />
              <span v-else class="badge badge-dot badge-error" :title="database && database.error" v-text="t('beaconlabs.Unreachable')" />
              <button v-if="tableCount.total" type="button" class="bl-link-btn" :aria-expanded="showTables" @click="showTables = !showTables" v-text="t('beaconlabs.TablesFound', tableCount)" />
            </dd>
          </div>
        </dl>
        <bl-state v-else :error="{ status: 502, code: 'ErrBeaconLabsDaemon' }" :retry="false" />
        <bl-tables v-if="showTables && database" class="bl-network-tables" :tables="database.tables" />
      </section>

      <!-- read-only console queries -->
      <section class="card bl-live">
        <div class="card-header">
          <h2 class="card-title" v-text="t('beaconlabs.overview.Live')" />
          <button type="button" class="bl-icon-btn" :disabled="liveRunning || !queries.length" :aria-label="t('beaconlabs.Refresh')" :data-tooltip="t('beaconlabs.Refresh')" @click="runLive()"><icon name="reload" :spin="liveRunning" /></button>
        </div>
        <div v-if="queries.length" class="segmented bl-live-queries" role="radiogroup" :aria-label="t('beaconlabs.overview.Live')">
          <button v-for="q in queries" :key="q.name" type="button" role="radio" :aria-checked="query === q.name" :class="['segment', query === q.name ? 'active' : '']" :title="q.description" @click="runLive(q.name)" v-text="t('beaconlabs.live.' + q.name)" />
        </div>
        <bl-state v-if="liveError" :error="liveError" @retry="runLive()" />
        <template v-else-if="live">
          <pre v-if="live.output && live.output.length" class="bl-console bl-live-output" :aria-busy="liveRunning"><template v-for="(line, i) in live.output" :key="i">{{ stripAnsi(line) }}
</template></pre>
          <p v-else class="bl-live-empty text-muted" v-text="t('beaconlabs.overview.NoAnswer')" />
          <p class="bl-live-meta"><span v-text="t('beaconlabs.overview.Ran')" /> <code v-text="live.command" /></p>
        </template>
        <div v-else class="bl-live-output bl-console is-placeholder" aria-busy="true" />
      </section>

      <!-- reports waiting for staff -->
      <section class="card table-card bl-open-reports">
        <div class="card-header bl-card-header-pad">
          <h2 class="card-title" v-text="t('beaconlabs.overview.OpenReports')" />
          <button v-if="reportsTotal > reports.length" type="button" class="bl-link-btn" @click="emit('navigate', 'reports')" v-text="t('beaconlabs.ViewAll', { n: reportsTotal })" />
        </div>
        <bl-state v-if="reportsError" :error="reportsError" class="bl-pad" @retry="loadReports()" />
        <bl-state v-else-if="reports.length === 0" :empty="t('beaconlabs.overview.NoOpenReports')" class="bl-pad" />
        <ul v-else class="bl-rows">
          <li v-for="r in reports" :key="r.id" class="bl-row">
            <router-link class="bl-row-main stretched-link" :to="{ query: { tab: 'reports', report: r.id } }">
              <span class="bl-row-title truncate">{{ r.reportedName }}</span>
              <span class="bl-row-sub truncate" v-text="r.reason || t('beaconlabs.NoReason')" />
            </router-link>
            <span class="bl-row-meta" :title="new Date(r.reportTime).toLocaleString()" v-text="formatRelativeTime(r.reportTime, locale)" />
          </li>
        </ul>
      </section>

      <!-- playtime leaderboard -->
      <section class="card table-card bl-top">
        <div class="card-header bl-card-header-pad">
          <h2 class="card-title" v-text="t('beaconlabs.overview.TopPlaytime')" />
          <button type="button" class="bl-link-btn" @click="emit('navigate', 'players')" v-text="t('beaconlabs.overview.AllPlayers')" />
        </div>
        <bl-state v-if="topError" :error="topError" class="bl-pad" @retry="loadTop()" />
        <bl-state v-else-if="top.length === 0" :empty="t('beaconlabs.players.None')" class="bl-pad" />
        <ol v-else class="bl-rows">
          <li v-for="(p, i) in top" :key="p.uuid" class="bl-row">
            <span class="bl-rank" v-text="i + 1" />
            <router-link class="bl-row-main stretched-link" :to="{ query: { tab: 'players', player: p.uuid } }">
              <span class="bl-row-title truncate" v-text="p.name" />
              <span class="bl-row-sub truncate" v-text="p.lastSeen ? t('beaconlabs.SeenAgo', { time: formatRelativeTime(p.lastSeen, locale) }) : '-'" />
            </router-link>
            <span class="bl-row-value" v-text="formatHours(p.totalPlaytimeMs)" />
          </li>
        </ol>
      </section>
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="onDone" />
  </div>
</template>
