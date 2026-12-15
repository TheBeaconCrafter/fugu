<script setup>
// Fugu: floating bar shown while a page has unsaved changes.
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'

defineProps({
  count: { type: Number, default: () => 0 },
  saving: { type: Boolean, default: () => false },
  invalid: { type: Boolean, default: () => false }
})

defineEmits(['save', 'discard'])

const { t } = useI18n()
</script>

<template>
  <transition name="unsaved-bar">
    <div v-if="count > 0" class="unsaved-bar" role="region" :aria-label="t('settings.unsaved.Region')">
      <div class="unsaved-bar-text">
        <span class="unsaved-bar-title" v-text="t('settings.unsaved.Title', { n: count }, count)" />
        <span v-if="invalid" class="unsaved-bar-error" v-text="t('settings.unsaved.FixErrors')" />
      </div>
      <div class="unsaved-bar-actions">
        <btn :disabled="saving" @click="$emit('discard')" v-text="t('settings.unsaved.Discard')" />
        <btn color="primary" :disabled="saving" @click="$emit('save')" v-text="saving ? t('settings.unsaved.Saving') : t('settings.unsaved.Save')" />
      </div>
    </div>
  </transition>
</template>
