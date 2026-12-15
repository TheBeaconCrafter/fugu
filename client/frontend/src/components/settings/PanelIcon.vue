<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import BrandMark from '@/components/ui/BrandMark.vue'
import { resizePanelIcon } from '@/utils/panelAppearance'

defineProps({ icon: { type: String, required: true } })
const emit = defineEmits(['change'])
const { t } = useI18n()
const picker = ref(null)
const error = ref(false)

async function choose(event) {
  const file = event.target.files[0]
  if (!file) return
  event.target.value = ''
  error.value = false
  try {
    emit('change', await resizePanelIcon(file))
  } catch {
    error.value = true
  }
}
</script>

<template>
  <div class="panel-icon-field">
    <brand-mark :wordmark="false" :icon="icon" />
    <div>
      <h3 class="settings-subsection-title" v-text="t('settings.PanelIcon')" />
      <span class="settings-subsection-description" v-text="t('settings.PanelIconHint')" />
    </div>
    <input ref="picker" hidden type="file" accept="image/png,image/jpeg,image/webp" @change="choose" />
    <btn @click="picker.click()">{{ t('settings.ChangeIcon') }}</btn>
    <btn v-if="icon" variant="text" @click="error = false; emit('change', '')">{{ t('settings.ResetIcon') }}</btn>
    <p v-if="error" role="alert" v-text="t('settings.InvalidIcon')" />
  </div>
</template>
