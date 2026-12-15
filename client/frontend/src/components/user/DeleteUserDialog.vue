<script setup>
import { ref, computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TransferServers from '@/components/user/TransferServers.vue'
import { transferReady, transferTo } from '@/utils/userTransfer'

// Deletes one account. Shows the servers they can reach and offers to move
// that access to another user first (one transaction on the server).
const props = defineProps({
  user: { type: Object, required: true }
})
const emit = defineEmits(['close', 'done'])
const api = inject('api')
const toast = inject('toast')
const { t } = useI18n()

const choice = ref({ mode: 'transfer', target: null })
const running = ref(false)
const canRun = computed(() => !running.value && transferReady(choice.value))

async function run() {
  if (!canRun.value) return
  running.value = true
  try {
    const target = transferTo(choice.value)
    await api.user.delete(props.user.id, target)
    toast.success(target
      ? t('users.transfer.DeletedAndMoved', { name: props.user.username, target: choice.value.target.username })
      : t('users.DeleteSuccess'))
    emit('done')
  } finally {
    running.value = false
  }
}
</script>

<template>
  <overlay :model-value="true" :title="t('users.ConfirmDelete', { name: user.username })" closable class="delete-user-dialog" @close="emit('close')">
    <div class="dialog-body">
      <p class="dialog-text" v-text="t('users.security.DeleteBody')" />
      <transfer-servers v-model="choice" :users="[user]" />
      <div class="form-actions dialog-actions">
        <btn @click="emit('close')">{{ t('common.Cancel') }}</btn>
        <btn color="error" :disabled="!canRun" @click="run()">
          <icon :name="running ? 'loading' : 'remove'" :spin="running" />{{ choice.mode === 'transfer' && transferReady(choice) ? t('users.transfer.DeleteAndMove') : t('users.Delete') }}
        </btn>
      </div>
    </div>
  </overlay>
</template>
