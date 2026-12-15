<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import Sparkline from './Sparkline.vue'
import { formatBytes, formatPercent } from '@/utils/format'
import { pushSample } from '@/utils/sparkline'

// Compact live CPU / memory cards with sparklines shown above the tabs.
const props = defineProps({
  server: { type: Object, required: true },
  status: { type: String, default: () => null }
})

const SAMPLES = 40
const { t, locale } = useI18n()

const cpu = ref([])
const memory = ref([])
const current = ref(null)

const memoryMax = computed(() => Math.max(...memory.value, 256 * 1024 * 1024))
const jvm = computed(() => current.value && current.value.jvm)

function add(d) {
  if (!d || !Number.isFinite(d.cpu)) return
  current.value = d
  cpu.value = pushSample(cpu.value, d.cpu, SAMPLES)
  memory.value = pushSample(memory.value, d.memory, SAMPLES)
}

let unbind = null
let task = null
onMounted(() => {
  unbind = props.server.on('stat', add)
  task = props.server.startTask(async () => {
    if (props.server.needsPolling() && props.status !== 'offline') add(await props.server.getStats())
  }, 5000)
})

onUnmounted(() => {
  if (unbind) unbind()
  if (task) props.server.stopTask(task)
})
</script>

<template>
  <div class="stat-cards">
    <div class="card stat-card stat-cpu">
      <div class="stat-head">
        <span class="stat-label"><icon name="cpu" />{{ t('servers.CPU') }}</span>
        <span class="stat-value" v-text="current && status !== 'offline' ? formatPercent(current.cpu, locale) : '-'" />
      </div>
      <sparkline :values="cpu" :suggested-max="100" :label="t('servers.CPU')" />
    </div>
    <div class="card stat-card stat-memory">
      <div class="stat-head">
        <span class="stat-label"><icon name="memory" />{{ t('servers.Memory') }}</span>
        <span class="stat-value" v-text="current && status !== 'offline' ? formatBytes(current.memory, locale, 1) : '-'" />
      </div>
      <sparkline :values="memory" :suggested-max="memoryMax" :label="t('servers.Memory')" />
    </div>
    <div v-if="jvm" class="card stat-card stat-jvm">
      <div class="stat-head">
        <span class="stat-label"><icon name="memory" />{{ t('servers.JvmHeapUsed') }}</span>
        <span class="stat-value" v-text="formatBytes(jvm.heapUsed, locale, 1)" />
      </div>
      <div class="meter" role="meter" :aria-label="t('servers.JvmHeapUsed')" :aria-valuenow="Math.round(jvm.heapTotal ? jvm.heapUsed / jvm.heapTotal * 100 : 0)" aria-valuemin="0" aria-valuemax="100" :style="{ '--value': (jvm.heapTotal ? jvm.heapUsed / jvm.heapTotal * 100 : 0) + '%' }"><div class="meter-fill" /></div>
      <span class="stat-sub text-subtle" v-text="t('servers.OfTotal', { total: formatBytes(jvm.heapTotal, locale, 1) })" />
    </div>
  </div>
</template>
