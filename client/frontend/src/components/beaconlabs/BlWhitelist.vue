<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { isValidPlayer } from '@/utils/beaconlabs'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const LIMIT = 50
const { t, locale } = useI18n()
const bl = useBeaconLabs()

const search = ref('')
const offset = ref(0)
const items = ref([])
const total = ref(0)
const loading = ref(true)
const error = ref(null)
const enabled = computed(() => !!(bl.ctx.state && bl.ctx.state.plugin && bl.ctx.state.plugin.whitelistEnabled))
const newPlayer = ref('')
const newPlayerError = ref(false)

let seq = 0
async function load() {
  const mine = ++seq
  loading.value = true
  error.value = null
  try {
    const res = await bl.fetch('/whitelist', { search: search.value.trim(), limit: LIMIT, offset: offset.value })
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
watch(offset, load)

const dialog = ref({ open: false, action: '', preset: {} })
function add() {
  newPlayerError.value = !isValidPlayer(newPlayer.value.trim())
  if (newPlayerError.value) return
  dialog.value = { open: true, action: 'whitelistAdd', preset: { player: newPlayer.value.trim() } }
}
function remove(row) {
  dialog.value = { open: true, action: 'whitelistRemove', preset: { player: row.playerName } }
}
function toggle() {
  dialog.value = { open: true, action: 'whitelist', preset: { enabled: !enabled.value } }
}
function onDone(action) {
  if (action === 'whitelistAdd') newPlayer.value = ''
  setTimeout(load, 500)
}

let off = null
onMounted(() => {
  load()
  off = bl.events.on('beaconlabs:changed', () => setTimeout(load, 500))
})
onUnmounted(() => {
  clearTimeout(timer)
  if (off) off()
})
</script>

<template>
  <div class="bl-tab-body">
    <section class="card bl-bar">
      <div class="bl-bar-main">
        <span :class="['badge', 'badge-dot', enabled ? 'badge-info' : '']" v-text="enabled ? t('beaconlabs.whitelist.Enforced') : t('beaconlabs.whitelist.NotEnforced')" />
        <span class="bl-bar-text" v-text="enabled ? t('beaconlabs.whitelist.EnforcedHint') : t('beaconlabs.whitelist.NotEnforcedHint')" />
      </div>
      <btn v-if="bl.canManage.value" :disabled="!bl.canAct.value" @click="toggle()">{{ enabled ? t('beaconlabs.TurnOff') : t('beaconlabs.TurnOn') }}</btn>
    </section>

    <div class="list-toolbar">
      <label class="search-input" role="search">
        <icon name="search" />
        <span class="sr-only" v-text="t('beaconlabs.whitelist.Search')" />
        <input v-model="search" type="search" :placeholder="t('beaconlabs.whitelist.Search')" @keydown.escape="search = ''" />
      </label>
      <form v-if="bl.canManage.value" class="bl-inline-form" @submit.prevent="add()">
        <label class="search-input bl-add-input">
          <icon name="user-add" />
          <span class="sr-only" v-text="t('beaconlabs.whitelist.AddPlaceholder')" />
          <input v-model="newPlayer" :placeholder="t('beaconlabs.whitelist.AddPlaceholder')" autocomplete="off" spellcheck="false" :disabled="!bl.canAct.value" :aria-invalid="newPlayerError" />
        </label>
        <btn color="primary" :disabled="!bl.canAct.value || !newPlayer.trim()" @click="add()">{{ t('beaconlabs.whitelist.Add') }}</btn>
      </form>
    </div>
    <p v-if="newPlayerError" class="bl-field-error" v-text="t('beaconlabs.invalid.player')" />

    <div class="card table-card">
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="load()" />
      <bl-state v-else-if="!loading && items.length === 0" :empty="search ? t('beaconlabs.NoMatches') : t('beaconlabs.whitelist.None')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="loading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.Player')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.whitelist.AddedBy')" />
            <th scope="col" v-text="t('beaconlabs.whitelist.Added')" />
            <th v-if="bl.canManage.value" scope="col" class="actions-col"><span class="sr-only" v-text="t('beaconlabs.Actions')" /></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="w in items" :key="w.id">
            <td class="name-cell">
              <router-link v-if="w.playerUuid" class="bl-cell-title truncate" :to="{ query: { tab: 'whitelist', player: w.playerUuid } }" v-text="w.playerName" />
              <span v-else class="bl-cell-title truncate" v-text="w.playerName" />
            </td>
            <td class="hide-sm truncate" v-text="w.addedBy || '-'" />
            <td :title="w.addedAt ? formatDateTime(w.addedAt, locale) : ''" v-text="w.addedAt ? formatRelativeTime(w.addedAt, locale) : '-'" />
            <td v-if="bl.canManage.value" class="actions-col">
              <button type="button" class="bl-icon-btn" :disabled="!bl.canAct.value" :aria-label="t('beaconlabs.actions.whitelistRemove') + ': ' + w.playerName" :data-tooltip="t('beaconlabs.actions.whitelistRemove')" @click="remove(w)"><icon name="remove" /></button>
            </td>
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="offset" :total="total" :limit="LIMIT" />
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" @done="onDone" />
  </div>
</template>
