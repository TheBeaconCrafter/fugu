<script setup>
import { ref, inject, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import TextField from '@/components/ui/TextField.vue'
import OtpInput from '@/components/ui/OtpInput.vue'
import Loader from '@/components/ui/Loader.vue'
import Btn from '@/components/ui/Btn.vue'
import defaultRoute from '@/router/defaultRoute'
import { isCompleteOtp, normalizeRecoveryCode } from '@/utils/otp'
import AuthLayout from './AuthLayout.vue'

const { t } = useI18n()
const api = inject('api')
const events = inject('events')
const validate = inject('validate')
const router = useRouter()

// isSecureContext is true on localhost, but localhost isn't allowed for webauthn, using location instead
const passkeysSupported = location.protocol === 'https:' && (location.port === "" || location.port === "443") && window.navigator && navigator.credentials

const loading = ref(false)
const step = ref('email')
const email = ref('')
const emailError = ref(false)
const emailInput = ref(null)
const password = ref('')
const passwordError = ref(false)
const otpRecovery = ref(false)
const token = ref('')
const secondFactorData = ref(null)

function loggedIn() {
  if (api.auth.isPasswordChangeRequired && api.auth.isPasswordChangeRequired()) {
    // keep returnTo for after the new password is set
    router.push({ name: 'ForcePasswordChange' })
    events.emit('login')
    return
  }
  try {
    router.push(JSON.parse(sessionStorage.getItem('returnTo')))
    sessionStorage.removeItem('returnTo')
  } catch {
    router.push(defaultRoute(api))
  }
  events.emit('login')
}

function validateEmail(onChange = false) {
  if (!validate.email(email.value)) {
    if (onChange === true) return
    emailError.value = true
  } else {
    emailError.value = false
  }
}

function emailErrorMsg() {
  if (emailError.value) return t('errors.ErrEmailInvalid')
}

function validatePassword(onChange = false) {
  if (!validate.password(password.value)) {
    if (onChange === true) return
    passwordError.value = true
  } else {
    passwordError.value = false
  }
}

function passwordErrorMsg() {
  if (passwordError.value) return t('errors.ErrPasswordRequirements')
}

async function attemptPasskeyLogin() {
  loading.value = true
  try {
    const res = await api.auth.passkeyLogin(email.value)
    return res !== false
  } finally {
    loading.value = false
  }
}

async function attemptPasskey2fa(doRedirect = false) {
  loading.value = true
  try {
    const attestation = await navigator.credentials.get(secondFactorData.value.webauthnChallenge)
    const done = await api.auth.validatePasskeyLogin(attestation)
    if (doRedirect && done) loggedIn()
    return done
  } finally {
    loading.value = false
  }
}

async function attemptPasswordLogin() {
  loading.value = true
  try {
    const res = await api.auth.login(email.value, password.value)
    secondFactorData.value = {
      otpEnabled: res.otpEnabled,
      webauthnChallenge: res.webauthnChallenge
    }
    return res.needsSecondFactor
  } finally {
    loading.value = false
  }
}

async function attemptOtpLogin() {
  loading.value = true
  try {
    await api.auth.loginOtp(otpRecovery.value ? normalizeRecoveryCode(token.value) : token.value)
    return true
  } catch(_) {
    return false
  } finally {
    loading.value = false
  }
}

function canNextStep() {
  if (step.value === 'email') {
    return validate.email(email.value)
  } else if (step.value === 'password') {
    return validate.password(password.value)
  } else if (step.value === 'secondFactor') {
    return otpRecovery.value ? normalizeRecoveryCode(token.value).length >= 6 : isCompleteOtp(token.value)
  }
}

function toggleRecovery() {
  otpRecovery.value = !otpRecovery.value
  token.value = ''
}

async function nextStep() {
  if (loading.value || !canNextStep()) return

  if (step.value === 'email') {
    if (passkeysSupported) {
      const done = await attemptPasskeyLogin()
      if (done) {
        loggedIn()
      } else {
        step.value = 'password'
      }
    } else {
      step.value = 'password'
    }
  } else if (step.value === 'password') {
    const needsSecondFactor = await attemptPasswordLogin()
    if (needsSecondFactor) {
      if (secondFactorData.value.webauthnChallenge) {
        try {
          const done = await attemptPasskey2fa()
          if (done) loggedIn()
        } catch (_) {
          // just catching to let the rest run
        }
      }
      step.value = 'secondFactor'
    } else {
      loggedIn()
    }
  } else if (step.value === 'secondFactor') {
    const done = await attemptOtpLogin()
    if (done) {
      loggedIn()
    }
  }
}
</script>

<template>
  <auth-layout :class="['login', step]" :title="t('users.Login')" :subtitle="t('users.LoginSubtitle')">
    <!-- one form with a real submit button, so password managers see a login form on every step -->
    <form class="auth-form" method="post" action="#" novalidate @submit.prevent="nextStep()">
      <text-field
        id="email"
        ref="emailInput"
        v-model="email"
        type="email"
        name="email"
        :autocomplete="passkeysSupported ? 'username webauthn' : 'username'"
        autocapitalize="off"
        spellcheck="false"
        :disabled="step !== 'email' || loading"
        :label="t('users.Email')"
        :error="emailErrorMsg()"
        icon="email"
        autofocus
        @blur="validateEmail"
        @change="validateEmail(true)"
      />
      <a v-if="step !== 'email'" class="change-email" href="#" @click.prevent="step = 'email'; nextTick(() => emailInput.focus())" v-text="t('users.ChangeEmail')" />
      <text-field
        v-if="step !== 'email'"
        id="password"
        v-model="password"
        type="password"
        name="password"
        autocomplete="current-password"
        :disabled="step !== 'password' || loading"
        :label="t('users.Password')"
        :error="passwordErrorMsg()"
        icon="lock"
        autofocus
        @blur="validatePassword"
        @change="validatePassword(true)"
      />
      <!-- lets password managers fill email and password together on the first step -->
      <input v-else v-model="password" name="password" type="password" autocomplete="current-password" tabindex="-1" aria-hidden="true" class="login-hidden-password" />
      <div v-if="step === 'secondFactor' && secondFactorData.otpEnabled" class="second-factor">
        <otp-input
          v-if="!otpRecovery"
          :disabled="loading"
          :label="t('users.OtpCode')"
          @update:model-value="token = $event"
          @complete="token = $event; nextStep()"
        />
        <text-field
          v-else
          id="recovery-code"
          v-model="token"
          name="recovery-code"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          icon="recovery-code"
          :label="t('users.RecoveryCode')"
          autofocus
          :disabled="loading"
        />
        <btn
          :disabled="loading"
          variant="text"
          @click="toggleRecovery()"
          v-text="otpRecovery ? t('users.OtpUseAuthenticator') : t('users.OtpUseRecovery')"
        />
      </div>
      <btn
        v-if="step === 'secondFactor' && secondFactorData.webauthnChallenge && passkeysSupported"
        :disabled="loading"
        variant="text"
        @click="attemptPasskey2fa(true)"
        v-text="t('users.RetryPasskey')"
      />
      <btn type="submit" color="primary" class="auth-submit" :disabled="loading || !canNextStep()">
        <loader v-if="loading" small />
        <span v-else v-text="step === 'secondFactor' ? t('users.Verify') : t('common.Next')" />
      </btn>
    </form>
    <template v-if="$config.registrationEnabled" #footer>
      <span v-text="t('users.NoAccount')" />
      <router-link :to="{ name: 'Register' }" v-text="t('users.RegisterAction')" />
    </template>
  </auth-layout>
</template>
