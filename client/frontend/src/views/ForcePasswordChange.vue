<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import TextField from '@/components/ui/TextField.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import defaultRoute from '@/router/defaultRoute'
import AuthLayout from './AuthLayout.vue'

// Shown after sign-in when an administrator requires a new password. The
// API refuses everything else (ErrPasswordChangeRequired) until it is changed.
const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const validate = inject('validate')
const events = inject('events')
const router = useRouter()

const current = ref('')
const password = ref('')
const confirmPassword = ref('')
const errorPassword = ref('')
const submitting = ref(false)
const canSelfEdit = computed(() => api.auth.hasScope('self.edit') || api.auth.hasScope('admin'))

const canSubmit = computed(() => !submitting.value && current.value.length > 0 && validate.password(password.value) && password.value === confirmPassword.value && password.value !== current.value)

function continueOn() {
  try {
    const target = JSON.parse(sessionStorage.getItem('returnTo'))
    sessionStorage.removeItem('returnTo')
    if (!target || !target.name || target.name === 'ForcePasswordChange') throw new Error('no target')
    router.push(target)
  } catch {
    router.push(defaultRoute(api))
  }
}

async function submit() {
  if (!canSubmit.value) return
  submitting.value = true
  try {
    await api.self.changePassword(current.value, password.value)
    api.auth._passwordChangeRequired = false
    toast.success(t('users.PasswordChanged'))
    continueOn()
  } finally {
    submitting.value = false
  }
}

async function logout() {
  await api.auth.logout()
  events.emit('logout')
  router.push({ name: 'Login' })
}

onMounted(() => {
  if (!api.auth.isLoggedIn()) router.push({ name: 'Login' })
})
</script>

<template>
  <auth-layout class="force-password" :title="t('users.forceChange.Title')" :subtitle="t('users.forceChange.Subtitle')">
    <form v-if="canSelfEdit" class="auth-form" @submit.prevent="submit()">
      <text-field v-model="current" autofocus type="password" name="current-password" :label="t('users.CurrentPassword')" icon="lock" />
      <text-field
        v-model="password"
        type="password"
        name="new-password"
        :label="t('users.NewPassword')"
        :hint="t('users.PasswordRule')"
        icon="lock"
        :error="errorPassword"
        @change="errorPassword = ''"
        @blur="errorPassword = !password || validate.password(password) ? '' : t('errors.ErrPasswordRequirements')"
      />
      <text-field
        v-model="confirmPassword"
        type="password"
        name="confirm-password"
        :label="t('users.ConfirmPassword')"
        icon="lock"
        :error="confirmPassword && confirmPassword !== password ? t('users.PasswordMismatch') : undefined"
      />
      <btn color="primary" class="auth-submit" :disabled="!canSubmit" @click="submit()">
        <icon v-if="submitting" name="loading" spin />{{ t('users.ChangePassword') }}
      </btn>
    </form>
    <p v-else class="auth-form auth-note" v-text="t('users.forceChange.NoSelfEdit')" />
    <template #footer>
      <span v-text="t('users.forceChange.NotYou')" />
      <a href="#" @click.prevent="logout()" v-text="t('users.Logout')" />
    </template>
  </auth-layout>
</template>
