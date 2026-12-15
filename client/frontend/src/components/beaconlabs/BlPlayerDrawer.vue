<script setup>
import { ref, computed, watch, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlDrawer from './BlDrawer.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { REPORT_TONES, STATE_TONES, formatDuration, formatHours, punishmentState, remaining, stripAnsi } from '@/utils/beaconlabs'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Profile of one player: facts, active punishments, actions and the data the
// plugin keeps about them, one section at a time.
const props = defineProps({
  uuid: { type: String, default: () => '' }
})
const emit = defineEmits(['close'])
const { t, locale } = useI18n()
const bl = useBeaconLabs()
const events = inject('events')

const profile = ref(null)
const error = ref(null)
const section = ref('punishments')
const sectionData = ref(null)
const sectionError = ref(null)
const sectionLoading = ref(false)

const sections = computed(() => {
  const list = ['punishments', 'reports', 'sessions', 'friends', 'settings']
  if (bl.canIps.value) list.push('ips')
  list.push('chatlog')
  return list
})
const player = computed(() => (profile.value && profile.value.player) || null)
const name = computed(() => (player.value && player.value.name) || '')

async function load() {
  error.value = null
  try {
    profile.value = await bl.fetch('/players/' + encodeURIComponent(props.uuid))
  } catch (e) {
    profile.value = null
    error.value = e
  }
  loadSection()
}

const sectionPaths = {
  punishments: '/punishments',
  reports: '/reports',
  sessions: '/sessions',
  friends: '/friends',
  settings: '/settings',
  ips: '/ips',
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
  } catch (e) {
    if (mine === seq) sectionError.value = e
  } finally {
    if (mine === seq) sectionLoading.value = false
  }
}

watch(() => props.uuid, uuid => {
  if (uuid) {
    section.value = 'punishments'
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
      </div>

      <dl class="bl-facts bl-facts-compact">
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.Playtime')" /><dd class="value" v-text="formatHours(player.totalPlaytimeMs)" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.FirstJoin')" /><dd v-text="player.firstJoin ? formatDateTime(player.firstJoin, locale) : '-'" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.LastSeen')" /><dd :title="player.lastSeen ? formatDateTime(player.lastSeen, locale) : ''" v-text="player.lastSeen ? formatRelativeTime(player.lastSeen, locale) : '-'" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.players.LastProxy')" /><dd class="truncate" v-text="player.lastProxy || '-'" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.tabs.punishments')" /><dd class="value" v-text="profile.punishments || 0" /></div>
        <div class="bl-fact"><dt v-text="t('beaconlabs.tabs.reports')" /><dd class="value" v-text="profile.reports || 0" /></div>
      </dl>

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

      <div class="segmented bl-drawer-sections" role="tablist" :aria-label="t('beaconlabs.players.Data')">
        <button v-for="s in sections" :key="s" type="button" role="tab" :aria-selected="section === s" :class="['segment', section === s ? 'active' : '']" @click="section = s" v-text="t('beaconlabs.players.sections.' + s)" />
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
                <router-link class="bl-list-title truncate" :to="{ query: { tab: 'players', player: f.uuid } }" v-text="f.name || f.uuid" />
                <span class="badge" v-text="t('beaconlabs.friend.' + (f.status === 'accepted' ? 'mutual' : f.direction))" />
                <span class="bl-list-meta" v-text="f.createdAt ? formatRelativeTime(f.createdAt, locale) : ''" />
              </div>
            </li>
          </ul>
        </template>

        <template v-else-if="section === 'settings'">
          <bl-state v-if="settingsRows.length === 0" :empty="t('beaconlabs.players.NoSettings')" />
          <dl v-else class="bl-facts bl-facts-compact">
            <div v-for="s in settingsRows" :key="s.key" class="bl-fact"><dt class="truncate" v-text="s.key" /><dd class="truncate" v-text="s.value" /></div>
          </dl>
        </template>

        <template v-else-if="section === 'ips'">
          <bl-state v-if="rows.length === 0" :empty="t('beaconlabs.players.NoIps')" />
          <table v-else class="data-table bl-mini-table">
            <thead><tr><th scope="col" v-text="t('beaconlabs.IP')" /><th scope="col" v-text="t('beaconlabs.players.Seen')" /><th scope="col"><span class="sr-only" v-text="t('beaconlabs.players.Kicked')" /></th></tr></thead>
            <tbody>
              <tr v-for="ip in rows" :key="ip.id">
                <td><router-link class="value" :to="{ query: { tab: 'players', q: ip.ip } }" v-text="ip.ip" /></td>
                <td v-text="formatDateTime(ip.timestamp, locale)" />
                <td class="num"><span v-if="ip.wasKicked" class="badge badge-warning" v-text="t('beaconlabs.players.Kicked')" /></td>
              </tr>
            </tbody>
          </table>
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
