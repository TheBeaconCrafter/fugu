<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'

const { t, te, locale } = useI18n()
const toast = inject('toast')

const users = ref(null)
const newEmail = ref('')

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

async function sendInvite() {
  if (!newEmail.value) return
  const newUser = { email: newEmail.value }
  await props.server.updateUser(newUser)
  newEmail.value = ''
  toast.success(t('users.UserInvited'))
  loadUsers()
}

function grantedCount(user) {
  return Object.values(user.scopes).filter(Boolean).length
}

async function updatePerms(user) {
  const scopes = Object.keys(user.scopes).filter(p => user.scopes[p])
  const update = { ...user, scopes }
  await props.server.updateUser(update)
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
      <btn color="primary" :disabled="!newEmail" @click="sendInvite()"><icon name="user-add" />{{ t('servers.InviteUser') }}</btn>
    </form>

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
          <span class="badge" v-text="t('servers.PermissionCount', { n: grantedCount(user) }, grantedCount(user))" />
          <icon :name="user.open ? 'up' : 'down'" class="chevron" />
        </button>
        <div v-if="user.open" class="user-permissions">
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
