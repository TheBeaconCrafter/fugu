<script setup>
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import Toggle from '@/components/ui/Toggle.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { highlightParts, levelTone, mergeLogEntries } from '@/utils/beaconlabs'

// The plugin's log records: a live tail of the proxy console (polled with
// the epoch the backend returns) or the end of logs/latest.log.
const POLL_MS = 3000
const LEVELS = ['', 'INFO', 'WARN', 'ERROR']
const { t } = useI18n()
const bl = useBeaconLabs()

const source = ref('console')
const level = ref('')
const search = ref('')
const follow = ref(true)
const entries = ref([])
const epoch = ref(0)
const truncated = ref(false)
const error = ref(null)
const loading = ref(false)
const view = ref(null)
const stuckToBottom = ref(true)

const canFollow = computed(() => source.value === 'console')
const following = computed(() => canFollow.value && follow.value)

let timer = null
let seq = 0

function params(extra = {}) {
  return { source: source.value, level: level.value, search: search.value.trim(), limit: 500, ...extra }
}

async function reload() {
  const mine = ++seq
  stopPolling()
  loading.value = true
  error.value = null
  try {
    const res = await bl.fetch('/logs', params(), { proxy: true })
    if (mine !== seq) return
    entries.value = res.entries || []
    epoch.value = res.epoch || 0
    truncated.value = !!res.truncated
    stuckToBottom.value = true
    scrollDown()
  } catch (e) {
    if (mine === seq) error.value = e
  } finally {
    if (mine === seq) loading.value = false
    schedule()
  }
}

async function poll() {
  const mine = seq
  try {
    const res = await bl.fetch('/logs', params({ since: epoch.value }), { proxy: true })
    if (mine !== seq) return
    if (res.entries && res.entries.length) {
      entries.value = mergeLogEntries(entries.value, res.entries)
      if (stuckToBottom.value) scrollDown()
    }
    epoch.value = res.epoch || epoch.value
    error.value = null
  } catch (e) {
    if (mine === seq) error.value = e
  } finally {
    if (mine === seq) schedule()
  }
}

function schedule() {
  stopPolling()
  if (following.value && !error.value) timer = setTimeout(poll, POLL_MS)
}

function stopPolling() {
  clearTimeout(timer)
  timer = null
}

function scrollDown() {
  nextTick(() => {
    if (view.value) view.value.scrollTop = view.value.scrollHeight
  })
}

function onScroll() {
  const el = view.value
  if (!el) return
  stuckToBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

let searchTimer = null
watch(search, () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(reload, 300)
})
watch([source, level], reload)
watch(following, on => (on ? poll() : stopPolling()))

function clearView() {
  entries.value = []
}

function parts(message) {
  return highlightParts(message, search.value.trim())
}

onMounted(reload)
onUnmounted(() => {
  stopPolling()
  clearTimeout(searchTimer)
  seq++
})
</script>

<template>
  <div class="bl-tab-body">
    <div class="list-toolbar bl-log-toolbar">
      <div class="segmented" role="radiogroup" :aria-label="t('beaconlabs.logs.Source')">
        <button type="button" role="radio" :aria-checked="source === 'console'" :class="['segment', source === 'console' ? 'active' : '']" @click="source = 'console'" v-text="t('beaconlabs.logs.Console')" />
        <button type="button" role="radio" :aria-checked="source === 'file'" :class="['segment', source === 'file' ? 'active' : '']" @click="source = 'file'" v-text="t('beaconlabs.logs.File')" />
      </div>
      <label class="select-input">
        <icon name="filter" />
        <span class="sr-only" v-text="t('beaconlabs.logs.Level')" />
        <select v-model="level">
          <option v-for="l in LEVELS" :key="l" :value="l" v-text="t('beaconlabs.logs.levels.' + (l || 'all'))" />
        </select>
      </label>
      <label class="search-input" role="search">
        <icon name="search" />
        <span class="sr-only" v-text="t('beaconlabs.logs.Search')" />
        <input v-model="search" type="search" :placeholder="t('beaconlabs.logs.Search')" @keydown.escape="search = ''" />
      </label>
      <toggle v-if="canFollow" v-model="follow" class="bl-toolbar-toggle" :label="t('beaconlabs.logs.Follow')" />
    </div>

    <section class="card bl-log-card">
      <div class="bl-log-head">
        <span class="bl-log-status">
          <span :class="['status-dot', following && !error ? 'is-online' : '']" />
          <template v-if="following && !error">{{ t('beaconlabs.logs.Live') }}</template>
          <template v-else-if="canFollow">{{ t('beaconlabs.logs.Paused') }}</template>
          <template v-else>{{ t('beaconlabs.logs.FileSnapshot') }}</template>
          · {{ t('beaconlabs.logs.Records', { n: entries.length.toLocaleString() }) }}<template v-if="truncated"> · {{ t('beaconlabs.logs.Truncated') }}</template>
        </span>
        <button v-if="!stuckToBottom" type="button" class="bl-link-btn" @click="stuckToBottom = true; scrollDown()"><icon name="scroll-bottom" />{{ t('beaconlabs.logs.JumpToEnd') }}</button>
        <button type="button" class="bl-icon-btn" :aria-label="t('beaconlabs.Refresh')" :data-tooltip="t('beaconlabs.Refresh')" @click="reload()"><icon name="reload" :spin="loading" /></button>
        <button type="button" class="bl-icon-btn" :aria-label="t('beaconlabs.logs.Clear')" :data-tooltip="t('beaconlabs.logs.Clear')" @click="clearView()"><icon name="clear-console" /></button>
      </div>
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="reload()" />
      <div ref="view" class="bl-log" role="log" :aria-busy="loading" aria-live="off" @scroll="onScroll">
        <p v-if="!loading && entries.length === 0" class="bl-log-empty" v-text="search || level ? t('beaconlabs.NoMatches') : t('beaconlabs.logs.None')" />
        <div v-for="(e, i) in entries" :key="i" :class="['bl-log-line', levelTone(e.level) ? 'is-' + levelTone(e.level) : '']">
          <span class="bl-log-time" v-text="e.time" />
          <span class="bl-log-level" v-text="e.level" />
          <span class="bl-log-msg"><template v-for="(p, j) in parts(e.message)" :key="j"><mark v-if="p.hit">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template></span>
        </div>
      </div>
    </section>
  </div>
</template>
