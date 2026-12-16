<script setup>
import { ref, computed, inject, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { targetBody, targetErrors, targetNeedsPassword } from '@/utils/backups'
import { apiError } from '@/utils/automations'

// Create or edit a backup target (local folder or WebDAV) with a
// "Test connection" that works before saving. Passwords are write-only.
const props = defineProps({
  modelValue: { type: Boolean, required: true },
  target: { type: Object, default: () => null }, // null = new
  types: { type: Array, default: () => [] } // [{ type, usesPassword }]
})
const emit = defineEmits(['update:modelValue', 'saved'])

const { t, te } = useI18n()
const api = inject('api')
const toast = inject('toast')

const form = ref(null)
const changePassword = ref(false)
const touched = ref(false)
const saving = ref(false)
const testing = ref(false)
const testResult = ref(null) // { ok, error }
const serverError = ref('')

const isNew = computed(() => !props.target)
const typeList = computed(() => (props.types.length ? props.types : [{ type: 'local', usesPassword: false }, { type: 'webdav', usesPassword: true }]))
const usesPassword = computed(() => {
  const ty = typeList.value.find(x => x.type === (form.value && form.value.type))
  return ty ? !!ty.usesPassword : false
})
const errors = computed(() => (form.value ? targetErrors(form.value, props.target) : {}))
const needsPassword = computed(() => !!form.value && targetNeedsPassword(form.value, props.target))

// a new address (or no certificate checks) needs the stored password typed again
watch(needsPassword, need => {
  if (need && !changePassword.value) {
    changePassword.value = true
    form.value.password = ''
  }
})
const valid = computed(() => Object.keys(errors.value).length === 0)

watch(() => props.modelValue, open => {
  if (!open) return
  const tg = props.target
  form.value = tg
    ? { name: tg.name, type: tg.type, config: { ...(tg.config || {}) }, verifyChecksum: !!tg.verifyChecksum, password: undefined }
    : { name: '', type: typeList.value[0].type, config: {}, verifyChecksum: false, password: '' }
  changePassword.value = isNew.value || !(tg && tg.hasPassword)
  touched.value = false
  testResult.value = null
  serverError.value = ''
}, { immediate: true })

watch(() => form.value && form.value.type, () => { testResult.value = null })

function errorText(field) {
  if (!touched.value || !errors.value[field]) return ''
  return t('backups.errors.' + errors.value[field])
}

function body() {
  const f = { ...form.value }
  if (!usesPassword.value) f.password = undefined
  else if (!changePassword.value) f.password = undefined
  return targetBody(f, { includeType: isNew.value })
}

function typeLabel(type) {
  const k = 'backups.targetTypes.' + type
  return te(k) ? t(k) : type
}

async function test() {
  touched.value = true
  if (!valid.value) return
  testing.value = true
  testResult.value = null
  try {
    const b = body()
    testResult.value = isNew.value ? await api.backup.testNewTarget({ ...b, type: form.value.type }) : await api.backup.testTarget(props.target.id, b)
  } catch (e) {
    testResult.value = { ok: false, error: apiError(e).msg }
  } finally {
    testing.value = false
  }
}

async function save() {
  touched.value = true
  if (!valid.value) return
  saving.value = true
  serverError.value = ''
  try {
    const saved = isNew.value ? await api.backup.createTarget(body()) : await api.backup.updateTarget(props.target.id, body())
    toast.success(t(isNew.value ? 'backups.TargetCreated' : 'backups.TargetSaved'))
    emit('saved', saved)
    emit('update:modelValue', false)
  } catch (e) {
    const ae = apiError(e)
    serverError.value = ae.field ? `${ae.field}: ${ae.msg}` : (ae.msg || t('errors.ErrUnknownError'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <overlay :model-value="modelValue" closable :title="isNew ? t('backups.AddTarget') : t('backups.EditTarget')" class="backup-target-dialog" @update:modelValue="emit('update:modelValue', $event)">
    <form v-if="form" class="target-form" novalidate @submit.prevent="save()">
      <div v-if="isNew" class="mini-field">
        <span id="target-type-label" class="mini-label" v-text="t('backups.TargetType')" />
        <div class="segmented segmented-fill" role="radiogroup" aria-labelledby="target-type-label">
          <button v-for="ty in typeList" :key="ty.type" type="button" role="radio" :aria-checked="form.type === ty.type" :class="['segment', form.type === ty.type ? 'active' : '']" @click="form.type = ty.type" v-text="typeLabel(ty.type)" />
        </div>
      </div>
      <label class="mini-field">
        <span class="mini-label">{{ t('common.Name') }}<span class="req" aria-hidden="true">*</span></span>
        <input v-model="form.name" :class="['mini-input', errorText('name') ? 'is-invalid' : '']" type="text" maxlength="100" :placeholder="form.type === 'webdav' ? 'NAS' : t('backups.LocalPlaceholderName')" />
        <span v-if="errorText('name')" class="mini-error" v-text="errorText('name')" />
      </label>

      <template v-if="form.type === 'local'">
        <label class="mini-field">
          <span class="mini-label">{{ t('backups.Folder') }}<span class="req" aria-hidden="true">*</span></span>
          <input v-model="form.config.path" :class="['mini-input', errorText('path') ? 'is-invalid' : '']" type="text" placeholder="/var/backups/fugu" spellcheck="false" />
          <span v-if="errorText('path')" class="mini-error" v-text="errorText('path')" />
          <span v-else class="mini-hint" v-text="t('backups.FolderHint')" />
        </label>
      </template>

      <template v-else-if="form.type === 'webdav'">
        <label class="mini-field">
          <span class="mini-label">{{ t('backups.Url') }}<span class="req" aria-hidden="true">*</span></span>
          <input v-model="form.config.url" :class="['mini-input', errorText('url') ? 'is-invalid' : '']" type="url" placeholder="https://nas.example.com/remote.php/dav/files/fugu" spellcheck="false" />
          <span v-if="errorText('url')" class="mini-error" v-text="errorText('url')" />
        </label>
        <div class="field-grid">
          <label class="mini-field">
            <span class="mini-label" v-text="t('backups.Username')" />
            <input v-model="form.config.username" class="mini-input" type="text" autocomplete="off" />
          </label>
          <div class="mini-field">
            <span class="mini-label" v-text="t('backups.Password')" />
            <input v-if="changePassword" v-model="form.password" :class="['mini-input', errorText('password') ? 'is-invalid' : '']" type="password" autocomplete="new-password" :placeholder="isNew || needsPassword ? '' : t('backups.PasswordEmptyClears')" />
            <span v-if="needsPassword && !form.password" class="mini-error" v-text="t('backups.errors.passwordAgain')" />
            <div v-else class="password-set">
              <span class="badge badge-dot badge-success" v-text="t('backups.PasswordSet')" />
              <button type="button" class="link-button" @click="changePassword = true; form.password = ''" v-text="t('backups.ChangePassword')" />
            </div>
          </div>
        </div>
        <label class="mini-field">
          <span class="mini-label" v-text="t('backups.BasePath')" />
          <input v-model="form.config.basePath" :class="['mini-input', errorText('basePath') ? 'is-invalid' : '']" type="text" placeholder="fugu-backups" spellcheck="false" />
          <span v-if="errorText('basePath')" class="mini-error" v-text="errorText('basePath')" />
          <span v-else class="mini-hint" v-text="t('backups.BasePathHint')" />
        </label>
        <label class="check-row plain-check">
          <input v-model="form.config.insecureSkipVerify" type="checkbox" />
          <span class="check-text">
            <span v-text="t('backups.InsecureSkipVerify')" />
            <span class="text-subtle" v-text="t('backups.InsecureSkipVerifyHint')" />
          </span>
        </label>
      </template>

      <label class="check-row plain-check">
        <input v-model="form.verifyChecksum" type="checkbox" />
        <span class="check-text">
          <span v-text="t('backups.VerifyChecksum')" />
          <span class="text-subtle" v-text="t('backups.VerifyChecksumHint')" />
        </span>
      </label>

      <p v-if="testResult && testResult.ok" class="test-result is-ok" role="status"><icon name="check-circle-outline" />{{ t('backups.TestOk') }}</p>
      <p v-else-if="testResult" class="test-result is-failed" role="alert"><icon name="close-circle-outline" /><span>{{ t('backups.TestFailed') }} {{ testResult.error }}</span></p>
      <p v-if="serverError" class="form-error" role="alert"><icon name="offline-alert" />{{ serverError }}</p>

      <div class="form-actions">
        <btn color="neutral" :disabled="testing" @click="test()"><icon :name="testing ? 'loading' : 'connection'" :spin="testing" />{{ t('backups.TestConnection') }}</btn>
        <span class="spacer" />
        <btn variant="text" @click="emit('update:modelValue', false)" v-text="t('common.Cancel')" />
        <btn color="primary" :disabled="saving" @click="save()"><icon :name="saving ? 'loading' : 'save'" :spin="saving" />{{ t('common.Save') }}</btn>
      </div>
    </form>
  </overlay>
</template>
