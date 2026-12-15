<script setup>
import { ref, computed, inject, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import { randomPassword, usernameFromEmail } from '@/utils/users'
import { formatDateTime } from '@/utils/format'

// Invite someone: creates the account with a throwaway password, applies the
// chosen roles and sends an invite link (valid 7 days) through which the
// person sets their own password. When email is not set up the link is shown
// for copying instead.
const props = defineProps({
  roles: { type: Array, default: () => [] }
})
const emit = defineEmits(['close', 'invited'])
const api = inject('api')
const validate = inject('validate')
const { t, te, locale } = useI18n()

const email = ref('')
const username = ref('')
const usernameTouched = ref(false)
const roleIds = ref([])
const emailError = ref('')
const usernameError = ref('')
const running = ref(false)
const result = ref(null) // { id, sent, link, expiresAt, error }
const failedStep = ref('')

const canApplyRoles = api.auth.hasScope('users.perms.edit') && props.roles.length > 0

watch(email, v => {
  if (!usernameTouched.value) username.value = usernameFromEmail(v)
})

const canSubmit = computed(() => !running.value && validate.email(email.value) && validate.username(username.value))

function toggleRole(id) {
  roleIds.value = roleIds.value.includes(id) ? roleIds.value.filter(r => r !== id) : [...roleIds.value, id]
}

async function submit() {
  if (!canSubmit.value) return
  running.value = true
  failedStep.value = ''
  let id
  try {
    id = await api.user.create(username.value.trim(), email.value.trim(), randomPassword())
  } catch {
    running.value = false
    return
  }
  try {
    if (canApplyRoles && roleIds.value.length > 0) {
      try {
        await api.user.applyRoles(id, roleIds.value, 'merge')
      } catch {
        failedStep.value = 'roles'
      }
    }
    const res = await api.user.sendInvite(id, true)
    result.value = { id, ...res }
  } catch {
    // the account exists; the invite can be sent again from its page
    result.value = { id, sent: false, link: '', error: 'invite' }
  } finally {
    running.value = false
  }
}

function errorText(code) {
  if (!code) return ''
  return te('errors.' + code) ? t('errors.' + code) : t('users.invite.NotSent')
}
</script>

<template>
  <overlay :model-value="true" :title="t('users.invite.Title')" closable class="invite-dialog" @close="emit('close')">
    <div class="dialog-body">
      <form v-if="!result" @submit.prevent="submit()">
        <p class="dialog-text" v-text="t('users.invite.Description')" />
        <text-field
          v-model="email"
          autofocus
          type="email"
          icon="email"
          :label="t('users.Email')"
          :error="emailError"
          @blur="emailError = !email || validate.email(email) ? '' : t('errors.ErrEmailInvalid')"
        />
        <text-field
          v-model="username"
          icon="account"
          :label="t('users.Username')"
          :hint="t('users.UsernameRule')"
          :error="usernameError"
          @change="usernameTouched = true"
          @blur="usernameError = !username || validate.username(username) ? '' : t('errors.ErrUsernameRequirements')"
        />
        <fieldset v-if="canApplyRoles" class="field">
          <legend class="field-label" v-text="t('users.invite.Roles')" />
          <label v-for="r in roles" :key="r.id" class="check-row">
            <input type="checkbox" class="row-check" :checked="roleIds.includes(r.id)" @change="toggleRole(r.id)" />
            <span class="check-text">
              <span class="check-title" v-text="r.name" />
              <span v-if="r.description" class="check-hint" v-text="r.description" />
            </span>
          </label>
        </fieldset>
        <div class="form-actions dialog-actions">
          <btn @click="emit('close')">{{ t('common.Cancel') }}</btn>
          <btn color="primary" :disabled="!canSubmit" @click="submit()"><icon :name="running ? 'loading' : 'send'" :spin="running" />{{ t('users.invite.Send') }}</btn>
        </div>
      </form>

      <div v-else class="invite-result">
        <p v-if="result.sent" class="dialog-text"><icon name="online" class="text-success" />{{ t('users.invite.Sent', { email }) }}</p>
        <p v-else class="dialog-text"><icon name="offline-alert" class="text-warning" />{{ t('users.invite.Created', { name: username }) }} {{ result.link ? t('users.invite.CopyInstead') : errorText(result.error) }}</p>
        <div v-if="result.link" class="copy-field">
          <input class="field-input" type="text" readonly :value="result.link" :aria-label="t('users.invite.Link')" @focus="$event.target.select()" />
          <copy-button :text="result.link" :label="t('users.invite.Link')" />
        </div>
        <p v-if="result.expiresAt" class="field-hint" v-text="t('users.invite.Expires', { time: formatDateTime(result.expiresAt, locale) })" />
        <p v-if="failedStep === 'roles'" class="dialog-note"><icon name="info" />{{ t('users.invite.RolesFailed') }}</p>
        <div class="form-actions dialog-actions">
          <btn @click="emit('invited', null)">{{ t('common.Close') }}</btn>
          <btn color="primary" @click="emit('invited', result.id)"><icon name="account" />{{ t('users.invite.OpenUser') }}</btn>
        </div>
      </div>
    </div>
  </overlay>
</template>
