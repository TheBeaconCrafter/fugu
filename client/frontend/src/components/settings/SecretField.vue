<script setup>
// Fugu: a write-only secret (password, API key). The stored value is never
// shown: the field says whether one is set and offers to change or remove
// it. modelValue is the edit state: null (keep), { mode: 'set', value } or
// { mode: 'clear' } (see utils/settingsForm.js secretPayload).
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import TextField from '@/components/ui/TextField.vue'

const props = defineProps({
  label: { type: String, required: true },
  hint: { type: String, default: () => undefined },
  hasValue: { type: Boolean, default: () => false },
  error: { type: String, default: () => undefined },
  modelValue: { type: Object, default: () => null }
})

const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()
const input = ref(null)

const mode = computed(() => (props.modelValue ? props.modelValue.mode : 'keep'))

async function startEdit() {
  emit('update:modelValue', { mode: 'set', value: '' })
  await nextTick()
  if (input.value) input.value.focus()
}

function cancel() {
  emit('update:modelValue', null)
}
</script>

<template>
  <div class="secret-field">
    <div v-if="mode === 'set'" class="secret-field-edit">
      <text-field
        ref="input"
        type="password"
        :label="label"
        :error="error"
        :model-value="modelValue.value"
        @update:model-value="emit('update:modelValue', { mode: 'set', value: $event })"
      />
      <btn variant="text" class="secret-field-cancel" @click="cancel()" v-text="t('common.Cancel')" />
    </div>
    <template v-else>
      <div class="secret-field-label" v-text="label" />
      <div class="secret-field-box">
        <span v-if="mode === 'clear'" class="secret-field-state text-muted" v-text="t('settings.secret.WillBeRemoved')" />
        <span v-else-if="hasValue" class="secret-field-state">
          <span class="secret-field-dots" aria-hidden="true">••••••••</span>
          <span class="badge badge-dot badge-success" v-text="t('settings.secret.Set')" />
        </span>
        <span v-else class="secret-field-state text-subtle" v-text="t('settings.secret.NotSet')" />
        <span class="secret-field-actions">
          <btn v-if="mode === 'clear'" variant="text" @click="cancel()" v-text="t('settings.secret.Undo')" />
          <template v-else>
            <btn variant="text" :aria-label="t('settings.secret.ChangeLabel', { name: label })" @click="startEdit()" v-text="hasValue ? t('settings.secret.Change') : t('settings.secret.SetValue')" />
            <btn v-if="hasValue" variant="text" class="secret-field-remove" :aria-label="t('settings.secret.RemoveLabel', { name: label })" @click="emit('update:modelValue', { mode: 'clear' })" v-text="t('settings.secret.Remove')" />
          </template>
        </span>
      </div>
    </template>
    <span v-if="error && mode !== 'set'" class="error" role="alert" v-text="error" />
    <span v-else-if="hint && mode !== 'set'" class="hint" v-text="hint" />
  </div>
</template>
