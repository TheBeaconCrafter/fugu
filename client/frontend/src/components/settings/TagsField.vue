<script setup>
// Fugu: a list of short strings as removable chips plus an input. Enter or
// a comma adds the typed value; known values are offered as suggestions.
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import { addTag } from '@/utils/tags.js'

const props = defineProps({
  id: { type: String, default: () => 'tags-' + (Math.random() + 1).toString(36).substring(2) },
  label: { type: String, default: () => undefined },
  hint: { type: String, default: () => undefined },
  error: { type: String, default: () => undefined },
  placeholder: { type: String, default: () => undefined },
  suggestions: { type: Array, default: () => [] },
  modelValue: { type: Array, default: () => [] }
})

const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()
const text = ref('')
const input = ref(null)

const open = computed(() => props.suggestions.filter(s => !props.modelValue.includes(s)))

function commit() {
  const next = addTag(props.modelValue, text.value)
  text.value = ''
  if (next !== props.modelValue) emit('update:modelValue', next)
}

function onKey(e) {
  if (e.key === 'Enter' || e.key === ',') {
    e.preventDefault()
    commit()
  } else if (e.key === 'Backspace' && text.value === '' && props.modelValue.length > 0) {
    emit('update:modelValue', props.modelValue.slice(0, -1))
  }
}

function remove(i) {
  const next = [...props.modelValue]
  next.splice(i, 1)
  emit('update:modelValue', next)
}
</script>

<template>
  <div class="tags-field">
    <label v-if="label" class="tags-field-label" :for="id" v-text="label" />
    <div :class="['tags-field-box', error ? 'error' : '']" @click="input.focus()">
      <span v-for="(tag, i) in modelValue" :key="tag + i" class="tags-field-chip">
        <span class="truncate" v-text="tag" />
        <button type="button" class="tags-field-remove" :aria-label="t('settings.RemoveEntry', { name: tag })" @click.stop="remove(i)"><icon name="close" /></button>
      </span>
      <input
        :id="id"
        ref="input"
        v-model="text"
        :list="id + '-list'"
        :placeholder="modelValue.length === 0 ? placeholder : ''"
        @keydown="onKey"
        @blur="commit()"
        @change="commit()"
      />
      <datalist :id="id + '-list'">
        <option v-for="s in open" :key="s" :value="s" />
      </datalist>
    </div>
    <span v-if="error" class="error" v-text="error" />
    <span v-else-if="hint" class="hint" v-text="hint" />
  </div>
</template>
