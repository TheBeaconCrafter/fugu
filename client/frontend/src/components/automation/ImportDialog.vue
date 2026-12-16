<script setup>
import { ref, computed, inject, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { checkImportText, importErrorText, summarizeImport } from '@/utils/automationTransfer'

// "Import automations": paste or pick a YAML export, check it (dry run), then import.
const props = defineProps({
  modelValue: { type: Boolean, required: true }
})
const emit = defineEmits(['update:modelValue', 'imported'])

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')

const text = ref('')
const fileName = ref('')
const checked = ref(null)
const error = ref('')
const busy = ref(false)
const fileInput = ref(null)

const summary = computed(() => (checked.value ? summarizeImport(checked.value) : null))

watch(() => props.modelValue, open => {
  if (!open) return
  text.value = ''
  fileName.value = ''
  checked.value = null
  error.value = ''
})

// any edit invalidates the last check
watch(text, () => {
  checked.value = null
  error.value = ''
})

async function pickFile(e) {
  const file = e.target.files && e.target.files[0]
  e.target.value = ''
  if (!file) return
  fileName.value = file.name
  text.value = await file.text()
}

async function send(dryRun) {
  const problem = checkImportText(text.value)
  if (problem) {
    error.value = t(problem)
    return
  }
  busy.value = true
  error.value = ''
  try {
    const res = await api.automation.importYaml(text.value, dryRun)
    if (dryRun) {
      checked.value = res
      return
    }
    const s = summarizeImport(res)
    toast.success(t('automations.Imported', { created: s.create, updated: s.update }))
    emit('imported', res)
    emit('update:modelValue', false)
  } catch (e) {
    error.value = importErrorText(e) || t('automations.ImportFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <overlay :model-value="modelValue" closable :title="t('automations.ImportTitle')" class="automation-import-dialog" @update:modelValue="emit('update:modelValue', $event)">
    <p class="dialog-lead" v-text="t('automations.ImportLead')" />
    <div class="import-source">
      <input ref="fileInput" type="file" accept=".yaml,.yml,application/yaml,text/yaml" class="sr-only" @change="pickFile" />
      <btn variant="text" @click="fileInput && fileInput.click()"><icon name="upload" />{{ t('automations.ImportChooseFile') }}</btn>
      <span v-if="fileName" class="text-subtle truncate" v-text="fileName" />
    </div>
    <label class="import-text">
      <span class="sr-only" v-text="t('automations.ImportPaste')" />
      <textarea v-model="text" class="field-input code" rows="10" spellcheck="false" :placeholder="t('automations.ImportPaste')" />
    </label>

    <div v-if="summary" class="import-summary" aria-live="polite">
      <p class="dialog-lead" v-text="summary.changes ? t('automations.ImportPlan', { created: summary.create, updated: summary.update, unchanged: summary.unchanged }) : t('automations.ImportNothing')" />
      <ul class="item-list">
        <li v-for="item in checked.items" :key="item.name" class="item-row">
          <span class="item-text">
            <span class="item-title truncate" v-text="item.name" />
            <span v-for="(n, i) in item.notes || []" :key="i" class="item-sub text-subtle" v-text="n" />
          </span>
          <span :class="['badge', item.action === 'create' ? 'badge-success' : item.action === 'update' ? 'badge-accent' : '']" v-text="t('automations.importAction.' + item.action)" />
        </li>
      </ul>
    </div>

    <p v-if="error" class="form-error" role="alert"><icon name="offline-alert" />{{ error }}</p>
    <div class="form-actions">
      <btn variant="text" @click="emit('update:modelValue', false)" v-text="t('common.Cancel')" />
      <span class="spacer" />
      <btn v-if="!summary" color="primary" :disabled="busy || !text.trim()" @click="send(true)">
        <icon :name="busy ? 'loading' : 'check'" :spin="busy" />{{ t('automations.ImportCheck') }}
      </btn>
      <btn v-else color="primary" :disabled="busy || !summary.changes" @click="send(false)">
        <icon :name="busy ? 'loading' : 'upload'" :spin="busy" />{{ t('automations.Import') }}
      </btn>
    </div>
  </overlay>
</template>
