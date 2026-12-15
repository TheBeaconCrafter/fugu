<script setup>
import { ref, computed, watch, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlHead from './BlHead.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { cachedName, resolveNames } from './names'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const LIMIT = 50
const { t, locale } = useI18n()
const events = inject('events')
const toast = inject('toast')
const bl = useBeaconLabs()

const offset = ref(0)
const items = ref([])
const total = ref(0)
const loading = ref(true)
const error = ref(null)
const enabled = computed(() => !!(bl.ctx.state && bl.ctx.state.plugin && bl.ctx.state.plugin.legalEnabled))

async function load() {
  loading.value = true
  error.value = null
  try {
    const res = await bl.fetch('/legal', { limit: LIMIT, offset: offset.value })
    items.value = res.items || []
    total.value = res.total || 0
    // the plugin only stores the UUID; names come from the other tables or Mojang
    resolveNames(bl.fetch, items.value.filter(r => !r.playerName).map(r => r.playerUuid))
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}
watch(offset, load)

function label(row) {
  return row.playerName || cachedName(row.playerUuid) || row.playerUuid
}

function confirmReset(row) {
  const all = !row
  events.emit('confirm', {
    title: all ? t('beaconlabs.legal.ResetAllTitle') : t('beaconlabs.legal.ResetOneTitle', { name: label(row) }),
    body: all ? t('beaconlabs.legal.ResetAllBody', { n: total.value }) : t('beaconlabs.legal.ResetOneBody')
  }, {
    text: all ? t('beaconlabs.legal.ResetAll') : t('beaconlabs.legal.Reset'),
    color: 'error',
    action: async () => {
      const res = await bl.api.beaconlabs.resetLegal(all ? { all: true } : { playerUuid: row.playerUuid })
      toast.success(t('beaconlabs.legal.Removed', { n: res.removed }))
      load()
      bl.loadMetrics().catch(() => {})
    }
  })
}

onMounted(load)
</script>

<template>
  <div class="bl-tab-body">
    <section class="card bl-bar">
      <div class="bl-bar-main">
        <span :class="['badge', 'badge-dot', enabled ? 'badge-info' : '']" v-text="enabled ? t('beaconlabs.legal.Required') : t('beaconlabs.legal.NotRequired')" />
        <span class="bl-bar-text" v-text="t('beaconlabs.legal.Summary', { n: total.toLocaleString() })" />
      </div>
      <btn v-if="bl.canManage.value" color="error" :disabled="!bl.canAct.value || total === 0" @click="confirmReset(null)">{{ t('beaconlabs.legal.ResetAll') }}</btn>
    </section>

    <div class="card table-card">
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="load()" />
      <bl-state v-else-if="!loading && items.length === 0" :empty="t('beaconlabs.legal.None')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="loading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.Player')" />
            <th scope="col" v-text="t('beaconlabs.legal.Accepted')" />
            <th v-if="bl.canManage.value" scope="col" class="actions-col"><span class="sr-only" v-text="t('beaconlabs.Actions')" /></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in items" :key="row.playerUuid">
            <td class="name-cell">
              <div class="bl-player-cell">
                <bl-head :uuid="row.playerUuid" :name="label(row)" :size="24" />
                <div class="bl-player-cell-text">
                  <router-link class="bl-cell-title truncate" :to="{ query: { tab: 'legal', player: row.playerUuid } }" v-text="label(row)" />
                  <span v-if="label(row) !== row.playerUuid" class="bl-cell-sub truncate" v-text="row.playerUuid" />
                </div>
              </div>
            </td>
            <td :title="formatDateTime(row.acceptedAt, locale)" v-text="formatRelativeTime(row.acceptedAt, locale)" />
            <td v-if="bl.canManage.value" class="actions-col">
              <button type="button" class="bl-link-btn" :disabled="!bl.canAct.value" @click="confirmReset(row)" v-text="t('beaconlabs.legal.Reset')" />
            </td>
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="offset" :total="total" :limit="LIMIT" />
    </div>
    <p class="bl-hint"><icon name="info" />{{ t('beaconlabs.legal.Hint') }}</p>
  </div>
</template>
