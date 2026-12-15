<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Collapse from '@/components/ui/Collapse.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import OtpInput from '@/components/ui/OtpInput.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')

// isSecureContext is true on localhost, but localhost isn't allowed for webauthn, using location instead
const passkeysSupported = location.protocol === 'https:' && (location.port === "" || location.port === "443") && window.navigator && navigator.credentials

const loading = ref(false)
const otpEnabled = ref(false)
const otpEnrolling = ref(false)
const otpQrCode = ref(false)
const otpSecret = ref(false)
const otpDisabling = ref(false)
const otpRecovery = ref(false)
const recoveryCodes = ref([])
const regeneratingRecoveryCodes = ref(false)
const token = ref('')
const passkeys = ref([])
const passkeyName = ref('')
const enrollingPasskey = ref(false)
const allowPasswordless = ref(false)

onMounted(async () => {
  loading.value = true
  otpEnabled.value = await api.self.isOtpEnabled()
  await loadPasskeys()
  loading.value = false
})

async function loadPasskeys() {
  passkeys.value = await api.self.getPasskeys()
  const self = await api.self.get()
  allowPasswordless.value = self.allowPasswordlessLogin && passkeys.value.length
}

async function startOtpEnroll() {
  const data = await api.self.startOtpEnroll()
  otpEnrolling.value = true
  otpQrCode.value = data.img
  otpSecret.value = data.secret
}

function resetOtpEnroll() {
  otpEnrolling.value = false
  otpQrCode.value = false
  otpSecret.value = false
  token.value = ''
}

async function confirmOtpEnroll() {
  const res = await api.self.validateOtpEnroll(token.value)
  resetOtpEnroll()
  recoveryCodes.value = res.recoveryCodes
  otpEnabled.value = await api.self.isOtpEnabled()
  toast.success(t('users.UpdateSuccess'))
}

function startRegenerateRecoveryCodes() {
  regeneratingRecoveryCodes.value = true
}

function resetRegenerateRecoveryCodes() {
  regeneratingRecoveryCodes.value = false
  token.value = ''
  otpRecovery.value = false
}

async function confirmRegenerateRecoveryCodes() {
  const res = await api.self.regenerateRecoveryCodes(token.value)
  resetRegenerateRecoveryCodes()
  recoveryCodes.value = res.recoveryCodes
  toast.success(t('users.UpdateSuccess'))
}

function saveRecoveryCodes() {
  const el = document.createElement('a')
  el.setAttribute('href', 'data:text/plain;charset=utf-8,' + encodeURIComponent(recoveryCodes.value.join('\n')))
  el.setAttribute('download', 'recovery-codes.txt')
  el.click()
}

function startOtpDeactivation() {
  otpDisabling.value = true
}

function resetOtpDeactivation() {
  otpDisabling.value = false
  token.value = ''
  otpRecovery.value = false
}

async function confirmOtpDeactivation() {
  await api.self.disableOtp(token.value)
  resetOtpDeactivation()
  otpEnabled.value = await api.self.isOtpEnabled()
  toast.success(t('users.UpdateSuccess'))
}

async function enrollPasskey() {
  if (passkeyName.value.trim().length === 0) return
  await api.self.enrollPasskey(passkeyName.value.trim())
  toast.success(t('users.UpdateSuccess'))
  passkeyName.value = ''
  enrollingPasskey.value = false
  loading.value = true
  await loadPasskeys()
  loading.value = false
}

async function removePasskey(id) {
  await api.self.deletePasskey(id)
  loading.value = true
  await loadPasskeys()
  loading.value = false
}

async function setPasswordless(e) {
  await api.self.setAllowPasswordlessLogin(e)
  toast.success(t('users.UpdateSuccess'))
  await loadPasskeys()
}
</script>

<template>
  <section class="card self-section mfa">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.2fa')" />
      <p class="self-section-description" v-text="t('users.SecurityDescription')" />
    </header>
    <div v-if="loading" class="self-section-loading"><loader small /></div>
    <template v-else>
      <div class="otp security-item">
        <div class="security-item-text">
          <div class="security-item-title">
            <h3 v-text="t('users.Otp')" />
            <span v-if="otpEnabled" class="badge badge-dot badge-success" v-text="t('users.OtpOn')" />
            <span v-else class="badge badge-dot" v-text="t('users.OtpOff')" />
          </div>
          <p class="description" v-text="t('users.OtpHint')" />
        </div>
        <div class="security-item-actions">
          <btn v-if="otpEnabled" class="otp-regenerate-recovery-codes" @click="startRegenerateRecoveryCodes()"><icon name="refresh" />{{ t('users.RegenerateRecoveryCodes') }}</btn>
          <btn v-if="otpEnabled" class="otp-toggle" color="error" @click="startOtpDeactivation()"><icon name="lock-off" />{{ t('users.OtpDisable') }}</btn>
          <btn v-else class="otp-toggle" color="primary" @click="startOtpEnroll()"><icon name="lock" />{{ t('users.OtpEnable') }}</btn>
        </div>
      </div>

      <div v-if="passkeysSupported" class="passkeys security-item">
        <div class="security-item-text">
          <div class="security-item-title">
            <h3 v-text="t('users.Passkeys')" />
            <span class="badge" v-text="passkeys.length" />
          </div>
          <ul v-if="passkeys.length" class="passkey-list">
            <li v-for="passkey in passkeys" :key="passkey.id" class="passkey">
              <icon name="lock" />
              <span class="name truncate" v-text="passkey.name" />
              <btn variant="icon" class="remove" :tooltip="t('users.RemovePasskey')" :aria-label="t('users.RemovePasskey')" @click="removePasskey(passkey.id)"><icon name="remove" /></btn>
            </li>
          </ul>
          <p v-else class="description" v-text="t('users.PasskeysEmpty')" />
          <collapse :title="t('users.PasskeyAdvanced')">
            <toggle
              :model-value="allowPasswordless"
              :label="t('users.AllowPasswordlessLogin')"
              :hint="t('users.AllowPasswordlessLoginHint')"
              :disabled="passkeys.length === 0"
              @update:modelValue="setPasswordless($event)"
            />
          </collapse>
        </div>
        <div class="security-item-actions">
          <btn @click="enrollingPasskey = true"><icon name="plus" />{{ t('users.EnrollPasskey') }}</btn>
        </div>
      </div>
    </template>

    <!-- Confirm OTP Enrollment -->
    <overlay v-model="otpEnrolling" class="otp-enroll" :title="t('users.OtpSetup')" closable @close="resetOtpEnroll()">
      <div class="otp-enroll-content">
        <div class="otp-enroll-qr">
          <img :src="otpQrCode" :alt="t('users.OtpSetupHint')" />
        </div>
        <div class="otp-enroll-info">
          <p v-text="t('users.OtpSetupHint')" />
          <div class="otp-enroll-secret-label" v-text="t('users.OtpSecret')" />
          <code class="otp-enroll-secret" v-text="otpSecret" />
          <otp-input :label="t('users.OtpConfirm')" @update:modelValue="token = $event" @complete="token = $event; confirmOtpEnroll()" />
        </div>
      </div>
      <div class="overlay-actions otp-enroll-actions">
        <btn @click="resetOtpEnroll()" v-text="t('common.Cancel')" />
        <btn color="primary" @click="confirmOtpEnroll()" v-text="t('users.OtpEnable')" />
      </div>
    </overlay>

    <!-- Confirm Recovery Code Regeneration -->
    <overlay v-model="regeneratingRecoveryCodes" class="recovery-code-regeneration" :title="t('users.RegenerateRecoveryCodes')" closable @close="resetRegenerateRecoveryCodes()">
      <div class="otp-confirm-content recovery-code-regeneration-content">
        <p class="text-muted" v-text="t('users.RegenerateRecoveryCodesHint')" />
        <otp-input v-if="!otpRecovery" :label="t('users.OtpConfirm')" @update:modelValue="token = $event" @complete="token = $event; confirmRegenerateRecoveryCodes()" />
        <text-field v-else id="recovery-code" v-model="token" :label="t('users.RecoveryCode')" icon="recovery-code" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus />
        <btn variant="text" @click="otpRecovery = !otpRecovery; token = ''" v-text="otpRecovery ? t('users.OtpUseAuthenticator') : t('users.OtpUseRecovery')" />
      </div>
      <div class="overlay-actions recovery-code-regeneration-actions">
        <btn @click="resetRegenerateRecoveryCodes()" v-text="t('common.Cancel')" />
        <btn color="primary" @click="confirmRegenerateRecoveryCodes()" v-text="t('users.RegenerateRecoveryCodes')" />
      </div>
    </overlay>

    <!-- Confirm Disabling OTP -->
    <overlay v-model="otpDisabling" class="otp-deactivation" :title="t('users.OtpDisable')" closable @close="resetOtpDeactivation()">
      <div class="otp-confirm-content otp-deactivation-content">
        <otp-input v-if="!otpRecovery" :label="t('users.OtpConfirm')" @update:modelValue="token = $event" @complete="token = $event; confirmOtpDeactivation()" />
        <text-field v-else id="recovery-code" v-model="token" :label="t('users.RecoveryCode')" icon="recovery-code" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus />
        <btn variant="text" @click="otpRecovery = !otpRecovery; token = ''" v-text="otpRecovery ? t('users.OtpUseAuthenticator') : t('users.OtpUseRecovery')" />
      </div>
      <div class="overlay-actions otp-deactivation-actions">
        <btn @click="resetOtpDeactivation()" v-text="t('common.Cancel')" />
        <btn color="error" @click="confirmOtpDeactivation()" v-text="t('users.OtpDisable')" />
      </div>
    </overlay>

    <!-- Display Recovery Codes -->
    <overlay :model-value="recoveryCodes.length > 0" class="recovery-codes" :title="t('users.RecoveryCodes')" closable @close="recoveryCodes = []">
      <p class="text-muted" v-text="t('users.RecoveryCodesHint')" />
      <div class="codes">
        <span v-for="code in recoveryCodes" :key="code" class="code"><code v-text="code" /></span>
      </div>
      <div class="overlay-actions">
        <btn color="primary" @click="saveRecoveryCodes()"><icon name="download" />{{ t('users.SaveRecoveryCodes') }}</btn>
      </div>
    </overlay>

    <!-- Enroll Passkey -->
    <overlay v-model="enrollingPasskey" class="passkey-enroll" :title="t('users.EnrollPasskey')" closable @close="passkeyName = ''">
      <text-field v-model="passkeyName" autofocus :label="t('common.Name')" @keydown.enter="enrollPasskey()" />
      <div class="overlay-actions">
        <btn color="primary" :disabled="passkeyName.trim().length === 0" @click="enrollPasskey()"><icon name="lock" />{{ t('users.EnrollPasskey') }}</btn>
      </div>
    </overlay>
  </section>
</template>
