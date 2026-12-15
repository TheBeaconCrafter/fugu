<script setup>
import { ref, computed, watch, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import { useRoute } from 'vue-router'
import BlActionDialog from './BlActionDialog.vue'
import BlBars from './BlBars.vue'
import BlDrawer from './BlDrawer.vue'
import BlHead from './BlHead.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { cachedName, resolveNames } from './names'
import { REPORT_TONES, STATE_TONES, formatDuration, formatHours, punishmentState, remaining, stripAnsi } from '@/utils/beaconlabs'
import { ipOrigin, isOnlineUUID, otherNames, punishmentBreakdown, scoreTone } from '@/utils/beaconlabsInsights'
import { formatDateTime, formatRelativeTime, normalizeLocale } from '@/utils/format'

// Profile of one player: facts, active punishments, actions and the data the
// plugin keeps about them, one section at a time.
const props = defineProps({
  uuid: { type: String, default: () => '' }
})
const emit = defineEmits(['close'])
const { t, locale } = useI18n()
const bl = useBeaconLabs()
const events = inject('events')
const route = useRoute()

const profile = ref(null)
const details = ref(null)
const error = ref(null)
const section = ref('punishments')
const sectionData = ref(null)
const sectionError = ref(null)
const sectionLoading = ref(false)

const sections = computed(() => {
  const list = ['punishments', 'reports', 'sessions']
  if (bl.canIps.value) list.push('ips', 'alts')
  list.push('friends', 'settings', 'chatlog')
  return list
})
// counts shown next to the section names when known
const sectionCounts = computed(() => {
  const d = details.value
  const p = profile.value
  if (!p) return {}
  return {
    punishments: p.punishments || 0,
    reports: p.reports || 0,
    friends: d ? d.friends : undefined
  }
})
const player = computed(() => (profile.value && profile.value.player) || null)
const name = computed(() => (player.value && player.value.name) || cachedName(props.uuid))

async function load() {
  error.value = null
  const path = '/players/' + encodeURIComponent(props.uuid)
  // the details are extra: an older plugin without some tables still shows the profile
  const extra = bl.fetch(path + '/details').catch(() => null)
  try {
    profile.value = await bl.fetch(path)
  } catch (e) {
    profile.value = null
    error.value = e
  }
  details.value = await extra
  loadSection()
}

const sectionPaths = {
  punishments: '/punishments',
  reports: '/reports',
  sessions: '/sessions',
  friends: '/friends',
  settings: '/settings',
  ips: '/ips',
  alts: '/alts',
  chatlog: '/chatlog'
}

let seq = 0
async function loadSection() {
  const mine = ++seq
  sectionLoading.value = true
  sectionError.value = null
  sectionData.value = null
  try {
    const params = ['punishments', 'reports', 'sessions', 'ips'].indexOf(section.value) !== -1 ? { limit: 100 } : {}
    const data = await bl.fetch('/players/' + encodeURIComponent(props.uuid) + sectionPaths[section.value], params, { proxy: section.value === 'chatlog' })
    if (mine === seq) sectionData.value = data
    // alts and friends can be players the profile tables have no name for
    if (Array.isArray(data)) resolveNames(bl.fetch, data.filter(r => r && r.uuid && !r.name).map(r => r.uuid))
  } catch (e) {
    if (mine === seq) sectionError.value = e
  } finally {
    if (mine === seq) sectionLoading.value = false
  }
}

watch(() => props.uuid, uuid => {
  if (uuid) {
    section.value = 'punishments'
    details.value = null
    load()
  }
}, { immediate: true })
watch(section, loadSection)

const rows = computed(() => {
  const d = sectionData.value
  if (!d) return []
  if (Array.isArray(d)) return d
  if (Array.isArray(d.items)) return d.items
  return []
})
const settingsRows = computed(() => {
  const d = sectionData.value
  if (!d || section.value !== 'settings' || Array.isArray(d)) return []
  return Object.keys(d).sort().map(k => ({ key: k, value: d[k] }))
})

// summary of the details endpoint
const online = computed(() => isOnlineUUID(props.uuid))
const sessions = computed(() => (details.value && details.value.sessions) || null)
const aliases = computed(() => otherNames(details.value && details.value.knownNames, name.value))
const breakdown = computed(() => punishmentBreakdown(details.value && details.value.punishmentCounts))
const dayFormat = computed(() => new Intl.DateTimeFormat(normalizeLocale(locale.value), { weekday: 'short', day: 'numeric', month: 'short' }))
const shortDay = computed(() => new Intl.DateTimeFormat(normalizeLocale(locale.value), { day: 'numeric', month: 'short' }))
const dayLabels = computed(() => {
  const s = sessions.value
  if (!s) return []
  // noon of each day, so a daylight saving change never shifts the label
  return s.perDayMs.map((_, i) => dayFormat.value.format(new Date(s.firstDayAt + i * 86400000 + 43200000)))
})
const tickLabels = computed(() => {
  const s = sessions.value
  if (!s) return []
  return s.perDayMs.map((_, i) => shortDay.value.format(new Date(s.firstDayAt + i * 86400000 + 43200000)))
})
function ipLink(ip) {
  const query = { ...route.query, ip }
  delete query.player
  return { query }
}
function playerLink(uuid) {
  return { query: { ...route.query, player: uuid } }
}

// actions
const dialog = ref({ open: false, action: '', preset: {} })
function act(action, extra = {}) {
  dialog.value = { open: true, action, preset: { player: name.value, ...extra } }
}
function onDone() {
  load()
}

async function resetLegal() {
  events.emit('confirm', { title: t('beaconlabs.legal.ResetOneTitle', { name: name.value }), body: t('beaconlabs.legal.ResetOneBody') }, {
    text: t('beaconlabs.legal.Reset'),
    color: 'error',
    action: async () => {
      await bl.api.beaconlabs.resetLegal({ playerUuid: props.uuid })
      load()
    }
  })
}

function activeLine(p) {
  const left = remaining(p)
  const time = left === Infinity ? t('beaconlabs.Permanent') : t('beaconlabs.TimeLeft', { time: formatDuration(left) })
  return [time, p.reason].filter(Boolean).join(' · ')
}
</script>

<template>
  <bl-drawer :open="!!uuid" :title="name || t('beaconlabs.Player')" @close="emit('close')">
    <template #leading>
      <bl-head class="bl-drawer-head" :uuid="uuid" :name="name" :size="40" />
    </template>
    <template #subtitle>
      <p class="bl-drawer-subtitle bl-uuid">
        <span class="truncate" v-text="uuid" />
        <copy-button :text="uuid" />
      </p>
    </template>

    <bl-state v-if="error" :error="error" @retry="load()" />
    <template v-else-if="profile">
      <div class="bl-badges">
        <span v-if="profile.activeBan" class="badge badge-dot badge-error" v-text="t('beaconlabs.players.Banned')" />
        <span v-if="profile.activeMute" class="badge badge-dot badge-warning" v-text="t('beaconlabs.players.Muted')" />
        <span v-if="profile.whitelisted" class="badge badge-dot badge-info" v-text="t('beaconlabs.players.Whitelisted')" />
        <span v-if="profile.legalAccepted" class="badge" v-text="t('beaconlabs.players.LegalAccepted')" />
        <span v-if="!profile.activeBan && !profile.activeMute" class="badge badge-dot badge-success" v-text="t('beaconlabs.players.Clean')" />
        <span v-if="!online" class="badge" :title="t('beaconlabs.players.OfflineModeHint')" v-text="t('beaconlabs.players.OfflineMode')" />
        <span v-if="details && details.screeningForced" class="badge badge-warning" v-text="t('beaconlabs.players.ScreeningForced')" />
      </div>

      <dl class="bl-facts bl-facts-grid">
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.Playtime')" /><dd class="value" v-text="formatHours(player.totalPlaytimeMs)" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.LastSeen')" /><dd :title="player.lastSeen ? formatDateTime(player.lastSeen, locale) : ''" v-text="player.lastSeen ? formatRelativeTime(player.lastSeen, locale) : '-'" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.FirstJoin')" /><dd :title="player.firstJoin ? formatDateTime(player.firstJoin, locale) : ''" v-text="player.firstJoin ? formatRelativeTime(player.firstJoin, locale) : '-'" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.LastProxy')" /><dd class="truncate" v-text="player.lastProxy || '-'" /></div>
        <template v-if="details">
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.Sessions30d')" /><dd class="value" v-text="sessions.count.toLocaleString()" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.Logins30d')" /><dd class="value" :title="details.lastLogin ? formatDateTime(details.lastLogin, locale) : ''" v-text="details.logins30d.toLocaleString()" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.AvgSession')" /><dd class="value" v-text="sessions.count ? formatDuration(sessions.averageMs) : '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.LongestSession')" /><dd class="value" v-text="sessions.count ? formatDuration(sessions.longestMs) : '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.ReportsAgainstBy')" /><dd class="value" v-text="details.reportsAgainst + ' / ' + details.reportsBy" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.players.Screening')" /><dd class="truncate" :title="details.lastScreening ? formatDateTime(details.lastScreening, locale) : ''" v-text="details.screeningPasses ? t('beaconlabs.players.Passes', { n: details.screeningPasses }, details.screeningPasses) : t('beaconlabs.players.NeverScreened')" /></div>
        </template>
        <template v-else>
          <div class="bl-fact"><dt v-text="t('beaconlabs.tabs.punishments')" /><dd class="value" v-text="profile.punishments || 0" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.tabs.reports')" /><dd class="value" v-text="profile.reports || 0" /></div>
        </template>
      </dl>

      <p v-if="breakdown.length" class="bl-inline-meta">
        <span class="bl-inline-label" v-text="t('beaconlabs.players.History')" />
        <span v-for="b in breakdown" :key="b.type" class="bl-inline-item"><span class="value" v-text="b.n" /> {{ t('beaconlabs.typesCount.' + b.type, b.n) }}</span>
      </p>
      <p v-if="aliases.length" class="bl-inline-meta">
        <span class="bl-inline-label" v-text="t('beaconlabs.players.AlsoKnownAs')" />
        <span v-for="a in aliases" :key="a.name" class="bl-inline-item" :title="a.lastSeen ? formatDateTime(a.lastSeen, locale) : ''" v-text="a.name" />
      </p>

      <bl-bars
        v-if="sessions"
        class="bl-drawer-chart"
        :values="sessions.perDayMs"
        :labels="dayLabels"
        :ticks="[0, sessions.perDayMs.length - 1]"
        :tick-labels="tickLabels"
        :format="formatDuration"
        :title="t('beaconlabs.players.Playtime30d')"
        :summary="formatDuration(sessions.totalMs)"
        :current="sessions.perDayMs.length - 1"
      />

      <div v-if="profile.activeBan" class="bl-active">
        <span class="badge badge-error" v-text="t('beaconlabs.types.ban')" />
        <span class="bl-active-text truncate" v-text="activeLine(profile.activeBan)" />
        <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('unban')" v-text="t('beaconlabs.actions.unban')" />
      </div>
      <div v-if="profile.activeMute" class="bl-active">
        <span class="badge badge-warning" v-text="t('beaconlabs.types.mute')" />
        <span class="bl-active-text truncate" v-text="activeLine(profile.activeMute)" />
        <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('unmute')" v-text="t('beaconlabs.actions.unmute')" />
      </div>

      <div v-if="bl.canManage.value" class="bl-drawer-actions">
        <div class="bl-action-row">
          <btn color="error" :disabled="!bl.canAct.value" @click="act('ban')"><icon name="bl-punishments" />{{ t('beaconlabs.actions.ban') }}</btn>
          <btn :disabled="!bl.canAct.value" @click="act('mute')">{{ t('beaconlabs.actions.mute') }}</btn>
          <btn :disabled="!bl.canAct.value" @click="act('kick')">{{ t('beaconlabs.actions.kick') }}</btn>
          <btn :disabled="!bl.canAct.value" @click="act('warn')">{{ t('beaconlabs.actions.warn') }}</btn>
        </div>
        <div class="bl-action-links">
          <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act(profile.whitelisted ? 'whitelistRemove' : 'whitelistAdd')" v-text="profile.whitelisted ? t('beaconlabs.actions.whitelistRemove') : t('beaconlabs.actions.whitelistAdd')" />
          <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('send')" v-text="t('beaconlabs.actions.send')" />
          <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="act('screenForce')" v-text="t('beaconlabs.actions.screenForce')" />
          <button v-if="profile.legalAccepted" type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="resetLegal()" v-text="t('beaconlabs.legal.Reset')" />
          <button type="button" class="bl-link-btn is-danger" :disabled="!bl.canAct.value" @click="act('clearPunishments')" v-text="t('beaconlabs.actions.clearPunishments')" />
        </div>
        <p v-if="bl.readOnly.value" class="bl-hint"><icon name="lock" />{{ t('beaconlabs.ActionsReadOnly') }}</p>
      </div>

      <div class="bl-chips" role="tablist" :aria-label="t('beaconlabs.players.Data')">
        <button v-for="s in sections" :key="s" type="button" role="tab" :aria-selected="section === s" :class="['bl-chip', section === s ? 'active' : '']" @click="section = s">
          {{ t('beaconlabs.players.sections.' + s) }}<span v-if="sectionCounts[s]" class="bl-chip-count" v-text="sectionCounts[s]" />
        </button>
      </div>

      <div class="bl-section" role="tabpanel">
        <bl-state v-if="sectionError" :error="sectionError" @retry="loadSection()" />
        <div v-else-if="sectionLoading" class="bl-section-loading" aria-busy="true">
          <span v-for="i in 3" :key="i" class="skeleton" />
        </div>

        <template v-else-if="section === 'punishments'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.punishments.None')" />
          <ul v-else class="bl-list">
            <li v-for="p in rows" :key="p.id" class="bl-list-item">
              <div class="bl-list-line">
                <span :class="['badge', STATE_TONES[punishmentState(p)] ? 'badge-' + STATE_TONES[punishmentState(p)] : '']" v-text="t('beaconlabs.types.' + p.type)" />
                <router-link class="bl-list-title truncate" :to="{ query: { tab: 'punishments', punishment: p.id } }" v-text="p.reason || t('beaconlabs.NoReason')" />
                <span class="bl-list-meta" v-text="formatRelativeTime(p.startTime, locale)" />
              </div>
              <p class="bl-list-sub truncate" v-text="[t('beaconlabs.punishments.state.' + punishmentState(p)), punishmentState(p) !== 'permanent' && p.durationMs > 0 ? formatDuration(p.durationMs) : '', t('beaconlabs.By', { name: p.issuerName || '-' })].filter(Boolean).join(' · ')" />
            </li>
          </ul>
        </template>

        <template v-else-if="section === 'reports'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.reports.None')" />
          <ul v-else class="bl-list">
            <li v-for="r in rows" :key="r.id" class="bl-list-item">
              <div class="bl-list-line">
                <span :class="['badge', 'badge-dot', REPORT_TONES[r.status] ? 'badge-' + REPORT_TONES[r.status] : '']" v-text="t('beaconlabs.reportStatus.' + r.status)" />
                <router-link class="bl-list-title truncate" :to="{ query: { tab: 'reports', report: r.id } }" v-text="r.reason || t('beaconlabs.NoReason')" />
                <span class="bl-list-meta" v-text="formatRelativeTime(r.reportTime, locale)" />
              </div>
              <p class="bl-list-sub truncate" v-text="r.reportedUuid === uuid ? t('beaconlabs.reports.ReportedBy', { name: r.reporterName }) : t('beaconlabs.reports.Reported', { name: r.reportedName })" />
            </li>
          </ul>
        </template>

        <template v-else-if="section === 'sessions'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.players.NoSessions')" />
          <table v-else class="data-table bl-mini-table">
            <thead><tr><th scope="col" v-text="t('beaconlabs.players.Started')" /><th scope="col" v-text="t('beaconlabs.players.Ended')" /><th scope="col" class="num" v-text="t('beaconlabs.players.Length')" /></tr></thead>
            <tbody>
              <tr v-for="s in rows" :key="s.id">
                <td v-text="formatDateTime(s.startTime, locale)" />
                <td v-text="s.endTime ? formatDateTime(s.endTime, locale) : t('beaconlabs.players.Online')" />
                <td class="num value" v-text="formatDuration(s.durationMs)" />
              </tr>
            </tbody>
          </table>
        </template>

        <template v-else-if="section === 'friends'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.players.NoFriends')" />
          <ul v-else class="bl-list">
            <li v-for="f in rows" :key="f.uuid" class="bl-list-item">
              <div class="bl-list-line">
                <bl-head :uuid="f.uuid" :name="f.name || cachedName(f.uuid)" :size="20" />
                <router-link class="bl-list-title truncate" :to="playerLink(f.uuid)" v-text="f.name || cachedName(f.uuid) || f.uuid" />
                <span class="badge" v-text="t('beaconlabs.friend.' + (f.status === 'accepted' ? 'mutual' : f.direction))" />
                <span class="bl-list-meta" v-text="f.createdAt ? formatRelativeTime(f.createdAt, locale) : ''" />
              </div>
            </li>
          </ul>
        </template>

        <template v-else-if="section === 'settings'">
          <bl-state v-if="settingsRows.length === 0" :empty="t('beaconlabs.players.NoSettings')" />
          <dl v-else class="bl-facts bl-facts-grid">
            <div v-for="s in settingsRows" :key="s.key" class="bl-fact"><dt class="truncate" v-text="s.key" /><dd class="truncate" v-text="s.value" /></div>
          </dl>
        </template>

        <template v-else-if="section === 'ips'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.players.NoIps')" />
          <ul v-else class="bl-list">
            <li v-for="ip in rows" :key="ip.id" class="bl-list-item">
              <div class="bl-list-line">
                <router-link class="bl-list-title bl-mono truncate" :to="ipLink(ip.ip)" v-text="ip.ip" />
                <span v-if="ip.cached && ip.cached.blacklisted" class="badge badge-error" v-text="t('beaconlabs.antiabuse.Blacklisted')" />
                <span v-else-if="ip.cached && ip.cached.whitelisted" class="badge badge-success" v-text="t('beaconlabs.antiabuse.Whitelisted')" />
                <span v-if="ip.wasKicked" class="badge badge-warning" v-text="t('beaconlabs.players.Kicked')" />
                <span class="bl-list-meta" :title="ip.timestamp ? formatDateTime(ip.timestamp, locale) : ''" v-text="ip.timestamp ? formatRelativeTime(ip.timestamp, locale) : '-'" />
              </div>
              <p class="bl-list-sub bl-list-sub-line">
                <template v-if="ip.cached">
                  <span :class="['value', 'bl-score', scoreTone(ip.cached.confidenceScore) ? 'is-' + scoreTone(ip.cached.confidenceScore) : '']" v-text="t('beaconlabs.antiabuse.ScoreN', { n: ip.cached.confidenceScore })" />
                  <span class="truncate" :title="ip.cached.info.isp" v-text="[ipOrigin(ip.cached.info), ip.cached.info.usageType].filter(Boolean).join(' · ') || t('beaconlabs.antiabuse.NoDetails')" />
                </template>
                <span v-else v-text="t('beaconlabs.antiabuse.NotChecked')" />
              </p>
            </li>
          </ul>
        </template>

        <template v-else-if="section === 'alts'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.players.NoAlts')" />
          <template v-else>
            <p class="bl-hint" v-text="t('beaconlabs.players.AltsHint')" />
            <ul class="bl-list">
              <li v-for="a in rows" :key="a.uuid" class="bl-list-item">
                <div class="bl-list-line">
                  <bl-head :uuid="a.uuid" :name="a.name || cachedName(a.uuid)" :size="20" />
                  <router-link class="bl-list-title truncate" :to="playerLink(a.uuid)" v-text="a.name || cachedName(a.uuid) || a.uuid" />
                  <span v-if="a.banned" class="badge badge-error" v-text="t('beaconlabs.players.Banned')" />
                  <span v-if="a.muted" class="badge badge-warning" v-text="t('beaconlabs.players.Muted')" />
                  <span class="bl-list-meta" :title="a.lastSeen ? formatDateTime(a.lastSeen, locale) : ''" v-text="a.lastSeen ? formatRelativeTime(a.lastSeen, locale) : '-'" />
                </div>
                <p class="bl-list-sub truncate" :title="a.sharedIps.join(', ')" v-text="t('beaconlabs.players.SharedIps', { n: a.sharedIps.length, ips: a.sharedIps.slice(0, 3).join(', ') }, a.sharedIps.length)" />
              </li>
            </ul>
          </template>
        </template>

        <template v-else-if="section === 'chatlog'">
          <bl-state v-if="!sectionData || !sectionData.lines || sectionData.lines.length === 0" :empty="t('beaconlabs.players.NoChat')" />
          <template v-else>
            <p v-if="sectionData.truncated" class="bl-hint" v-text="t('beaconlabs.players.ChatTruncated')" />
            <pre class="bl-console bl-chatlog"><template v-for="(line, i) in sectionData.lines" :key="i">{{ stripAnsi(line) }}
</template></pre>
          </template>
        </template>
      </div>
    </template>
    <div v-else class="bl-section-loading" aria-busy="true">
      <span v-for="i in 4" :key="i" class="skeleton" />
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="onDone" />
  </bl-drawer>
</template>
