<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import TextField from '@/components/ui/TextField.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import AuthLayout from './AuthLayout.vue'

// Landing page of emailed password reset and invite links
// (<masterUrl>/auth/reset-password?token=...[&invite=1]). Checks the token,
// then lets the person choose a password. Every session ends on success.
const { t } = useI18n()
const api = inject('api')
const validate = inject('validate')
const toast = inject('toast')
const route = useRoute()
const router = useRouter()

const token = typeof route.query.token === 'string' ? route.query.token : ''
const state = ref('checking') // checking | ready | invalid | done
const purpose = ref(route.query.invite ? 'invite' : 'reset')
const email = ref('')
const password = ref('')
const confirmPassword = ref('')
const errorPassword = ref('')
const errorConfirm = ref('')
const submitting = ref(false)

const canSubmit = computed(() => !submitting.value && validate.password(password.value) && password.value === confirmPassword.value)

const title = computed(() => {
  if (state.value === 'invalid') return t('users.reset.InvalidTitle')
  if (state.value === 'done') return t('users.reset.DoneTitle')
  return purpose.value === 'invite' ? t('users.reset.InviteTitle') : t('users.reset.Title')
})

const subtitle = computed(() => {
  if (state.value === 'invalid') return t('users.reset.InvalidHint')
  if (state.value === 'done') return t('users.reset.DoneHint')
  if (state.value === 'ready' && email.value) return t('users.reset.For', { email: email.value })
  return undefined
})

async function submit() {
  if (!canSubmit.value) return
  submitting.value = true
  try {
    await api.auth.completePasswordReset(token, password.value)
    state.value = 'done'
    toast.success(t('users.reset.DoneTitle'))
  } catch (e) {
    if (e && e.code === 'ErrTokenInvalid') state.value = 'invalid'
  } finally {
    submitting.value = false
  }
}

onMounted(async () => {
  if (!token) {
    state.value = 'invalid'
    return
  }
  try {
    const res = await api.auth.checkPasswordResetToken(token)
    if (!res || !res.valid) {
      state.value = 'invalid'
      return
    }
    if (res.purpose) purpose.value = res.purpose
    email.value = res.email || ''
    state.value = 'ready'
  } catch {
    state.value = 'invalid'
  }
})
</script>

<template>
  <auth-layout class="reset-password" :title="title" :subtitle="subtitle">
    <div v-if="state === 'checking'" class="auth-form" aria-busy="true">
      <span class="skeleton" style="display: block; height: 2.25rem" />
      <span class="skeleton" style="display: block; height: 2.25rem; margin-top: 1.5rem" />
    </div>
    <form v-else-if="state === 'ready'" class="auth-form" @submit.prevent="submit()">
      <input type="email" name="username" autocomplete="username" :value="email" hidden readonly />
      <text-field
        v-model="password"
        autofocus
        type="password"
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
        :label="t('users.ConfirmPassword')"
        icon="lock"
        :error="errorConfirm"
        @change="errorConfirm = ''"
        @blur="errorConfirm = !confirmPassword || confirmPassword === password ? '' : t('users.PasswordMismatch')"
      />
      <btn color="primary" class="auth-submit" :disabled="!canSubmit" @click="submit()">
        <icon v-if="submitting" name="loading" spin />{{ purpose === 'invite' ? t('users.reset.InviteSubmit') : t('users.reset.Submit') }}
      </btn>
    </form>
    <div v-else class="auth-form">
      <btn color="primary" class="auth-submit" @click="router.push({ name: 'Login' })" v-text="t('users.LoginAction')" />
    </div>
  </auth-layout>
</template>
