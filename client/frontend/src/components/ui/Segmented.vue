<script setup>
import { ref } from 'vue'

// A labelled segmented control (radio group) with arrow key navigation.
// options: [{ value, label }]
const props = defineProps({
  id: { type: String, default: () => 'seg-' + (Math.random() + 1).toString(36).substring(2) },
  label: { type: String, default: () => undefined },
  hint: { type: String, default: () => undefined },
  options: { type: Array, required: true },
  // eslint-disable-next-line vue/require-prop-types
  modelValue: { default: () => undefined }
})

const emit = defineEmits(['update:modelValue'])
const buttons = ref([])

function select(value) {
  if (value !== props.modelValue) emit('update:modelValue', value)
}

function move(i, dir) {
  const n = props.options.length
  const next = (i + dir + n) % n
  select(props.options[next].value)
  if (buttons.value[next]) buttons.value[next].focus()
}
</script>

<template>
  <div class="segmented-field">
    <div v-if="label" :id="id + '-label'" class="segmented-field-label" v-text="label" />
    <div class="segmented" role="radiogroup" :aria-labelledby="label ? id + '-label' : undefined" :aria-describedby="hint ? id + '-hint' : undefined">
      <button
        v-for="(o, i) in options"
        :key="String(o.value)"
        ref="buttons"
        type="button"
        role="radio"
        :aria-checked="modelValue === o.value"
        :tabindex="modelValue === o.value || (i === 0 && !options.some(x => x.value === modelValue)) ? 0 : -1"
        :class="['segment', modelValue === o.value ? 'active' : '']"
        @click="select(o.value)"
        @keydown.right.prevent="move(i, 1)"
        @keydown.down.prevent="move(i, 1)"
        @keydown.left.prevent="move(i, -1)"
        @keydown.up.prevent="move(i, -1)"
        v-text="o.label"
      />
    </div>
    <p v-if="hint" :id="id + '-hint'" class="segmented-field-hint" v-text="hint" />
  </div>
</template>
