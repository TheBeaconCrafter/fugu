<script setup>
import { ref, computed, watch, inject, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Sparkline from './Sparkline.vue'
import { formatBytes, formatPercent } from '@/utils/format'
import { pushSample } from '@/utils/sparkline'

// Live CPU / memory readings with sparklines, shown as the bottom row of the
// server header.
const props = defineProps({
  server: { type: Object, required: true },
  status: { type: String, default: () => null }
})

const SAMPLES = 40
const { t, locale } = useI18n()
const api = inject('api')

const cpu = ref([])
const memory = ref([])
const current = ref(null)

const memoryMax = computed(() => Math.max(...memory.value, 256 * 1024 * 1024))
const jvm = computed(() => current.value && current.value.jvm)

function add(d) {
  if (!d || !Number.isFinite(d.cpu) || props.status === 'offline' || props.status === 'installing') return
  current.value = d
  cpu.value = pushSample(cpu.value, d.cpu, SAMPLES)
  memory.value = pushSample(memory.value, d.memory, SAMPLES)
}

// polled in the background: failures (e.g. the server just stopped) must not
// raise error toasts
async function poll() {
  const res = await api.get(`/api/servers/${props.server.id}/stats`, undefined, undefined, { onError: () => ({ data: null }) })
  if (res && res.data) add(res.data)
}

// first sample right away instead of waiting for the next socket push
watch(() => props.status, (s, old) => {
  if (s === 'offline' || s === 'installing') {
    current.value = null
    cpu.value = []
    memory.value = []
  }
  if (s === 'online' && old !== 'online' && cpu.value.length === 0) poll()
}, { immediate: true })

let unbind = null
let task = null
onMounted(() => {
  unbind = props.server.on('stat', add)
  task = props.server.startTask(() => {
    if (props.server.needsPolling() && props.status === 'online') poll()
  }, 5000)
})

onUnmounted(() => {
  if (unbind) unbind()
  if (task) props.server.stopTask(task)
})
</script>

<template>
  <div v-if="current && status !== 'offline' && status !== 'installing'" class="stat-strip">
    <div class="stat stat-cpu">
      <div class="stat-text">
        <span class="stat-label" v-text="t('servers.CPU')" />
        <span class="stat-value" v-text="formatPercent(current.cpu, locale)" />
      </div>
      <sparkline v-if="cpu.length > 1" :values="cpu" :suggested-max="100" :label="t('servers.CPU')" />
    </div>
    <div class="stat stat-memory">
      <div class="stat-text">
        <span class="stat-label" v-text="t('servers.Memory')" />
        <span class="stat-value" v-text="formatBytes(current.memory, locale, 1)" />
      </div>
      <sparkline v-if="memory.length > 1" :values="memory" :suggested-max="memoryMax" :label="t('servers.Memory')" />
    </div>
    <div v-if="jvm" class="stat stat-jvm">
      <div class="stat-text">
        <span class="stat-label" v-text="t('servers.JvmHeapUsed')" />
        <span class="stat-value">{{ formatBytes(jvm.heapUsed, locale, 1) }} <span class="stat-sub" v-text="t('servers.OfTotal', { total: formatBytes(jvm.heapTotal, locale, 1) })" /></span>
      </div>
      <div class="meter" role="meter" :aria-label="t('servers.JvmHeapUsed')" :aria-valuenow="Math.round(jvm.heapTotal ? jvm.heapUsed / jvm.heapTotal * 100 : 0)" aria-valuemin="0" aria-valuemax="100" :style="{ '--value': (jvm.heapTotal ? jvm.heapUsed / jvm.heapTotal * 100 : 0) + '%' }"><div class="meter-fill" /></div>
    </div>
  </div>
</template>
