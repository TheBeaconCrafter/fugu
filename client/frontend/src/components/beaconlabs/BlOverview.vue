<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlBars from './BlBars.vue'
import BlHead from './BlHead.vue'
import BlState from './BlState.vue'
import BlTables from './BlTables.vue'
import { useBeaconLabs } from './context'
import { cachedName, resolveNames } from './names'
import { formatDuration, formatHours, metricRows, stripAnsi } from '@/utils/beaconlabs'
import { activityTotals, busiestHour, dayTicks, seriesValues } from '@/utils/beaconlabsInsights'
import { formatDateTime, formatRelativeTime, normalizeLocale } from '@/utils/format'

const RANGES = [7, 14, 30, 90]
// daily series the chart can show, with how to print a value
const SERIES = ['uniquePlayers', 'newPlayers', 'playtimeMs', 'peakOnline', 'punishments', 'reports']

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

// activity over the last days (one query per minute at most, cached server side)
const days = ref(30)
const activity = ref(null)
const activityError = ref(null)
const activityLoading = ref(false)
const seriesKey = ref('uniquePlayers')
let activitySeq = 0
async function loadActivity() {
  const mine = ++activitySeq
  activityLoading.value = true
  activityError.value = null
  try {
    const a = await bl.fetch('/activity', { days: days.value })
    if (mine !== activitySeq) return
    activity.value = a
    const missing = (a.recent || []).concat(a.topPlaytime || []).filter(e => !(e.playerName || e.name)).map(e => e.playerUuid || e.uuid)
    resolveNames(bl.fetch, missing)
  } catch (e) {
    if (mine === activitySeq) activityError.value = e
  } finally {
    if (mine === activitySeq) activityLoading.value = false
  }
}
watch(days, loadActivity)

const totals = computed(() => activityTotals(activity.value))
const series = computed(() => (activity.value && activity.value.series) || [])
const chartValues = computed(() => seriesValues(series.value, seriesKey.value))
const dayFormat = computed(() => new Intl.DateTimeFormat(normalizeLocale(locale.value), { weekday: 'short', day: 'numeric', month: 'short' }))
const tickFormat = computed(() => new Intl.DateTimeFormat(normalizeLocale(locale.value), { day: 'numeric', month: 'short' }))
// noon of each day, so a daylight saving change never shifts the label
const dayAt = i => new Date(activity.value.from + i * 86400000 + 43200000)
const chartLabels = computed(() => series.value.map((_, i) => dayFormat.value.format(dayAt(i))))
const chartTicks = computed(() => series.value.map((_, i) => tickFormat.value.format(dayAt(i))))
const chartFormat = computed(() => (seriesKey.value === 'playtimeMs' ? v => formatDuration(v) : v => Number(v).toLocaleString()))
const chartSummary = computed(() => {
  const values = chartValues.value
  if (!values.length) return ''
  const sum = values.reduce((a, b) => a + b, 0)
  switch (seriesKey.value) {
    // the average a day is already in the figures above
    case 'uniquePlayers':
    case 'peakOnline': return t('beaconlabs.activity.Highest', { n: Math.max(...values).toLocaleString() })
    case 'playtimeMs': return t('beaconlabs.activity.Total', { n: formatHours(sum) })
    default: return t('beaconlabs.activity.Total', { n: sum.toLocaleString() })
  }
})
const hours = computed(() => (activity.value && activity.value.loginsByHour) || [])
const hourLabels = computed(() => hours.value.map((_, h) => `${String(h).padStart(2, '0')}:00`))
const peakHour = computed(() => busiestHour(hours.value))
const figures = computed(() => {
  const x = totals.value
  return [
    { key: 'peakOnline', value: x.peakOnline.toLocaleString(), title: x.peakOnlineAt ? formatDateTime(x.peakOnlineAt, locale.value) : '' },
    { key: 'avgPlayers', value: x.avgPlayers.toLocaleString() },
    { key: 'logins', value: x.logins.toLocaleString() },
    { key: 'newPlayers', value: x.newPlayers.toLocaleString() },
    { key: 'playtime', value: formatHours(x.playtimeMs) },
    { key: 'punishments', value: x.punishments.toLocaleString() }
  ]
})
const recent = computed(() => (activity.value && activity.value.recent) || [])
function eventName(e) {
  return e.playerName || cachedName(e.playerUuid) || e.playerUuid || '-'
}
function eventText(e) {
  const reason = e.reason ? ': ' + e.reason : ''
  switch (e.kind) {
    case 'punishment': return t('beaconlabs.activity.events.punishment', { type: t('beaconlabs.types.' + e.detail, e.detail), by: e.actor || '-' }) + reason
    case 'report': return t('beaconlabs.activity.events.report', { by: e.actor || '-' }) + reason
    case 'whitelist': return t('beaconlabs.activity.events.whitelist', { by: e.actor || '-' })
    default: return t('beaconlabs.activity.events.newPlayer')
  }
}
function eventLink(e) {
  if (e.kind === 'punishment' && e.id) return { query: { tab: 'punishments', punishment: e.id } }
  if (e.kind === 'report' && e.id) return { query: { tab: 'reports', report: e.id } }
  return { query: { player: e.playerUuid } }
}

// most played: all time or within the activity window
const topRange = ref('all')
const topRows = computed(() => {
  if (topRange.value === 'all' || !activity.value) return top.value.map(p => ({ uuid: p.uuid, name: p.name, ms: p.totalPlaytimeMs, sub: p.lastSeen ? t('beaconlabs.SeenAgo', { time: formatRelativeTime(p.lastSeen, locale.value) }) : '-' }))
  return (activity.value.topPlaytime || []).map(p => ({ uuid: p.uuid, name: p.name || cachedName(p.uuid), ms: p.playtimeMs, sub: t('beaconlabs.activity.SessionCount', { n: p.sessions }, p.sessions) }))
})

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
  loadActivity()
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

    <!-- activity over time -->
    <section class="card bl-activity" :aria-label="t('beaconlabs.activity.Title')">
      <div class="card-header">
        <h2 class="card-title" v-text="t('beaconlabs.activity.Title')" />
        <div class="segmented bl-segmented-sm" role="radiogroup" :aria-label="t('beaconlabs.activity.Range')">
          <button v-for="d in RANGES" :key="d" type="button" role="radio" :aria-checked="days === d" :class="['segment', days === d ? 'active' : '']" @click="days = d" v-text="t('beaconlabs.activity.Days', { n: d })" />
        </div>
      </div>
      <bl-state v-if="activityError" :error="activityError" @retry="loadActivity()" />
      <template v-else-if="activity">
        <dl class="bl-activity-figures" :aria-busy="activityLoading">
          <div v-for="f in figures" :key="f.key" class="bl-activity-figure" :title="f.title">
            <dt v-text="t('beaconlabs.activity.figures.' + f.key)" />
            <dd v-text="f.value" />
          </div>
        </dl>
        <label class="select-input bl-xs-only bl-activity-select">
          <span class="sr-only" v-text="t('beaconlabs.activity.Show')" />
          <select v-model="seriesKey">
            <option v-for="k in SERIES" :key="k" :value="k" v-text="t('beaconlabs.activity.series.' + k)" />
          </select>
        </label>
        <div class="segmented bl-segmented-sm bl-activity-series bl-hide-xs" role="radiogroup" :aria-label="t('beaconlabs.activity.Show')">
          <button v-for="k in SERIES" :key="k" type="button" role="radio" :aria-checked="seriesKey === k" :class="['segment', seriesKey === k ? 'active' : '']" @click="seriesKey = k" v-text="t('beaconlabs.activity.series.' + k)" />
        </div>
        <bl-bars
          class="bl-activity-chart"
          :values="chartValues"
          :labels="chartLabels"
          :tick-labels="chartTicks"
          :ticks="dayTicks(chartValues.length, 5)"
          :format="chartFormat"
          :title="t('beaconlabs.activity.series.' + seriesKey)"
          :summary="chartSummary"
          :current="chartValues.length - 1"
        />
      </template>
      <div v-else class="bl-activity-placeholder skeleton" aria-busy="true" />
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
            <bl-head :uuid="r.reportedUuid" :name="r.reportedName" :size="24" />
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
          <div v-if="activity" class="segmented bl-segmented-sm" role="radiogroup" :aria-label="t('beaconlabs.overview.TopPlaytime')">
            <button type="button" role="radio" :aria-checked="topRange === 'all'" :class="['segment', topRange === 'all' ? 'active' : '']" @click="topRange = 'all'" v-text="t('beaconlabs.activity.AllTime')" />
            <button type="button" role="radio" :aria-checked="topRange === 'window'" :class="['segment', topRange === 'window' ? 'active' : '']" @click="topRange = 'window'" v-text="t('beaconlabs.activity.Days', { n: days })" />
          </div>
        </div>
        <bl-state v-if="topError && topRange === 'all'" :error="topError" class="bl-pad" @retry="loadTop()" />
        <bl-state v-else-if="topRows.length === 0" :empty="t('beaconlabs.players.None')" class="bl-pad" />
        <ol v-else class="bl-rows">
          <li v-for="(p, i) in topRows" :key="p.uuid" class="bl-row">
            <span class="bl-rank" v-text="i + 1" />
            <bl-head :uuid="p.uuid" :name="p.name" :size="24" />
            <router-link class="bl-row-main stretched-link" :to="{ query: { tab: 'players', player: p.uuid } }">
              <span class="bl-row-title truncate" v-text="p.name || p.uuid" />
              <span class="bl-row-sub truncate" v-text="p.sub" />
            </router-link>
            <span class="bl-row-value" v-text="formatHours(p.ms)" />
          </li>
        </ol>
      </section>

      <!-- busiest hours of the window -->
      <section v-if="activity" class="card bl-hours">
        <div class="card-header">
          <h2 class="card-title" v-text="t('beaconlabs.activity.Hours')" />
          <span class="bl-card-meta" v-text="t('beaconlabs.activity.HoursHint', { n: days })" />
        </div>
        <bl-bars
          class="bl-hours-chart"
          :values="hours"
          :labels="hourLabels"
          :ticks="[0, 6, 12, 18, 23]"
          :title="peakHour >= 0 ? t('beaconlabs.activity.Busiest') : t('beaconlabs.activity.LoginsByHour')"
          :summary="peakHour >= 0 ? hourLabels[peakHour] : '-'"
          :current="peakHour"
          :format="v => t('beaconlabs.activity.LoginCount', { n: v.toLocaleString() }, v)"
        />
      </section>

      <!-- what happened lately -->
      <section v-if="activity" class="card table-card bl-recent">
        <div class="card-header bl-card-header-pad">
          <h2 class="card-title" v-text="t('beaconlabs.activity.Recent')" />
        </div>
        <bl-state v-if="recent.length === 0" :empty="t('beaconlabs.activity.NoRecent')" class="bl-pad" />
        <ul v-else class="bl-rows">
          <li v-for="(e, i) in recent" :key="e.kind + (e.id || e.playerUuid) + i" class="bl-row bl-row-dense">
            <bl-head :uuid="e.playerUuid" :name="eventName(e)" :size="20" />
            <router-link class="bl-row-main bl-row-inline stretched-link" :to="eventLink(e)">
              <span class="bl-row-title truncate" v-text="eventName(e)" />
              <span class="bl-row-sub truncate" :title="eventText(e)" v-text="eventText(e)" />
            </router-link>
            <span class="bl-row-meta" :title="e.time ? formatDateTime(e.time, locale) : ''" v-text="e.time ? formatRelativeTime(e.time, locale) : ''" />
          </li>
        </ul>
      </section>
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="onDone" />
  </div>
</template>
