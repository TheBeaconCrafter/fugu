<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { useRoute } from 'vue-router'
import BlHead from './BlHead.vue'
import { DEFENSE_MODES, formatHours } from '@/utils/beaconlabs'
import { ipOrigin } from '@/utils/beaconlabsInsights'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const LIMIT = 25
const IP_FILTERS = ['', 'flagged', 'blacklisted', 'whitelisted']
const { t, locale } = useI18n()
const bl = useBeaconLabs()
const route = useRoute()

const overview = ref(null)
const overviewError = ref(null)
async function loadOverview() {
  overviewError.value = null
  try {
    overview.value = await bl.fetch('/antiabuse', {}, { proxy: true })
  } catch (e) {
    overviewError.value = e
  }
}
const stats = computed(() => {
  const s = (overview.value && overview.value.stats) || {}
  return ['total', 'highScore', 'blacklisted', 'whitelisted', 'requestsToday', 'forcedScreens', 'screeningPasses'].map(key => ({ key, value: Number.isFinite(s[key]) ? s[key] : null }))
})
const mode = computed(() => (overview.value && overview.value.defenseMode) || 'normal')

// IP cache (needs beaconlabs.ips.view)
const ipFilter = ref('flagged')
const ipSearch = ref('')
const ipOffset = ref(0)
const ips = ref([])
const ipTotal = ref(0)
const ipLoading = ref(false)
const ipError = ref(null)
let ipSeq = 0
async function loadIps() {
  if (!bl.canIps.value) return
  const mine = ++ipSeq
  ipLoading.value = true
  ipError.value = null
  try {
    const res = await bl.fetch('/antiabuse/ips', { filter: ipFilter.value, search: ipSearch.value.trim(), limit: LIMIT, offset: ipOffset.value })
    if (mine !== ipSeq) return
    ips.value = res.items || []
    ipTotal.value = res.total || 0
  } catch (e) {
    if (mine === ipSeq) ipError.value = e
  } finally {
    if (mine === ipSeq) ipLoading.value = false
  }
}
let timer = null
watch(ipSearch, () => {
  clearTimeout(timer)
  timer = setTimeout(() => { ipOffset.value = 0; loadIps() }, 250)
})
watch(ipFilter, () => { ipOffset.value = 0; loadIps() })
watch(ipOffset, loadIps)

// players seen on bad IPs
const flagged = ref([])
const flaggedTotal = ref(0)
const flaggedOffset = ref(0)
const flaggedError = ref(null)
const flaggedLoading = ref(true)
async function loadFlagged() {
  flaggedLoading.value = true
  flaggedError.value = null
  try {
    const res = await bl.fetch('/antiabuse/flagged', { limit: LIMIT, offset: flaggedOffset.value })
    flagged.value = res.items || []
    flaggedTotal.value = res.total || 0
  } catch (e) {
    flaggedError.value = e
  } finally {
    flaggedLoading.value = false
  }
}
watch(flaggedOffset, loadFlagged)

function scoreTone(score) {
  const min = (overview.value && overview.value.minConfidenceScore) || 75
  if (score >= min) return 'error'
  if (score >= min / 2) return 'warning'
  return ''
}

const dialog = ref({ open: false, action: '', preset: {} })
function act(action, preset = {}) {
  dialog.value = { open: true, action, preset }
}
function setMode(m) {
  if (m !== mode.value) act('antiAbuseMode', { mode: m })
}

function refresh() {
  setTimeout(() => {
    loadOverview()
    loadIps()
    loadFlagged()
  }, 500)
}

let off = null
onMounted(() => {
  loadOverview()
  loadIps()
  loadFlagged()
  off = bl.events.on('beaconlabs:changed', refresh)
})
onUnmounted(() => {
  clearTimeout(timer)
  if (off) off()
})
</script>

<template>
  <div class="bl-tab-body">
    <section class="card bl-metrics bl-metrics-7" :aria-label="t('beaconlabs.antiabuse.Figures')">
      <template v-if="overview">
        <div v-for="s in stats" :key="s.key" class="bl-metric">
          <span class="bl-metric-label" v-text="t('beaconlabs.antiabuse.stats.' + s.key)" />
          <span class="bl-metric-value" v-text="s.value === null ? '-' : s.value.toLocaleString()" />
        </div>
      </template>
      <bl-state v-else-if="overviewError" :error="overviewError" class="bl-metric-empty" @retry="loadOverview()" />
      <div v-else class="bl-metric-empty"><span class="skeleton" style="width: 60%" /></div>
    </section>

    <section class="card bl-bar">
      <div class="bl-bar-main">
        <span class="bl-bar-label" v-text="t('beaconlabs.antiabuse.DefenseMode')" />
        <div class="segmented" role="radiogroup" :aria-label="t('beaconlabs.antiabuse.DefenseMode')">
          <button v-for="m in DEFENSE_MODES" :key="m" type="button" role="radio" :aria-checked="mode === m" :class="['segment', mode === m ? 'active' : '']" :disabled="!bl.canAct.value && mode !== m" @click="setMode(m)">
            <span :class="['status-dot', mode === m ? (m === 'attack' ? 'is-error' : m === 'elevated' ? 'is-installing' : 'is-online') : '']" />
            {{ t('beaconlabs.mode.' + m) }}
          </button>
        </div>
        <span class="bl-bar-text" v-text="overview && !overview.moduleEnabled ? t('beaconlabs.antiabuse.ModuleOff') : t('beaconlabs.antiabuse.modeHint.' + mode)" />
      </div>
      <btn v-if="bl.canManage.value" :disabled="!bl.canAct.value" @click="act('antiAbuseBlacklist', {})"><icon name="bl-antiabuse" />{{ t('beaconlabs.antiabuse.ListTarget') }}</btn>
    </section>

    <section v-if="bl.canIps.value" class="card table-card">
      <div class="card-header bl-card-header-pad bl-card-toolbar">
        <h2 class="card-title" v-text="t('beaconlabs.antiabuse.IpCache')" />
        <div class="segmented" role="radiogroup" :aria-label="t('beaconlabs.antiabuse.IpCache')">
          <button v-for="f in IP_FILTERS" :key="f || 'all'" type="button" role="radio" :aria-checked="ipFilter === f" :class="['segment', ipFilter === f ? 'active' : '']" @click="ipFilter = f" v-text="t('beaconlabs.antiabuse.filter.' + (f || 'all'))" />
        </div>
        <label class="search-input bl-card-search">
          <icon name="search" />
          <span class="sr-only" v-text="t('beaconlabs.antiabuse.SearchIp')" />
          <input v-model="ipSearch" type="search" :placeholder="t('beaconlabs.antiabuse.SearchIp')" />
        </label>
      </div>
      <bl-state v-if="ipError" :error="ipError" class="bl-pad" @retry="loadIps()" />
      <bl-state v-else-if="!ipLoading && ips.length === 0" :empty="t('beaconlabs.antiabuse.NoIps')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="ipLoading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.IP')" />
            <th scope="col" class="num" v-text="t('beaconlabs.antiabuse.Score')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.antiabuse.Origin')" />
            <th scope="col" v-text="t('beaconlabs.Status')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.antiabuse.Checked')" />
            <th v-if="bl.canManage.value" scope="col" class="actions-col"><span class="sr-only" v-text="t('beaconlabs.Actions')" /></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="ip in ips" :key="ip.ip">
            <td class="name-cell"><router-link class="bl-cell-title value" :to="{ query: { ...route.query, ip: ip.ip } }" :title="t('beaconlabs.antiabuse.IpDetails')" v-text="ip.ip" /></td>
            <td class="num"><span :class="['value', 'bl-score', scoreTone(ip.confidenceScore) ? 'is-' + scoreTone(ip.confidenceScore) : '']" v-text="ip.confidenceScore" /></td>
            <td class="hide-sm truncate" :title="ip.info && [ip.info.isp, ip.info.usageType].filter(Boolean).join(' · ')" v-text="ipOrigin(ip.info) || '-'" />
            <td>
              <span v-if="ip.blacklisted" class="badge badge-dot badge-error" v-text="t('beaconlabs.antiabuse.Blacklisted')" />
              <span v-else-if="ip.whitelisted" class="badge badge-dot badge-success" v-text="t('beaconlabs.antiabuse.Whitelisted')" />
              <span v-else class="badge" v-text="t('beaconlabs.antiabuse.Cached')" />
            </td>
            <td class="hide-md" :title="ip.lastChecked ? formatDateTime(ip.lastChecked, locale) : ''" v-text="ip.lastChecked ? formatRelativeTime(ip.lastChecked, locale) : '-'" />
            <td v-if="bl.canManage.value" class="actions-col">
              <div class="bl-row-actions">
                <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act(ip.blacklisted ? 'antiAbuseBlacklist' : 'antiAbuseWhitelist', { target: ip.ip, enabled: !(ip.blacklisted || ip.whitelisted) })" v-text="ip.blacklisted ? t('beaconlabs.antiabuse.Unblock') : ip.whitelisted ? t('beaconlabs.antiabuse.Untrust') : t('beaconlabs.antiabuse.Trust')" />
                <button v-if="!ip.blacklisted && !ip.whitelisted" type="button" class="bl-link-btn is-danger" :disabled="!bl.canAct.value" @click="act('antiAbuseBlacklist', { target: ip.ip, enabled: true })" v-text="t('beaconlabs.antiabuse.Block')" />
                <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('screenClean', { target: ip.ip })" v-text="t('beaconlabs.antiabuse.Clean')" />
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="ipOffset" :total="ipTotal" :limit="LIMIT" />
    </section>

    <section class="card table-card">
      <div class="card-header bl-card-header-pad">
        <h2 class="card-title" v-text="t('beaconlabs.antiabuse.Flagged')" />
        <span class="bl-card-meta" v-text="t('beaconlabs.antiabuse.FlaggedHint')" />
      </div>
      <bl-state v-if="flaggedError" :error="flaggedError" class="bl-pad" @retry="loadFlagged()" />
      <bl-state v-else-if="!flaggedLoading && flagged.length === 0" :empty="t('beaconlabs.antiabuse.NoFlagged')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="flaggedLoading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.Player')" />
            <th scope="col" class="num" v-text="t('beaconlabs.antiabuse.MaxScore')" />
            <th scope="col" class="num hide-sm" v-text="t('beaconlabs.players.Playtime')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.antiabuse.LastJoined')" />
            <th v-if="bl.canManage.value" scope="col" class="actions-col"><span class="sr-only" v-text="t('beaconlabs.Actions')" /></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in flagged" :key="p.uuid">
            <td class="name-cell">
              <div class="bl-player-cell">
                <bl-head :uuid="p.uuid" :name="p.name" :size="24" />
                <div class="bl-player-cell-text">
                  <router-link class="bl-cell-title truncate" :to="{ query: { tab: 'antiabuse', player: p.uuid } }" v-text="p.name || p.uuid" />
                  <span v-if="p.wasKicked" class="bl-cell-sub" v-text="t('beaconlabs.antiabuse.WasKicked')" />
                </div>
              </div>
            </td>
            <td class="num"><span :class="['value', 'bl-score', scoreTone(p.maxScore) ? 'is-' + scoreTone(p.maxScore) : '']" v-text="p.maxScore" /></td>
            <td class="num value hide-sm" v-text="formatHours(p.totalPlaytimeMs)" />
            <td class="hide-sm" v-text="p.lastJoined ? formatRelativeTime(p.lastJoined, locale) : '-'" />
            <td v-if="bl.canManage.value" class="actions-col">
              <div class="bl-row-actions">
                <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('screenForce', { player: p.name })" v-text="t('beaconlabs.antiabuse.Screen')" />
                <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('antiAbuseWhitelist', { target: p.name, enabled: true })" v-text="t('beaconlabs.antiabuse.Trust')" />
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="flaggedOffset" :total="flaggedTotal" :limit="LIMIT" />
    </section>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="refresh" />
  </div>
</template>
