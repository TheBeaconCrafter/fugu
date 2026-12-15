<script setup>
import { ref, computed } from 'vue'
import { barGeometry } from '@/utils/beaconlabsInsights'

// Small single series column chart (one bar per day or hour). Hovering or
// focusing a column puts its label and value into the readout above the
// chart; without hover the readout shows `summary`. The columns are buttons
// with an aria-label, so the numbers are reachable without the chart.
const props = defineProps({
  values: { type: Array, required: true },
  // one label per value ("Tue 9 Dec", "14:00")
  labels: { type: Array, default: () => [] },
  // indexes of `labels` printed under the chart
  ticks: { type: Array, default: () => [] },
  // shorter labels for the axis, `labels` when empty
  tickLabels: { type: Array, default: () => [] },
  format: { type: Function, default: v => Number(v).toLocaleString() },
  title: { type: String, default: () => '' },
  summary: { type: String, default: () => '' },
  // highlight one column (e.g. today)
  current: { type: Number, default: () => -1 }
})

const hover = ref(-1)
const geometry = computed(() => barGeometry(props.values, 100, 100, 0))
const readout = computed(() => {
  if (hover.value < 0 || hover.value >= props.values.length) return { label: props.title, value: props.summary }
  return { label: props.labels[hover.value] || '', value: props.format(props.values[hover.value]) }
})
</script>

<template>
  <figure class="bl-chart" @mouseleave="hover = -1">
    <figcaption class="bl-chart-readout">
      <span class="bl-chart-label truncate" v-text="readout.label" />
      <span class="bl-chart-value" v-text="readout.value" />
    </figcaption>
    <div class="bl-chart-plot" :style="{ '--bars': values.length }">
      <button
        v-for="b in geometry.bars"
        :key="b.index"
        type="button"
        :class="['bl-chart-col', { 'is-hover': hover === b.index, 'is-current': current === b.index, 'is-zero': b.value === 0 }]"
        :aria-label="(labels[b.index] || '') + ': ' + format(b.value)"
        @mouseenter="hover = b.index"
        @focus="hover = b.index"
        @blur="hover = -1"
      >
        <span class="bl-chart-bar" :style="{ height: b.h + '%' }" />
      </button>
    </div>
    <div v-if="ticks.length" class="bl-chart-axis" aria-hidden="true">
      <span v-for="i in ticks" :key="i" class="bl-chart-tick" :style="{ left: ((i + 0.5) / values.length) * 100 + '%' }" v-text="tickLabels[i] || labels[i]" />
    </div>
  </figure>
</template>
