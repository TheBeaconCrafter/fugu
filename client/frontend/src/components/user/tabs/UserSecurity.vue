<script setup>
import { ref, computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import Toggle from '@/components/ui/Toggle.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import UserStatusBadge from '@/components/user/UserStatusBadge.vue'
import { isBlocked } from '@/utils/users'
import { formatDateTime } from '@/utils/format'

// Account controls for admins: status, forced password change, reset and
// invite links, second factor reset and deletion. Each is a row with what it
// does on the left and its control on the right.
const props = defineProps({
  user: { type: Object, required: true },
  isSelf: { type: Boolean, default: false }
})
const emit = defineEmits(['changed', 'suspend', 'delete'])
const { t, te, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')

const canStatus = api.auth.hasScope('users.status.edit')
const canSecurity = api.auth.hasScope('users.security.edit')
const canDelete = api.auth.hasScope('users.info.edit')

const blocked = computed(() => isBlocked(props.user))
const busy = ref('')
const links = ref({}) // kind -> { sent, link, expiresAt, error }
const showReset2fa = ref(false)
const resetOtp = ref(true)
const resetPasskeys = ref(true)

const hasSecondFactor = computed(() => props.user.otpActive || (props.user.passkeyCount || 0) > 0)

async function reactivate() {
  busy.value = 'status'
  try {
    await api.user.activate(props.user.id)
    toast.success(t('users.security.Reactivated'))
    emit('changed')
  } finally {
    busy.value = ''
  }
}

async function setRequired(value) {
  busy.value = 'required'
  try {
    await api.user.setPasswordResetRequired(props.user.id, value)
    toast.success(value ? t('users.security.RequireOn') : t('users.security.RequireOff'))
    emit('changed')
  } finally {
    busy.value = ''
  }
}

async function sendLink(kind) {
  busy.value = kind
  try {
    const res = kind === 'invite'
      ? await api.user.sendInvite(props.user.id, true)
      : await api.user.sendPasswordReset(props.user.id, true)
    links.value = { ...links.value, [kind]: res }
    if (res.sent) toast.success(t('users.security.LinkSent', { email: props.user.email }))
  } finally {
    busy.value = ''
  }
}

function linkError(res) {
  if (!res || res.sent) return ''
  const code = res.error
  const reason = code && te('errors.' + code) ? t('errors.' + code) : t('users.security.EmailFailed')
  return reason + ' ' + t('users.security.CopyInstead')
}

async function reset2fa() {
  busy.value = '2fa'
  try {
    await api.user.resetTwoFactor(props.user.id, { otp: resetOtp.value, passkeys: resetPasskeys.value })
    toast.success(t('users.security.TwoFactorReset'))
    showReset2fa.value = false
    emit('changed')
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <div class="settings-rows card">
    <div v-if="canStatus" class="setting-row">
      <div class="setting-text">
        <h3 class="setting-title">{{ t('users.security.Status') }} <user-status-badge v-if="user.status" :user="user" /></h3>
        <p class="setting-hint" v-text="isSelf ? t('users.security.StatusSelf') : t('users.security.StatusHint')" />
      </div>
      <div v-if="!isSelf" class="setting-control">
        <btn v-if="blocked" :disabled="busy === 'status'" @click="reactivate()"><icon name="user-reactivate" />{{ t('users.security.Reactivate') }}</btn>
        <template v-else>
          <btn @click="emit('suspend', 'locked')"><icon name="user-lock" />{{ t('users.security.Lock') }}</btn>
          <btn color="error" @click="emit('suspend', 'suspended')"><icon name="user-suspend" />{{ t('users.security.Suspend') }}</btn>
        </template>
      </div>
    </div>

    <div v-if="canSecurity" class="setting-row">
      <div class="setting-text">
        <h3 class="setting-title" v-text="t('users.security.RequireChange')" />
        <p class="setting-hint" v-text="t('users.security.RequireChangeHint')" />
      </div>
      <div class="setting-control">
        <toggle
          :model-value="!!user.passwordResetRequired"
          :disabled="busy === 'required'"
          :label="user.passwordResetRequired ? t('users.security.Required') : t('users.security.NotRequired')"
          @update:modelValue="setRequired($event)"
        />
      </div>
    </div>

    <div v-for="kind in (canSecurity ? ['reset', 'invite'] : [])" :key="kind" class="setting-row">
      <div class="setting-text">
        <h3 class="setting-title" v-text="t('users.security.link.' + kind)" />
        <p class="setting-hint" v-text="t('users.security.linkHint.' + kind, { email: user.email })" />
        <template v-if="links[kind]">
          <p v-if="!links[kind].sent" class="setting-warning"><icon name="offline-alert" />{{ linkError(links[kind]) }}</p>
          <div v-if="links[kind].link" class="copy-field">
            <input class="field-input" type="text" readonly :value="links[kind].link" :aria-label="t('users.security.link.' + kind)" @focus="$event.target.select()" />
            <copy-button :text="links[kind].link" />
          </div>
          <p v-if="links[kind].expiresAt" class="field-hint" v-text="t('users.invite.Expires', { time: formatDateTime(links[kind].expiresAt, locale) })" />
        </template>
      </div>
      <div class="setting-control">
        <btn :disabled="busy === kind" @click="sendLink(kind)"><icon :name="busy === kind ? 'loading' : 'send'" :spin="busy === kind" />{{ links[kind] ? t('users.security.SendAgain') : t('users.security.Send') }}</btn>
      </div>
    </div>

    <div v-if="canSecurity" class="setting-row">
      <div class="setting-text">
        <h3 class="setting-title" v-text="t('users.security.TwoFactor')" />
        <p class="setting-hint">
          {{ user.otpActive ? t('users.security.OtpActive') : t('users.security.OtpInactive') }}
          {{ t('users.security.PasskeyCount', { n: user.passkeyCount || 0 }, user.passkeyCount || 0) }}
        </p>
      </div>
      <div class="setting-control">
        <btn :disabled="!hasSecondFactor" @click="showReset2fa = true"><icon name="reset-2fa" />{{ t('users.security.ResetTwoFactor') }}</btn>
      </div>
    </div>

    <div v-if="canDelete && !isSelf" class="setting-row">
      <div class="setting-text">
        <h3 class="setting-title" v-text="t('users.Delete')" />
        <p class="setting-hint" v-text="t('users.security.DeleteBody')" />
      </div>
      <div class="setting-control">
        <btn color="error" @click="emit('delete')"><icon name="remove" />{{ t('users.Delete') }}</btn>
      </div>
    </div>

    <overlay v-model="showReset2fa" :title="t('users.security.ResetTwoFactorTitle', { name: user.username })" closable>
      <div class="dialog-body">
        <p class="dialog-text" v-text="t('users.security.ResetTwoFactorBody')" />
        <label class="check-row">
          <input v-model="resetOtp" type="checkbox" class="row-check" :disabled="!user.otpActive" />
          <span class="check-text">
            <span class="check-title" v-text="t('users.Otp')" />
            <span class="check-hint" v-text="user.otpActive ? t('users.security.OtpResetHint') : t('users.security.OtpInactive')" />
          </span>
        </label>
        <label class="check-row">
          <input v-model="resetPasskeys" type="checkbox" class="row-check" :disabled="!user.passkeyCount" />
          <span class="check-text">
            <span class="check-title" v-text="t('users.Passkeys')" />
            <span class="check-hint" v-text="t('users.security.PasskeyCount', { n: user.passkeyCount || 0 }, user.passkeyCount || 0)" />
          </span>
        </label>
        <div class="form-actions dialog-actions">
          <btn @click="showReset2fa = false">{{ t('common.Cancel') }}</btn>
          <btn color="error" :disabled="busy === '2fa' || (!(resetOtp && user.otpActive) && !(resetPasskeys && user.passkeyCount))" @click="reset2fa()"><icon name="reset-2fa" />{{ t('users.security.ResetTwoFactor') }}</btn>
        </div>
      </div>
    </overlay>
  </div>
</template>
