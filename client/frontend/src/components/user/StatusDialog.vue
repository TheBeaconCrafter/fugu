<script setup>
import { ref, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'

// Suspends or locks one account, with an optional reason that is shown to
// admins (never to the person). Both end every session at once.
const props = defineProps({
  user: { type: Object, required: true },
  status: { type: String, default: 'suspended' }
})
const emit = defineEmits(['close', 'done'])
const api = inject('api')
const toast = inject('toast')
const { t } = useI18n()

const kind = ref(props.status === 'locked' ? 'locked' : 'suspended')
const reason = ref(props.user.statusReason || '')
const running = ref(false)

async function run() {
  running.value = true
  try {
    await api.user.setStatus(props.user.id, kind.value, reason.value.trim())
    toast.success(t(kind.value === 'locked' ? 'users.security.LockedToast' : 'users.security.SuspendedToast', { name: props.user.username }))
    emit('done')
  } finally {
    running.value = false
  }
}
</script>

<template>
  <overlay :model-value="true" :title="t('users.security.StatusTitle', { name: user.username })" closable class="status-dialog" @close="emit('close')">
    <div class="dialog-body">
      <div class="segmented" role="radiogroup" :aria-label="t('users.filter.Status')">
        <button v-for="k in ['suspended', 'locked']" :key="k" type="button" role="radio" :aria-checked="kind === k" :class="['segment', kind === k ? 'active' : '']" @click="kind = k" v-text="t('users.security.kind.' + k)" />
      </div>
      <p class="dialog-text" v-text="t('users.security.kindHint.' + kind)" />
      <label class="field">
        <span class="field-label" v-text="t('users.security.Reason')" />
        <textarea v-model="reason" class="field-input" rows="3" maxlength="500" :placeholder="t('users.security.ReasonPlaceholder')" />
        <span class="field-hint" v-text="t('users.security.ReasonHint')" />
      </label>
      <div class="form-actions dialog-actions">
        <btn @click="emit('close')">{{ t('common.Cancel') }}</btn>
        <btn color="error" :disabled="running" @click="run()"><icon :name="running ? 'loading' : 'user-suspend'" :spin="running" />{{ t('users.security.kindAction.' + kind) }}</btn>
      </div>
    </div>
  </overlay>
</template>
