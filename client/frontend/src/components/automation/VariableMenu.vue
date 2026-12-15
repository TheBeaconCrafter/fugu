<script setup>
import { ref, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'

// Small "{x}" button next to a text field: lists the template variables
// (built-ins from the schema plus the automation's own) and emits the one
// picked, so the field can insert "{{name}}".
const props = defineProps({
  variables: { type: Array, default: () => [] }, // [{ name, description }]
  custom: { type: Array, default: () => [] } // names
})
const emit = defineEmits(['insert'])

const { t } = useI18n()
const open = ref(false)
const root = ref(null)

function onDocClick(e) {
  if (root.value && !root.value.contains(e.target)) close()
}

function toggle() {
  open.value = !open.value
  if (open.value) document.addEventListener('mousedown', onDocClick)
  else document.removeEventListener('mousedown', onDocClick)
}

function close() {
  open.value = false
  document.removeEventListener('mousedown', onDocClick)
}

function pick(name) {
  emit('insert', name)
  close()
}

onUnmounted(() => document.removeEventListener('mousedown', onDocClick))
void props
</script>

<template>
  <div ref="root" class="variable-menu" @keydown.escape.stop="close()">
    <button type="button" class="var-button" :aria-expanded="open" :aria-label="t('automations.InsertVariable')" :title="t('automations.InsertVariable')" @click="toggle()">{x}</button>
    <div v-if="open" class="var-popover" role="menu">
      <template v-if="custom.length">
        <div class="var-group" v-text="t('automations.YourVariables')" />
        <button v-for="name in custom" :key="'c' + name" type="button" role="menuitem" class="var-item" @click="pick(name)">
          <span class="var-name" v-text="'{{' + name + '}}'" />
        </button>
      </template>
      <div class="var-group" v-text="t('automations.BuiltInVariables')" />
      <button v-for="v in variables" :key="v.name" type="button" role="menuitem" class="var-item" :title="v.description" @click="pick(v.name)">
        <span class="var-name" v-text="'{{' + v.name + '}}'" />
        <span class="var-desc truncate" v-text="v.description" />
      </button>
      <p v-if="!variables.length && !custom.length" class="var-empty"><icon name="no-results" />{{ t('common.NoResults') }}</p>
    </div>
  </div>
</template>
