<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { formatSize } from '@/utils/backups'
import { formatDateTime } from '@/utils/format'

// Confirms restoring a backup job: all files are replaced. Optionally stops
// the server first (needs server.stop + server.start).
const props = defineProps({
  modelValue: { type: Boolean, required: true },
  job: { type: Object, default: () => null },
  canStop: { type: Boolean, default: () => false },
  busy: { type: Boolean, default: () => false }
})
const emit = defineEmits(['update:modelValue', 'confirm'])

const { t, locale } = useI18n()
const stopServer = ref(false)

watch(() => props.modelValue, open => { if (open) stopServer.value = props.canStop })
</script>

<template>
  <overlay :model-value="modelValue" closable :title="t('backups.RestoreTitle')" class="backup-restore-dialog" @update:modelValue="emit('update:modelValue', $event)">
    <p class="dialog-lead" v-text="t('backups.RestoreBody')" />
    <dl v-if="job" class="node-facts restore-facts">
      <div class="kv"><dt v-text="t('backups.Started')" /><dd v-text="formatDateTime(job.startedAt, locale)" /></div>
      <div class="kv"><dt v-text="t('backups.Target')" /><dd v-text="job.targetName || t('backups.NodeOnly')" /></div>
      <div v-if="job.size" class="kv"><dt v-text="t('backups.Size')" /><dd v-text="formatSize(job.size)" /></div>
    </dl>
    <label v-if="canStop" class="switch-wrapper">
      <input v-model="stopServer" type="checkbox" />
      <span class="switch" />
      <div class="label" v-text="t('backups.StopForRestore')" />
      <div class="hint" v-text="t('backups.StopForRestoreHint')" />
    </label>
    <div class="form-actions">
      <btn variant="text" @click="emit('update:modelValue', false)" v-text="t('common.Cancel')" />
      <span class="spacer" />
      <btn color="error" :disabled="busy" @click="emit('confirm', { stopServer })"><icon name="restore" />{{ t('backups.RestoreConfirm') }}</btn>
    </div>
  </overlay>
</template>
