<script setup>
// The selected blueprint's spec.inputs as a form: version pickers (software
// or plugin versions, per versionOf), selects, toggles, numbers with their
// range and text fields.
import { inject, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/ui/Toggle.vue'
import { catalogId, inputError, versionSource } from '@/utils/networkBlueprintInputs'

const props = defineProps({
  inputs: { type: Array, required: true },
  software: { type: String, default: '' },
  disabled: { type: Boolean, default: false }
})
const values = defineModel({ type: Object, required: true })
const { net, l } = inject('network')
const { t } = useI18n()

// versions per input name: [] while loading, null when the catalog has none
const versions = ref({})
// the version "latest" resolves to per input name, when the catalog says (Paper skips versions without stable builds)
const latest = ref({})
const versionLabel = (v) => (v == null ? '' : String(v.version || v.name || v.id || v))
watch(
  () => [props.inputs, props.software],
  () => {
    versions.value = {}
    latest.value = {}
    for (const input of props.inputs) {
      if (input.type !== 'version') continue
      const src = versionSource(input, props.software)
      if (!src) continue
      versions.value[input.name] = []
      const load =
        src.kind === 'software' ? net.getSoftwareVersions(src.type) : net.getPluginVersions(src.source, catalogId(src.source, src.id), props.software ? { platform: props.software } : {})
      load
        .then((res) => {
          const raw = res?.versions || res || []
          const list = raw.map(versionLabel).filter(Boolean)
          const marked = raw.find((v) => v && v.latest)
          if (marked) latest.value[input.name] = versionLabel(marked)
          versions.value[input.name] = [...new Set(list)].slice(0, 80)
        })
        .catch(() => (versions.value[input.name] = null))
    }
  },
  { immediate: true }
)
const label = (i) => i.label || i.name
const error = (i) => {
  const e = inputError(i, values.value[i.name])
  return e ? t('network.inputError.' + e, { min: i.min, max: i.max }) : ''
}
const set = (name, v) => (values.value = { ...values.value, [name]: v })
const options = (i) => {
  const list = versions.value[i.name] || []
  const current = values.value[i.name]
  return current && current !== 'latest' && !list.includes(current) ? [current, ...list] : list
}
</script>
<template>
  <div class="nw-inputs" data-shot="blueprint-inputs">
    <template v-for="i in inputs" :key="i.name">
      <div v-if="i.type === 'bool'" class="nw-field nw-input-bool">
        <Toggle :model-value="!!values[i.name]" :label="label(i)" :disabled="disabled" @update:model-value="set(i.name, $event)" />
        <small v-if="i.description" class="nw-meta">{{ i.description }}</small>
      </div>
      <label v-else class="nw-field">
        <span>{{ label(i) }}<template v-if="i.required && i.default == null"> *</template></span>
        <select
          v-if="i.type === 'select'"
          :value="values[i.name]"
          :disabled="disabled"
          @change="set(i.name, $event.target.value)"
        >
          <option v-for="o in i.options" :key="o" :value="o">{{ o }}</option>
        </select>
        <select
          v-else-if="i.type === 'version' && versions[i.name] !== undefined && versions[i.name] !== null"
          :value="values[i.name] || 'latest'"
          :disabled="disabled"
          @change="set(i.name, $event.target.value)"
        >
          <option value="latest">{{ versions[i.name].length ? t('network.latestVersion', { version: latest[i.name] || versions[i.name][0] }) : l('latest') }}</option>
          <option v-for="v in options(i)" :key="v" :value="v">{{ v }}</option>
        </select>
        <input
          v-else-if="i.type === 'number'"
          type="number"
          :min="i.min"
          :max="i.max"
          :value="values[i.name]"
          :disabled="disabled"
          :aria-invalid="!!error(i)"
          @input="set(i.name, $event.target.value === '' ? '' : Number($event.target.value))"
        />
        <input
          v-else
          :value="values[i.name]"
          :placeholder="i.type === 'version' ? 'latest' : ''"
          spellcheck="false"
          :disabled="disabled"
          :aria-invalid="!!error(i)"
          @input="set(i.name, $event.target.value)"
        />
        <small v-if="error(i)" class="nw-meta nw-invalid">{{ error(i) }}</small>
        <small v-else-if="i.description || (i.type === 'number' && (i.min != null || i.max != null))" class="nw-meta">{{
          i.description || t('network.inputRange', { min: i.min ?? '…', max: i.max ?? '…' })
        }}</small>
      </label>
    </template>
  </div>
</template>
<style scoped lang="scss">
.nw-inputs {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(200px, 100%), 1fr));
  gap: 14px 16px;
  align-items: start;
}
.nw-input-bool {
  justify-content: flex-end;
  min-height: 100%;
}
.nw-input-bool :deep(.switch-wrapper) {
  margin: 0;
  min-height: var(--control-height);
  align-items: center;
}
.nw-invalid {
  color: var(--error);
}
</style>
