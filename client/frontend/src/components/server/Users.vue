<script setup>
import { computed, ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import { accessChoices, accessEnd, accessRequest, endsSoon, localInputValue } from '@/utils/serverAccess'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const { t, te, locale } = useI18n()
const toast = inject('toast')

const users = ref(null)
const newEmail = ref('')
const newChoice = ref('permanent')
const newUntil = ref('')

const perms = [
  'server.view',
	'server.admin',
	'server.delete',
	'server.definition.view',
	'server.definition.edit',
	'server.data.view',
	'server.data.edit',
  'server.data.edit.admin',
	'server.flags.view',
	'server.flags.edit',
	'server.name.edit',
	'server.identity.edit',
	'server.users.view',
	'server.users.create',
	'server.users.edit',
	'server.users.delete',
	//'server.tasks.view',
	//'server.tasks.run',
	//'server.tasks.create',
	//'server.tasks.delete',
	//'server.tasks.edit',
	'server.start',
	'server.stop',
	'server.kill',
	'server.install',
	'server.files.view',
	'server.files.edit',
	'server.sftp',
	'server.console',
	'server.console.send',
	'server.stats',
	'server.status',
	'server.backup.view',
	'server.backup.create',
	'server.backup.restore',
	'server.backup.delete',
	'server.software.view',
	'server.software.edit',
].map(scope => {
  const res = {
    label: t('scopes.name.' + scope.replace(/\./g, '-')),
    name: scope
  }
  if (te('scopes.hint.' + scope.replace(/\./g, '-'), locale))
    res.hint = t('scopes.hint.' + scope.replace(/\./g, '-'))
  return res
})

const props = defineProps({
  server: { type: Object, required: true }
})

// time-limited access (docs/features/server-access.md)
const ownEnd = computed(() => props.server.accessExpiresAt || null)
const choiceOptions = computed(() =>
  accessChoices(ownEnd.value).map((value) => ({ value, label: t('servers.Access.Choice.' + value) }))
)
if (ownEnd.value) newChoice.value = choiceOptions.value[0]?.value || 'custom'
const relative = (date) => formatRelativeTime(date, locale.value)
const absolute = (date) => formatDateTime(date, locale.value)
const endOf = (choice, until) => accessEnd(choice, until, { own: ownEnd.value })
const inviteReady = computed(() => !!newEmail.value && endOf(newChoice.value, newUntil.value) !== undefined)

async function sendInvite() {
  if (!inviteReady.value) return
  const end = endOf(newChoice.value, newUntil.value)
  // permanent is the default for new access, so it needs no flag
  await props.server.updateUser(accessRequest(newEmail.value, [], end === null ? undefined : end))
  newEmail.value = ''
  newUntil.value = ''
  toast.success(t('users.UserInvited'))
  loadUsers()
}

function editAccess(user) {
  user.accessEdit = { choice: choiceOptions.value[0]?.value || 'custom', until: user.expiresAt ? localInputValue(user.expiresAt) : '' }
}

async function saveAccess(user, end) {
  if (end === undefined) {
    toast.error(t('servers.Access.PickFuture'))
    return
  }
  await props.server.updateUser(accessRequest(user.email, grantedScopes(user), end))
  user.expiresAt = end
  user.accessEdit = null
  toast.success(t('servers.Access.Updated'))
}

function grantedCount(user) {
  return Object.values(user.scopes).filter(Boolean).length
}

function grantedScopes(user) {
  return Object.keys(user.scopes).filter(p => user.scopes[p])
}

async function updatePerms(user) {
  // only the scopes: the end of the access stays as it is
  await props.server.updateUser({ email: user.email, scopes: grantedScopes(user) })
  toast.success(t('users.UpdateSuccess'))
}

async function deleteUser(user) {
  await props.server.deleteUser(user.email)
  loadUsers()
}

async function loadUsers() {
  const u = (await props.server.getUsers()) || []
  users.value = u.map(user => {
    const scopes = {}
    perms.map(p => {
      scopes[p.name] = user.scopes.indexOf(p.name) > -1
    })
    user.scopes = scopes
    user.accessEdit = null
    return user
  })
}

function permissionDisabled(scope) {
  // always deny changing any permission if user doesn't have edit user permission
  if (!props.server.hasScope('server.users.edit')) return true

  // only allow changing any permission the current user posseses themselves
  return !props.server.hasScope(scope)
}

onMounted(async () => {
  loadUsers()
})
</script>

<template>
  <section class="card server-users">
    <div class="card-header">
      <div>
        <h2 class="card-title" v-text="t('users.Users')" />
        <p class="card-subtitle" v-text="t('servers.UsersDescription')" />
      </div>
    </div>
    <form v-if="server.hasScope('server.users.create')" class="inline-form invite" @submit.prevent="sendInvite()">
      <text-field v-model="newEmail" type="email" icon="email" :label="t('users.Email')" />
      <dropdown v-model="newChoice" class="access-choice" :options="choiceOptions" label-prop="label" :label="t('servers.Access.Label')" />
      <text-field v-if="newChoice === 'custom'" v-model="newUntil" class="access-until" type="datetime-local" :label="t('servers.Access.Until')" />
      <btn color="primary" :disabled="!inviteReady" @click="sendInvite()"><icon name="user-add" />{{ t('servers.InviteUser') }}</btn>
    </form>
    <p v-if="ownEnd && server.hasScope('server.users.create')" class="access-own text-subtle" v-text="t('servers.Access.YoursEnds', { when: relative(ownEnd) })" />

    <ul v-if="users === null" class="item-list" aria-busy="true">
      <li v-for="i in 2" :key="i" class="item-row"><span class="skeleton" style="width: 40%" /></li>
    </ul>
    <div v-else-if="users.length === 0" class="empty-state no-users">
      <icon name="users" />
      <p v-text="t('servers.NoUsers')" />
    </div>
    <ul v-else class="item-list user-list">
      <li v-for="user in users" :key="user.email" :class="['user', user.open ? 'open' : 'closed']">
        <button type="button" class="item-row user-toggle" :aria-expanded="!!user.open" @click="user.open = !user.open">
          <user-avatar :name="user.username || user.email" :email="user.email" :avatar="user.avatar" :size="28" />
          <span class="item-text">
            <span class="item-title truncate" v-text="user.username || user.email" />
            <span class="item-sub text-subtle truncate" v-text="user.email" />
          </span>
          <span v-if="user.expiresAt" :class="['badge', endsSoon(user.expiresAt) ? 'badge-warning' : '']" :title="absolute(user.expiresAt)">
            <icon name="step-wait" />{{ t('servers.Access.Ends', { when: relative(user.expiresAt) }) }}
          </span>
          <span class="badge" v-text="t('servers.PermissionCount', { n: grantedCount(user) }, grantedCount(user))" />
          <icon :name="user.open ? 'up' : 'down'" class="chevron" />
        </button>
        <div v-if="user.open" class="user-permissions">
          <div class="user-access">
            <span class="user-access-text">
              <icon name="step-wait" />
              <template v-if="user.expiresAt">{{ t('servers.Access.EndsAt', { when: relative(user.expiresAt), date: absolute(user.expiresAt) }) }}</template>
              <template v-else>{{ t('servers.Access.Permanent') }}</template>
            </span>
            <template v-if="server.hasScope('server.users.edit') && !user.accessEdit">
              <btn variant="text" @click="editAccess(user)">{{ t('servers.Access.Change') }}</btn>
            </template>
          </div>
          <form v-if="user.accessEdit" class="inline-form access-edit" @submit.prevent="saveAccess(user, endOf(user.accessEdit.choice, user.accessEdit.until))">
            <dropdown v-model="user.accessEdit.choice" class="access-choice" :options="choiceOptions" label-prop="label" :label="t('servers.Access.Label')" />
            <text-field v-if="user.accessEdit.choice === 'custom'" v-model="user.accessEdit.until" class="access-until" type="datetime-local" :label="t('servers.Access.Until')" />
            <btn @click="user.accessEdit = null">{{ t('servers.Access.Cancel') }}</btn>
            <btn color="primary" @click="saveAccess(user, endOf(user.accessEdit.choice, user.accessEdit.until))">{{ t('servers.Access.Save') }}</btn>
          </form>
          <div class="permission-grid">
            <toggle
              v-for="perm in perms"
              :key="perm.name"
              v-model="user.scopes[perm.name]"
              :disabled="permissionDisabled(perm.name)"
              :label="perm.label"
              :hint="perm.hint"
              @update:modelValue="updatePerms(user)"
            />
          </div>
          <div v-if="server.hasScope('server.users.delete')" class="form-actions">
            <btn color="error" @click="deleteUser(user)"><icon name="remove" />{{ t('users.Delete') }}</btn>
          </div>
        </div>
      </li>
    </ul>
  </section>
</template>
