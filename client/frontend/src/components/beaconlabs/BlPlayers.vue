<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import BlHead from './BlHead.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { formatHours, isValidIPv4 } from '@/utils/beaconlabs'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const SORTS = ['lastSeen', 'playtime', 'name', 'firstJoin']
const LIMIT = 50

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const bl = useBeaconLabs()

const search = ref(route.query.q || '')
const sort = ref('lastSeen')
const offset = ref(0)
const items = ref([])
const total = ref(0)
const loading = ref(true)
const error = ref(null)
const byIp = computed(() => bl.canIps.value && isValidIPv4(search.value.trim()))

let timer = null
let seq = 0
async function load() {
  const mine = ++seq
  loading.value = true
  error.value = null
  try {
    if (byIp.value) {
      const list = (await bl.fetch('/ips/' + encodeURIComponent(search.value.trim()) + '/players')) || []
      if (mine !== seq) return
      items.value = list
      total.value = list.length
    } else {
      const res = await bl.fetch('/players', { search: search.value.trim(), sort: sort.value, limit: LIMIT, offset: offset.value })
      if (mine !== seq) return
      items.value = res.items || []
      total.value = res.total || 0
    }
  } catch (e) {
    if (mine === seq) error.value = e
  } finally {
    if (mine === seq) loading.value = false
  }
}

watch(search, () => {
  clearTimeout(timer)
  timer = setTimeout(() => {
    offset.value = 0
    router.replace({ query: { ...route.query, q: search.value || undefined } })
    load()
  }, 250)
})
watch([sort, offset], load)

function open(p) {
  router.push({ query: { ...route.query, player: p.uuid } })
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
        <span class="sr-only" v-text="t('beaconlabs.players.Search')" />
        <input v-model="search" type="search" :placeholder="bl.canIps.value ? t('beaconlabs.players.SearchWithIp') : t('beaconlabs.players.Search')" @keydown.escape="search = ''" />
      </label>
      <div v-if="!byIp" class="segmented" role="radiogroup" :aria-label="t('beaconlabs.SortBy')">
        <button v-for="s in SORTS" :key="s" type="button" role="radio" :aria-checked="sort === s" :class="['segment', sort === s ? 'active' : '']" @click="sort = s; offset = 0" v-text="t('beaconlabs.players.sort.' + s)" />
      </div>
    </div>

    <p v-if="byIp" class="bl-filter-note" v-text="t('beaconlabs.players.ByIp', { ip: search.trim() })" />

    <div class="card table-card">
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="load()" />
      <bl-state v-else-if="!loading && items.length === 0" :empty="search ? t('beaconlabs.NoMatches') : t('beaconlabs.players.None')" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="loading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.Player')" />
            <th scope="col" class="num" v-text="t('beaconlabs.players.Playtime')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.players.FirstJoin')" />
            <th scope="col" v-text="t('beaconlabs.players.LastSeen')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.players.LastProxy')" />
          </tr>
        </thead>
        <tbody v-if="loading && items.length === 0">
          <tr v-for="i in 6" :key="i">
            <td><div class="bl-player-cell"><span class="skeleton bl-head-skeleton" /><span class="skeleton" style="width: 40%" /></div></td>
            <td class="num"><span class="skeleton" style="width: 3rem; margin-left: auto" /></td>
            <td class="hide-md"><span class="skeleton" style="width: 6rem" /></td>
            <td><span class="skeleton" style="width: 5rem" /></td>
            <td class="hide-sm"><span class="skeleton" style="width: 4rem" /></td>
          </tr>
        </tbody>
        <tbody v-else>
          <tr v-for="p in items" :key="p.uuid" class="bl-click-row">
            <td class="name-cell">
              <div class="bl-player-cell">
                <bl-head :uuid="p.uuid" :name="p.name" :size="28" />
                <div class="bl-player-cell-text">
                  <button type="button" class="bl-row-link stretched-link" @click="open(p)">
                    <span class="bl-cell-title truncate" v-text="p.name || p.uuid" />
                  </button>
                  <span class="bl-cell-sub truncate" v-text="p.uuid" />
                </div>
              </div>
            </td>
            <td class="num value" v-text="formatHours(p.totalPlaytimeMs)" />
            <td class="hide-md" v-text="p.firstJoin ? formatDateTime(p.firstJoin, locale) : '-'" />
            <td :title="p.lastSeen ? formatDateTime(p.lastSeen, locale) : ''" v-text="p.lastSeen ? formatRelativeTime(p.lastSeen, locale) : '-'" />
            <td class="hide-sm truncate" v-text="p.lastProxy || '-'" />
          </tr>
        </tbody>
      </table>
      <bl-pager v-if="!byIp" v-model:offset="offset" :total="total" :limit="LIMIT" />
    </div>
  </div>
</template>
