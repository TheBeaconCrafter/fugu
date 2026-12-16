<script setup>
import { ref, inject, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import UserStatusBadge from '@/components/user/UserStatusBadge.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import AvatarCropper from '@/components/user/AvatarCropper.vue'
import { checkUpload, dataUrlToBlob, pictureFileName } from '@/utils/avatar'
import { formatDateTime, formatRelativeTime, formatCount } from '@/utils/format'

// Account facts (narrow) next to the upstream details form (wide).
const props = defineProps({
  user: { type: Object, required: true }
})
const emit = defineEmits(['changed'])
const { t, locale } = useI18n()
const n = v => formatCount(v, locale.value)
const api = inject('api')
const toast = inject('toast')
const validate = inject('validate')

const username = ref(props.user.username)
const email = ref(props.user.email)
const password = ref('')
const usernameError = ref('')
const emailError = ref('')
const passwordError = ref('')
const saving = ref(false)

watch(() => props.user, u => {
  username.value = u.username
  email.value = u.email
})

const canEdit = api.auth.hasScope('users.info.edit')

function canSubmit() {
  return validate.username(username.value) &&
    validate.email(email.value) &&
    (validate.password(password.value) || password.value.length === 0)
}

async function submit() {
  if (!canSubmit() || saving.value) return
  saving.value = true
  try {
    await api.user.update(props.user.id, {
      username: username.value,
      email: email.value,
      password: password.value || undefined
    })
    password.value = ''
    toast.success(t('users.UpdateSuccess'))
    emit('changed')
  } finally {
    saving.value = false
  }
}

// Fugu: admins change or remove the user's picture (PUT/DELETE /api/users/:id/avatar)
const fileInput = ref(null)
const cropOpen = ref(false)
const cropFile = ref(null)
const pictureBusy = ref(false)
const hasPicture = () => !!(props.user.avatar && props.user.avatar.source === 'upload')

function pickPicture() {
  if (fileInput.value) fileInput.value.click()
}

function onPictureFile(e) {
  const file = e.target.files && e.target.files[0]
  e.target.value = ''
  if (!file) return
  const problem = checkUpload(file)
  if (problem) {
    toast.error(t(problem === 'size' ? 'users.profile.PictureTooLarge' : 'users.profile.PictureWrongType'))
    return
  }
  cropFile.value = file
  cropOpen.value = true
}

async function onPictureCropped(dataUrl) {
  const blob = dataUrlToBlob(dataUrl)
  if (!blob) return
  pictureBusy.value = true
  try {
    await api.user.uploadAvatar(props.user.id, blob, pictureFileName(blob.type))
    toast.success(t('users.profile.PictureSaved'))
    emit('changed')
  } finally {
    pictureBusy.value = false
  }
}

async function removePicture() {
  pictureBusy.value = true
  try {
    await api.user.deleteAvatar(props.user.id)
    toast.success(t('users.profile.PictureRemoved'))
    emit('changed')
  } finally {
    pictureBusy.value = false
  }
}

function when(date) {
  return date ? formatDateTime(date, locale.value) : ''
}
</script>

<template>
  <div class="user-columns">
    <section class="card">
      <div class="card-header">
        <h2 class="card-title" v-text="t('users.profile.Account')" />
      </div>
      <div class="user-picture">
        <user-avatar :name="user.username" :email="user.email" :avatar="user.avatar" :size="48" />
        <div v-if="canEdit" class="user-picture-actions">
          <btn :disabled="pictureBusy" @click="pickPicture()"><icon name="camera" />{{ t('users.profile.ChangePicture') }}</btn>
          <btn v-if="hasPicture()" variant="text" :disabled="pictureBusy" @click="removePicture()" v-text="t('users.profile.RemovePicture')" />
          <input ref="fileInput" class="sr-only" type="file" accept="image/png,image/jpeg,image/webp,image/gif" tabindex="-1" aria-hidden="true" @change="onPictureFile" />
        </div>
      </div>
      <dl class="facts">
        <div class="fact">
          <dt v-text="t('users.profile.Id')" />
          <dd class="value" v-text="user.id" />
        </div>
        <div v-if="user.status" class="fact">
          <dt v-text="t('users.filter.Status')" />
          <dd><user-status-badge :user="user" /></dd>
        </div>
        <div v-if="user.createdAt" class="fact">
          <dt v-text="t('users.Created')" />
          <dd class="value" :title="when(user.createdAt)" v-text="when(user.createdAt)" />
        </div>
        <div v-if="'lastLoginAt' in user" class="fact">
          <dt v-text="t('users.LastLogin')" />
          <dd>
            <template v-if="user.lastLoginAt">
              <span class="value" :title="when(user.lastLoginAt)" v-text="formatRelativeTime(user.lastLoginAt, locale)" />
              <span v-if="user.lastLoginIp" class="fact-meta" v-text="user.lastLoginIp" />
            </template>
            <span v-else class="text-subtle" v-text="t('users.NeverLoggedIn')" />
          </dd>
        </div>
        <div v-if="'failedLoginCount' in user" class="fact">
          <dt v-text="t('users.profile.FailedLogins')" />
          <dd :class="['value', user.failedLoginCount > 0 ? 'text-warning' : '']" v-text="n(user.failedLoginCount || 0)" />
        </div>
        <div class="fact">
          <dt v-text="t('users.Otp')" />
          <dd v-text="user.otpActive ? t('users.OtpOn') : t('users.OtpOff')" />
        </div>
        <div v-if="'passkeyCount' in user" class="fact">
          <dt v-text="t('users.Passkeys')" />
          <dd class="value">
            {{ n(user.passkeyCount || 0) }}
            <span v-if="user.allowPasswordlessLogin" class="fact-meta" v-text="t('users.profile.Passwordless')" />
          </dd>
        </div>
        <div v-if="user.passwordResetRequired" class="fact">
          <dt v-text="t('users.profile.Password')" />
          <dd><span class="badge badge-dot badge-warning" v-text="t('users.profile.ChangeRequired')" /></dd>
        </div>
      </dl>
    </section>

    <section class="card">
      <div class="card-header">
        <h2 class="card-title" v-text="t('users.Details')" />
      </div>
      <form class="user-form" @submit.prevent="submit()">
        <text-field
          v-model="username"
          :label="t('users.Username')"
          icon="account"
          :error="usernameError"
          :disabled="!canEdit"
          @blur="usernameError = validate.username(username) ? '' : t('errors.ErrUsernameRequirements')"
        />
        <text-field
          v-model="email"
          :label="t('users.Email')"
          type="email"
          icon="email"
          :error="emailError"
          :disabled="!canEdit"
          @blur="emailError = validate.email(email) ? '' : t('errors.ErrEmailInvalid')"
        />
        <text-field
          v-if="canEdit"
          v-model="password"
          :label="t('users.NewPassword')"
          :hint="t('users.NewPasswordHint')"
          type="password"
          icon="lock"
          :error="passwordError"
          @blur="passwordError = (validate.password(password) || password.length === 0) ? '' : t('errors.ErrPasswordRequirements')"
        />
        <div v-if="canEdit" class="form-actions">
          <btn color="primary" :disabled="!canSubmit() || saving" @click="submit()"><icon name="save" />{{ t('users.UpdateDetails') }}</btn>
        </div>
      </form>
    </section>
    <avatar-cropper v-if="canEdit" v-model="cropOpen" :file="cropFile" @done="onPictureCropped" />
  </div>
</template>

