<script setup>
import { ref, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')

const oldPass = ref('')
const newPass = ref('')
const confirmPass = ref('')

function isValidPassword(p) {
  return p.length >= 8
}

function canSubmit() {
  return isValidPassword(oldPass.value) && isValidPassword(newPass.value) && newPass.value === confirmPass.value
}

async function submit() {
  if (!canSubmit()) return
  await api.self.changePassword(oldPass.value, newPass.value)
  toast.success(t('users.PasswordChanged'))
}
</script>

<template>
  <section class="card self-section changepassword">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.ChangePassword')" />
      <p class="self-section-description" v-text="t('users.PasswordDescription')" />
    </header>
    <form class="self-form" @submit.prevent="submit()">
      <text-field v-model="oldPass" icon="lock" type="password" name="current-password" :label="t('users.CurrentPassword')" />
      <text-field v-model="newPass" icon="lock" type="password" name="new-password" :label="t('users.NewPassword')" :hint="t('users.PasswordRule')" />
      <text-field v-model="confirmPass" icon="lock" type="password" name="confirm-password" :label="t('users.ConfirmPassword')" :error="confirmPass && newPass !== confirmPass ? t('users.PasswordMismatch') : undefined" />
      <footer class="self-section-actions">
        <btn :disabled="!canSubmit()" color="primary" @click="submit()"><icon name="save" />{{ t('users.ChangePassword') }}</btn>
      </footer>
    </form>
  </section>
</template>
