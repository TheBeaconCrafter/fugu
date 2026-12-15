<script setup>
// Fugu: one panel setting from the settings schema, rendered by its type.
// Secrets use SecretField; the parent owns the draft value and the error.
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Dropdown from '@/components/ui/Dropdown.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import SecretField from './SecretField.vue'
import TagsField from './TagsField.vue'
import { humanizeKey, joinSentences, rangeText } from '@/utils/settingsForm.js'

const props = defineProps({
  setting: { type: Object, required: true },
  modelValue: { type: [String, Number, Boolean, Array], default: () => undefined },
  error: { type: String, default: () => undefined },
  // secret edit state, see utils/settingsForm.js secretPayload
  secretEdit: { type: Object, default: () => null },
  // options for a stringArray (e.g. known server types)
  suggestions: { type: Array, default: () => [] },
  // replaces the option list of a string setting: [{ value, label }]
  choices: { type: Array, default: () => undefined }
})

const emit = defineEmits(['update:modelValue', 'update:secretEdit'])

const { t, te } = useI18n()

const label = computed(() => {
  const k = 'settings.fields.' + props.setting.id
  return te(k) ? t(k) : humanizeKey(props.setting.key)
})

const hint = computed(() => {
  const k = 'settings.hints.' + props.setting.id
  const base = te(k) ? t(k) : props.setting.description
  if (props.setting.type !== 'int') return base
  return joinSentences(base, rangeText(props.setting, t))
})

const options = computed(() => {
  if (props.choices) return props.choices
  return (props.setting.options || []).map(value => {
    const k = `settings.options.${props.setting.id}.${value}`
    return { value, label: te(k) ? t(k) : humanizeKey(value) }
  })
})

const errorText = computed(() => {
  if (!props.error) return undefined
  const k = 'settings.errors.' + props.error
  if (te(k)) return t(k, { min: props.setting.min, max: props.setting.max })
  return props.error
})

function onInt(v) {
  emit('update:modelValue', v === '' ? '' : Number(v))
}
</script>

<template>
  <secret-field
    v-if="setting.secret"
    :label="label"
    :hint="hint"
    :has-value="setting.hasValue"
    :model-value="secretEdit"
    @update:model-value="emit('update:secretEdit', $event)"
  />
  <toggle
    v-else-if="setting.type === 'bool'"
    :model-value="modelValue === true"
    :label="label"
    :hint="hint"
    @update:model-value="emit('update:modelValue', $event)"
  />
  <dropdown
    v-else-if="setting.type === 'string' && options.length > 0"
    :model-value="modelValue"
    :options="options"
    :label="label"
    :hint="hint"
    :error="errorText"
    @update:model-value="emit('update:modelValue', $event)"
  />
  <tags-field
    v-else-if="setting.type === 'stringArray'"
    :model-value="modelValue || []"
    :label="label"
    :hint="hint"
    :error="errorText"
    :suggestions="suggestions"
    @update:model-value="emit('update:modelValue', $event)"
  />
  <text-field
    v-else-if="setting.type === 'int'"
    class="setting-int"
    type="number"
    :model-value="modelValue"
    :label="label"
    :hint="hint"
    :error="errorText"
    @update:model-value="onInt"
  />
  <text-field
    v-else
    :model-value="modelValue"
    :label="label"
    :hint="hint"
    :error="errorText"
    @update:model-value="emit('update:modelValue', $event)"
  />
</template>
