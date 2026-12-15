<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Avatar from '@/components/ui/Avatar.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Segmented from '@/components/ui/Segmented.vue'
import TextField from '@/components/ui/TextField.vue'
import AvatarCropper from '@/components/user/AvatarCropper.vue'
import { checkUpload } from '@/utils/avatar'
import { MAX_DISPLAY_NAME, normalizeDisplayName } from '@/utils/preferences'

// Picture and display name. Both are personal preferences stored in the
// user settings store, so they only need a login (no password, no self.edit).
const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const preferences = inject('preferences')

const user = ref(null)
const fileInput = ref(null)
const cropOpen = ref(false)
const cropFile = ref(null)
const displayName = ref(preferences.state.displayName)
const saving = ref(false)

const source = computed(() => preferences.state.avatarSource)
const hasUpload = computed(() => !!preferences.state.avatar)
const sourceOptions = computed(() => [
  ...(hasUpload.value ? [{ value: 'upload', label: t('users.profile.SourceUpload') }] : []),
  { value: 'auto', label: t('users.profile.SourceGravatar') },
  { value: 'initials', label: t('users.profile.SourceInitials') }
])
const nameChanged = computed(() => normalizeDisplayName(displayName.value) !== preferences.state.displayName)
const nameTooLong = computed(() => Array.from(displayName.value || '').length > MAX_DISPLAY_NAME)

onMounted(async () => {
  user.value = await api.self.get()
})

function report(where) {
  if (where === 'local') toast.error(t('users.profile.SavedLocally'))
}

function pickFile() {
  if (fileInput.value) fileInput.value.click()
}

function onFile(e) {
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

async function onCropped(dataUrl) {
  report(await preferences.set('avatar', dataUrl))
  report(await preferences.set('avatarSource', 'upload'))
  toast.success(t('users.profile.PictureSaved'))
}

async function removePicture() {
  report(await preferences.set('avatar', ''))
  report(await preferences.set('avatarSource', 'auto'))
}

async function setSource(value) {
  report(await preferences.set('avatarSource', value))
}

async function saveName() {
  if (nameTooLong.value) return
  saving.value = true
  const where = await preferences.set('displayName', displayName.value)
  saving.value = false
  displayName.value = preferences.state.displayName
  if (where === 'remote') toast.success(t('users.profile.NameSaved'))
  else report(where)
}
</script>

<template>
  <section class="card self-section profile-section">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.profile.Personal')" />
      <p class="self-section-description" v-text="t('users.profile.PersonalDescription')" />
    </header>
    <div class="profile-body">
      <div class="profile-picture">
        <div class="profile-identity">
          <avatar :user="user" :size="64" class="profile-avatar" />
          <div class="profile-identity-text">
            <div class="profile-identity-name truncate" v-text="preferences.state.displayName || (user && user.username) || ''" />
            <div v-if="user" class="profile-identity-meta truncate" v-text="preferences.state.displayName && preferences.state.displayName !== user.username ? user.username + ' · ' + user.email : user.email" />
            <div class="profile-identity-actions">
              <btn @click="pickFile()"><icon name="camera" />{{ t(hasUpload ? 'users.profile.ChangePicture' : 'users.profile.UploadPicture') }}</btn>
              <btn v-if="hasUpload" variant="text" @click="removePicture()" v-text="t('users.profile.RemovePicture')" />
            </div>
            <input ref="fileInput" class="sr-only" type="file" accept="image/png,image/jpeg,image/webp,image/gif" tabindex="-1" aria-hidden="true" @change="onFile" />
          </div>
        </div>
        <segmented
          class="profile-source"
          :label="t('users.profile.PictureSource')"
          :hint="t(source === 'auto' ? 'users.profile.SourceGravatarHint' : source === 'upload' ? 'users.profile.SourceUploadHint' : 'users.profile.SourceInitialsHint')"
          :options="sourceOptions"
          :model-value="source"
          @update:modelValue="setSource"
        />
      </div>
      <form class="profile-name" @submit.prevent="saveName()">
        <text-field
          v-model="displayName"
          name="displayName"
          :label="t('users.profile.DisplayName')"
          :hint="t('users.profile.DisplayNameHint')"
          :error="nameTooLong ? t('users.profile.DisplayNameTooLong', { n: MAX_DISPLAY_NAME }) : undefined"
        />
        <btn color="primary" :disabled="!nameChanged || nameTooLong || saving" @click="saveName()"><icon name="save" />{{ t('common.Save') }}</btn>
      </form>
    </div>
  </section>
  <avatar-cropper v-model="cropOpen" :file="cropFile" @done="onCropped" />
</template>
