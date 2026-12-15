<script setup>
import { ref, computed, watch, inject, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Toggle from '@/components/ui/Toggle.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlDrawer from './BlDrawer.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { PUNISHMENT_TYPES, STATE_TONES, formatDuration, punishmentState, remaining } from '@/utils/beaconlabs'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const LIMIT = 50
const emit = defineEmits(['close-detail'])
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const events = inject('events')
const bl = useBeaconLabs()

const type = ref('')
const activeOnly = ref(false)
const search = ref('')
const offset = ref(0)
const items = ref([])
const total = ref(0)
const loading = ref(true)
const error = ref(null)

let seq = 0
async function load() {
  const mine = ++seq
  loading.value = true
  error.value = null
  try {
    const res = await bl.fetch('/punishments', { type: type.value, active: activeOnly.value ? 'true' : '', search: search.value.trim(), limit: LIMIT, offset: offset.value })
    if (mine !== seq) return
    items.value = res.items || []
    total.value = res.total || 0
  } catch (e) {
    if (mine === seq) error.value = e
  } finally {
    if (mine === seq) loading.value = false
  }
}

let timer = null
watch(search, () => {
  clearTimeout(timer)
  timer = setTimeout(() => { offset.value = 0; load() }, 250)
})
watch([type, activeOnly], () => { offset.value = 0; load() })
watch(offset, load)

// detail drawer, ?punishment=<id>
const detailId = computed(() => (route.query.punishment ? String(route.query.punishment) : ''))
const detail = ref(null)
const detailError = ref(null)
watch(detailId, async id => {
  detail.value = null
  detailError.value = null
  if (!id) return
  const fromList = items.value.find(p => String(p.id) === id)
  if (fromList) detail.value = fromList
  try {
    detail.value = await bl.fetch('/punishments/' + encodeURIComponent(id))
  } catch (e) {
    if (!fromList) detailError.value = e
  }
}, { immediate: true })

function open(p) {
  router.push({ query: { ...route.query, punishment: p.id } })
}

function endLine(p) {
  const state = punishmentState(p)
  if (state === 'issued') return '-'
  if (state === 'permanent') return t('beaconlabs.Permanent')
  if (state === 'active') return t('beaconlabs.TimeLeft', { time: formatDuration(remaining(p)) })
  return p.endTime ? formatDateTime(p.endTime, locale.value) : '-'
}

function revoke(p) {
  events.emit('confirm', { title: t('beaconlabs.punishments.RevokeTitle', { type: t('beaconlabs.types.' + p.type), name: p.playerName }), body: t('beaconlabs.punishments.RevokeBody') }, {
    text: t('beaconlabs.punishments.Revoke'),
    action: async () => {
      detail.value = await bl.api.beaconlabs.revokePunishment(p.id)
      load()
    }
  })
}

function remove(p) {
  events.emit('confirm', { title: t('beaconlabs.punishments.DeleteTitle'), body: t('beaconlabs.punishments.DeleteBody', { name: p.playerName }) }, {
    text: t('beaconlabs.Delete'),
    color: 'error',
    icon: 'remove',
    action: async () => {
      await bl.api.beaconlabs.deletePunishment(p.id)
      emit('close-detail', 'punishment')
      load()
    }
  })
}

// lifting through the plugin keeps its broadcast and messages
const dialog = ref({ open: false, action: '', preset: {} })
function lift(p) {
  dialog.value = { open: true, action: p.type === 'ban' ? 'unban' : 'unmute', preset: { player: p.playerName } }
}
function newPunishment() {
  dialog.value = { open: true, action: 'ban', preset: {} }
}

let off = null
onMounted(() => {
  load()
  off = bl.events.on('beaconlabs:changed', () => load())
})
onUnmounted(() => {
  clearTimeout(timer)
  if (off) off()
})
</script>

<template>
  <div class="bl-tab-body">
    <div class="list-toolbar" role="search">
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('beaconlabs.punishments.Search')" />
        <input v-model="search" type="search" :placeholder="t('beaconlabs.punishments.Search')" @keydown.escape="search = ''" />
      </label>
      <div class="segmented" role="radiogroup" :aria-label="t('beaconlabs.Type')">
        <button type="button" role="radio" :aria-checked="type === ''" :class="['segment', type === '' ? 'active' : '']" @click="type = ''" v-text="t('beaconlabs.All')" />
        <button v-for="ty in PUNISHMENT_TYPES" :key="ty" type="button" role="radio" :aria-checked="type === ty" :class="['segment', type === ty ? 'active' : '']" @click="type = ty" v-text="t('beaconlabs.typesPlural.' + ty)" />
      </div>
      <toggle v-model="activeOnly" class="bl-toolbar-toggle" :label="t('beaconlabs.punishments.ActiveOnly')" />
      <btn v-if="bl.canManage.value" class="bl-toolbar-end" :disabled="!bl.canAct.value" @click="newPunishment()"><icon name="plus" />{{ t('beaconlabs.punishments.New') }}</btn>
    </div>

    <div class="card table-card">
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="load()" />
      <bl-state v-else-if="!loading && items.length === 0" :empty="search || type || activeOnly ? t('beaconlabs.NoMatches') : t('beaconlabs.punishments.None')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="loading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.Player')" />
            <th scope="col" v-text="t('beaconlabs.Type')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.action.Reason')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.punishments.IssuedBy')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.punishments.Issued')" />
            <th scope="col" v-text="t('beaconlabs.punishments.Ends')" />
          </tr>
        </thead>
        <tbody v-if="loading && items.length === 0">
          <tr v-for="i in 6" :key="i">
            <td><span class="skeleton" style="width: 50%" /></td>
            <td><span class="skeleton" style="width: 3rem" /></td>
            <td class="hide-sm"><span class="skeleton" style="width: 70%" /></td>
            <td class="hide-md"><span class="skeleton" style="width: 4rem" /></td>
            <td class="hide-md"><span class="skeleton" style="width: 5rem" /></td>
            <td><span class="skeleton" style="width: 4rem" /></td>
          </tr>
        </tbody>
        <tbody v-else>
          <tr v-for="p in items" :key="p.id" class="bl-click-row">
            <td class="name-cell">
              <button type="button" class="bl-row-link stretched-link" @click="open(p)"><span class="bl-cell-title truncate" v-text="p.playerName" /></button>
            </td>
            <td><span :class="['badge', STATE_TONES[punishmentState(p)] ? 'badge-dot badge-' + STATE_TONES[punishmentState(p)] : '']" :title="t('beaconlabs.punishments.state.' + punishmentState(p))" v-text="t('beaconlabs.types.' + p.type)" /></td>
            <td class="hide-sm bl-reason-cell"><span class="truncate" :title="p.reason" v-text="p.reason || '-'" /></td>
            <td class="hide-md truncate" v-text="p.issuerName || '-'" />
            <td class="hide-md" :title="formatDateTime(p.startTime, locale)" v-text="formatRelativeTime(p.startTime, locale)" />
            <td class="bl-nowrap" v-text="endLine(p)" />
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="offset" :total="total" :limit="LIMIT" />
    </div>

    <bl-drawer :open="!!detailId" :title="detail ? t('beaconlabs.punishments.DetailTitle', { type: t('beaconlabs.types.' + detail.type), name: detail.playerName }) : t('beaconlabs.punishments.Punishment')" :subtitle="detail ? '#' + detail.id : ''" @close="emit('close-detail', 'punishment')">
      <bl-state v-if="detailError" :error="detailError" :retry="false" />
      <template v-else-if="detail">
        <div class="bl-badges">
          <span :class="['badge', 'badge-dot', STATE_TONES[punishmentState(detail)] ? 'badge-' + STATE_TONES[punishmentState(detail)] : '']" v-text="t('beaconlabs.punishments.state.' + punishmentState(detail))" />
          <span v-if="detail.storedActive !== detail.active" class="badge" :title="t('beaconlabs.punishments.LazyHint')" v-text="t('beaconlabs.punishments.StoredActive')" />
        </div>
        <dl class="bl-facts bl-facts-compact">
          <div class="bl-fact"><dt v-text="t('beaconlabs.Player')" /><dd><router-link :to="{ query: { tab: 'players', player: detail.playerUuid } }" v-text="detail.playerName" /></dd></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.action.Reason')" /><dd class="bl-wrap" v-text="detail.reason || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.punishments.IssuedBy')" /><dd v-text="detail.issuerName || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.punishments.Issued')" /><dd v-text="formatDateTime(detail.startTime, locale)" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.action.Duration')" /><dd v-text="detail.permanent ? t('beaconlabs.Permanent') : (detail.durationMs > 0 ? formatDuration(detail.durationMs) : '-')" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.punishments.Ends')" /><dd v-text="endLine(detail)" /></div>
        </dl>
        <div v-if="bl.canManage.value" class="bl-drawer-actions">
          <div class="bl-action-row">
            <btn v-if="detail.active && (detail.type === 'ban' || detail.type === 'mute')" color="primary" :disabled="!bl.canAct.value" @click="lift(detail)">{{ t('beaconlabs.actions.' + (detail.type === 'ban' ? 'unban' : 'unmute')) }}</btn>
            <btn v-if="detail.active" :disabled="!bl.canAct.value" @click="revoke(detail)">{{ t('beaconlabs.punishments.Revoke') }}</btn>
            <btn color="error" :disabled="!bl.canAct.value" @click="remove(detail)"><icon name="remove" />{{ t('beaconlabs.Delete') }}</btn>
          </div>
          <p class="bl-hint" v-text="detail.active ? t('beaconlabs.punishments.LiftHint') : t('beaconlabs.punishments.DeleteHint')" />
          <p v-if="bl.readOnly.value" class="bl-hint"><icon name="lock" />{{ t('beaconlabs.ActionsReadOnly') }}</p>
        </div>
      </template>
    </bl-drawer>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="load()" />
  </div>
</template>
