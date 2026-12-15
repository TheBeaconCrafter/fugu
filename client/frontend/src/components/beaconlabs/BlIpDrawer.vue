<script setup>
import { ref, computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import CopyButton from '@/components/server/CopyButton.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlDrawer from './BlDrawer.vue'
import BlHead from './BlHead.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { cachedName, resolveNames } from './names'
import { categoryNames, scoreTone } from '@/utils/beaconlabsInsights'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// What is known about one IP address (needs beaconlabs.ips.view): the
// anti-abuse cache entry with the AbuseIPDB answer and the players seen on it.
const props = defineProps({
  ip: { type: String, default: () => '' }
})
const emit = defineEmits(['close'])
const { t, locale } = useI18n()
const route = useRoute()
const bl = useBeaconLabs()

const detail = ref(null)
const error = ref(null)

let seq = 0
async function load() {
  const mine = ++seq
  error.value = null
  detail.value = null
  try {
    const d = await bl.fetch('/ips/' + encodeURIComponent(props.ip))
    if (mine === seq) detail.value = d
    if (d && d.players) resolveNames(bl.fetch, d.players.filter(p => !p.name).map(p => p.uuid))
  } catch (e) {
    if (mine === seq) error.value = e
  }
}

watch(() => props.ip, ip => { if (ip) load() }, { immediate: true })

const cached = computed(() => (detail.value && detail.value.cached) || null)
const info = computed(() => (cached.value && cached.value.info) || null)
const minScore = computed(() => (bl.ctx.state && bl.ctx.state.plugin && bl.ctx.state.plugin.minConfidenceScore) || 75)
const tone = computed(() => (cached.value ? scoreTone(cached.value.confidenceScore, minScore.value) : ''))
const country = computed(() => {
  const i = info.value
  if (!i) return ''
  if (i.countryName && i.countryCode) return `${i.countryName} (${i.countryCode})`
  return i.countryName || i.countryCode || ''
})
const subtitle = computed(() => {
  const i = info.value
  if (!i) return ''
  return [i.countryCode, i.isp].filter(Boolean).join(' · ')
})

function playerLink(uuid) {
  const query = { ...route.query, player: uuid }
  delete query.ip
  return { query }
}

const dialog = ref({ open: false, action: '', preset: {} })
function act(action, preset = {}) {
  dialog.value = { open: true, action, preset: { target: props.ip, ...preset } }
}
function onDone() {
  setTimeout(load, 500)
}
</script>

<template>
  <bl-drawer :open="!!ip" :title="ip" @close="emit('close')">
    <template #subtitle>
      <p class="bl-drawer-subtitle bl-uuid">
        <span class="truncate" v-text="subtitle || t('beaconlabs.ip.Title')" />
        <copy-button :text="ip" />
      </p>
    </template>

    <bl-state v-if="error" :error="error" @retry="load()" />
    <template v-else-if="detail">
      <div class="bl-badges">
        <template v-if="cached">
          <span v-if="cached.blacklisted" class="badge badge-dot badge-error" v-text="t('beaconlabs.antiabuse.Blacklisted')" />
          <span v-else-if="cached.whitelisted" class="badge badge-dot badge-success" v-text="t('beaconlabs.antiabuse.Whitelisted')" />
          <span v-else-if="tone === 'error'" class="badge badge-dot badge-error" v-text="t('beaconlabs.ip.AboveThreshold')" />
          <span v-else class="badge badge-dot badge-success" v-text="t('beaconlabs.ip.BelowThreshold')" />
          <span v-if="info && info.isTor" class="badge badge-warning" v-text="t('beaconlabs.ip.Tor')" />
        </template>
        <span v-else class="badge" v-text="t('beaconlabs.antiabuse.NotChecked')" />
      </div>

      <template v-if="cached">
        <dl class="bl-facts bl-facts-grid">
          <div class="bl-fact"><dt v-text="t('beaconlabs.antiabuse.Score')" /><dd><span :class="['value', 'bl-score', tone ? 'is-' + tone : '']" v-text="cached.confidenceScore" /><span class="bl-fact-unit" v-text="'/ 100'" /></dd></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Reports')" /><dd class="value" :title="t('beaconlabs.ip.Reporters', { n: info.distinctUsers })" v-text="info.totalReports.toLocaleString()" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.LastReported')" /><dd :title="info.lastReportedAt ? formatDateTime(info.lastReportedAt, locale) : ''" v-text="info.lastReportedAt ? formatRelativeTime(info.lastReportedAt, locale) : '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.antiabuse.Checked')" /><dd :title="cached.lastChecked ? formatDateTime(cached.lastChecked, locale) : ''" v-text="cached.lastChecked ? formatRelativeTime(cached.lastChecked, locale) : '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Country')" /><dd class="truncate" :title="country" v-text="country || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Screening')" /><dd class="value" v-text="detail.screeningPasses.toLocaleString()" /></div>
        </dl>
        <dl class="bl-facts">
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Isp')" /><dd class="truncate" :title="info.isp" v-text="info.isp || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Usage')" /><dd class="truncate" :title="info.usageType" v-text="info.usageType || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.ip.Domain')" /><dd class="truncate" :title="info.domain" v-text="info.domain || '-'" /></div>
          <div v-if="info.hostnames && info.hostnames.length" class="bl-fact"><dt v-text="t('beaconlabs.ip.Hostnames')" /><dd class="truncate" :title="info.hostnames.join(', ')" v-text="info.hostnames.join(', ')" /></div>
        </dl>
      </template>
      <p v-else class="bl-hint" v-text="t('beaconlabs.ip.NotCheckedHint')" />

      <div v-if="bl.canManage.value" class="bl-action-links">
        <button v-if="!cached || !cached.blacklisted" type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('antiAbuseWhitelist', { enabled: !(cached && cached.whitelisted) })" v-text="cached && cached.whitelisted ? t('beaconlabs.antiabuse.Untrust') : t('beaconlabs.antiabuse.Trust')" />
        <button v-if="!cached || !cached.whitelisted" type="button" :class="['bl-link-btn', cached && cached.blacklisted ? '' : 'is-danger']" :disabled="!bl.canAct.value" @click="act('antiAbuseBlacklist', { enabled: !(cached && cached.blacklisted) })" v-text="cached && cached.blacklisted ? t('beaconlabs.antiabuse.Unblock') : t('beaconlabs.antiabuse.Block')" />
        <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('screenClean')" v-text="t('beaconlabs.antiabuse.Clean')" />
      </div>

      <section class="bl-drawer-block">
        <h3 class="bl-subtitle">{{ t('beaconlabs.ip.Players') }} <span class="bl-subtitle-count" v-text="detail.players.length" /></h3>
        <bl-state v-if="detail.players.length === 0" :empty="t('beaconlabs.ip.NoPlayers')" />
        <ul v-else class="bl-list">
          <li v-for="p in detail.players" :key="p.uuid" class="bl-list-item">
            <div class="bl-list-line">
              <bl-head :uuid="p.uuid" :name="p.name || cachedName(p.uuid)" :size="20" />
              <router-link class="bl-list-title truncate" :to="playerLink(p.uuid)" v-text="p.name || cachedName(p.uuid) || p.uuid" />
              <span v-if="p.banned" class="badge badge-error" v-text="t('beaconlabs.players.Banned')" />
              <span v-if="p.wasKicked" class="badge badge-warning" v-text="t('beaconlabs.players.Kicked')" />
              <span class="bl-list-meta" :title="p.lastUsed ? formatDateTime(p.lastUsed, locale) : ''" v-text="p.lastUsed ? formatRelativeTime(p.lastUsed, locale) : '-'" />
            </div>
            <p class="bl-list-sub truncate" v-text="t('beaconlabs.ip.Uses', { n: p.uses, first: p.firstUsed ? formatDateTime(p.firstUsed, locale) : '-' }, p.uses)" />
          </li>
        </ul>
      </section>

      <section v-if="info && info.reports && info.reports.length" class="bl-drawer-block">
        <h3 class="bl-subtitle" v-text="t('beaconlabs.ip.RecentReports')" />
        <ul class="bl-list">
          <li v-for="(r, i) in info.reports" :key="i" class="bl-list-item">
            <div class="bl-list-line">
              <span class="bl-list-title is-plain truncate" v-text="categoryNames(r.categories).join(', ') || t('beaconlabs.ip.Report')" />
              <span class="bl-list-meta" :title="r.reportedAt ? formatDateTime(r.reportedAt, locale) : ''" v-text="r.reportedAt ? formatRelativeTime(r.reportedAt, locale) : ''" />
            </div>
            <p v-if="r.comment" class="bl-list-sub bl-clamp" v-text="r.comment" />
          </li>
        </ul>
      </section>
    </template>
    <div v-else class="bl-section-loading" aria-busy="true">
      <span v-for="i in 4" :key="i" class="skeleton" />
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="onDone" />
  </bl-drawer>
</template>
