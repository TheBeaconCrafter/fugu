<script>
// presets change only with the panel version: load them once per page
let presets = null
</script>
<script setup>
// Lifetime of a temporary server: the panel's presets (GET
// /temporary/presets), "Only when empty" and "Custom". The value is
// { preset, minutes, emptyMinutes } (networkTemporary.js).
import { inject, onMounted, ref } from 'vue'
import { CUSTOM, EMPTY_ONLY } from '@/utils/networkTemporary'

const model = defineModel({ type: Object, required: true })
defineProps({ disabled: { type: Boolean, default: false } })
const { net, l, run } = inject('network')
const list = ref([])

onMounted(() =>
  run(async () => {
    presets ??= net.getTemporaryPresets().catch((e) => {
      presets = null
      throw e
    })
    list.value = (await presets) || []
    if (!model.value.preset && list.value.length) model.value = { ...model.value, preset: list.value[0].id }
  })
)
const set = (k, v) => (model.value = { ...model.value, [k]: v === '' ? '' : Number(v) })
</script>
<template>
  <div class="nw-lifetime">
    <label class="nw-field">
      <span>{{ l('teardownWhen') }}</span>
      <select :value="model.preset" :disabled="disabled" data-shot="lifetime" @change="model = { ...model, preset: $event.target.value }">
        <option v-if="!list.length" value="">{{ l('loading') }}</option>
        <option v-for="p in list" :key="p.id" :value="p.id">{{ p.label }}</option>
        <option :value="EMPTY_ONLY">{{ l('onlyWhenEmpty') }}</option>
        <option :value="CUSTOM">{{ l('customLifetime') }}</option>
      </select>
    </label>
    <label v-if="model.preset === CUSTOM" class="nw-field">
      <span>{{ l('lifetimeMinutesLabel') }}</span>
      <input type="number" min="0" max="525600" step="1" :value="model.minutes" :placeholder="l('noLifetime')" :disabled="disabled" @input="set('minutes', $event.target.value)" />
    </label>
    <label v-if="model.preset === CUSTOM || model.preset === EMPTY_ONLY" class="nw-field">
      <span>{{ l('emptyMinutesLabel') }}</span>
      <input type="number" min="0" max="525600" step="1" :value="model.emptyMinutes" :placeholder="model.preset === CUSTOM ? l('never') : '15'" :disabled="disabled" @input="set('emptyMinutes', $event.target.value)" />
    </label>
  </div>
</template>
<style scoped lang="scss">
.nw-lifetime {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
  align-items: end;
}
@media (max-width: 600px) {
  .nw-lifetime {
    grid-template-columns: 1fr 1fr;
  }
  .nw-lifetime > :first-child {
    grid-column: 1 / -1;
  }
}
</style>
