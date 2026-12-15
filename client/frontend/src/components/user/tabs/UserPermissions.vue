<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { groupGlobalScopes, scopeKey } from '@/utils/users'

// Roles applied to the user, then the upstream global permission editor
// (all global scopes the panel knows, grouped).
const props = defineProps({
  user: { type: Object, required: true },
  isSelf: { type: Boolean, default: false }
})
const emit = defineEmits(['changed'])
const { t, te } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')

// used when GET /api/scopes is unavailable
const FALLBACK_SCOPES = [
  'admin', 'login', 'self.edit', 'self.clients', 'settings.edit', 'server.create',
  'nodes.view', 'nodes.create', 'nodes.edit', 'nodes.deploy', 'nodes.delete',
  'users.info.search', 'users.info.view', 'users.info.edit', 'users.perms.view', 'users.perms.edit',
  'templates.view', 'templates.local.edit', 'templates.repo.create', 'templates.repo.delete'
]

const canEdit = api.auth.hasScope('users.perms.edit')
const canViewRoles = api.auth.hasScope('users.roles.view')

const permissions = ref([])
const saved = ref([])
const groups = ref(groupGlobalScopes(FALLBACK_SCOPES))
const loading = ref(true)
const saving = ref(false)
const roles = ref([])
const applyRole = ref('')
const applyMode = ref('merge')

const dirty = computed(() => {
  if (permissions.value.length !== saved.value.length) return true
  const s = new Set(saved.value)
  return permissions.value.some(p => !s.has(p))
})

const assigned = computed(() => props.user.roles || [])
const assignable = computed(() => {
  const ids = new Set(assigned.value.map(r => r.id))
  return roles.value.filter(r => !ids.has(r.id))
})

function roleFor(id) {
  return roles.value.find(r => r.id === id)
}

function scopeLabel(scope) {
  const key = 'scopes.name.' + scopeKey(scope)
  return te(key) ? t(key) : scope
}

function scopeHint(scope) {
  const key = 'scopes.hint.' + scopeKey(scope)
  return te(key) ? t(key) : undefined
}

function groupHeading(key) {
  const map = {
    servers: 'servers.Servers',
    nodes: 'nodes.Nodes',
    users: 'users.Users',
    templates: 'templates.Templates'
  }
  if (map[key]) return t(map[key])
  const k = 'users.permissions.group.' + key
  return te(k) ? t(k) : key
}

function permissionDisabled(scope) {
  if (!canEdit) return true
  if (scope === 'admin') return !api.auth.hasScope('admin')
  if (permissions.value.includes('admin')) return true
  return !api.auth.hasScope(scope)
}

function togglePermission(scope) {
  if (permissions.value.includes(scope)) permissions.value = permissions.value.filter(e => e !== scope)
  else permissions.value = [...permissions.value, scope]
}

async function loadPermissions() {
  const scopes = await api.user.getPermissions(props.user.id)
  permissions.value = [...(scopes || [])]
  saved.value = [...(scopes || [])]
}

async function save() {
  if (saving.value) return
  saving.value = true
  try {
    await api.user.updatePermissions(props.user.id, { scopes: permissions.value })
    saved.value = [...permissions.value]
    toast.success(t('users.UpdateSuccess'))
    emit('changed')
  } finally {
    saving.value = false
  }
}

async function doApply() {
  const id = Number(applyRole.value)
  await api.user.applyRoles(props.user.id, [id], applyMode.value)
  toast.success(t('users.roles.Applied', { name: (roleFor(id) || {}).name || '' }))
  applyRole.value = ''
  await loadPermissions()
  emit('changed')
}

function apply() {
  if (!applyRole.value) return
  if (applyMode.value === 'replace') {
    events.emit(
      'confirm',
      { title: t('users.roles.ReplaceConfirm', { name: props.user.username }), body: t('users.roles.modeHint.replace') },
      { text: t('users.roles.Apply'), icon: 'apply', color: 'error', action: doApply },
      { color: 'neutral' }
    )
  } else {
    doApply()
  }
}

function removeRole(role) {
  events.emit(
    'confirm',
    { title: t('users.roles.RemoveConfirm', { role: role.name, name: props.user.username }), body: t('users.roles.RemoveBody') },
    {
      text: t('users.roles.Remove'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.user.removeRole(props.user.id, role.id)
        toast.success(t('users.roles.Removed', { name: role.name }))
        await loadPermissions()
        emit('changed')
      }
    },
    { color: 'neutral' }
  )
}

onMounted(async () => {
  try {
    const [, scopes] = await Promise.all([
      loadPermissions(),
      api.role.listScopes().catch(() => null)
    ])
    if (scopes && scopes.length) groups.value = groupGlobalScopes(scopes)
    if (canViewRoles) roles.value = await api.role.list().catch(() => [])
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="stack-sections">
    <section v-if="canViewRoles" class="card">
      <div class="card-header">
        <h2 class="card-title" v-text="t('users.roles.Roles')" />
        <router-link class="card-link" :to="{ name: 'RoleList' }">{{ t('users.roles.Manage') }}</router-link>
      </div>
      <ul v-if="assigned.length" class="row-list">
        <li v-for="r in assigned" :key="r.id" class="row-item">
          <div class="row-main">
            <span class="row-title truncate" v-text="r.name" />
            <span class="row-sub truncate" v-text="(roleFor(r.id) || {}).description || t('users.roles.ScopeCount', { n: ((roleFor(r.id) || {}).scopes || []).length }, ((roleFor(r.id) || {}).scopes || []).length)" />
          </div>
          <btn v-if="canEdit" variant="text" class="row-action" @click="removeRole(r)">{{ t('users.roles.Remove') }}</btn>
        </li>
      </ul>
      <p v-else class="card-empty" v-text="t('users.roles.NoneAssigned')" />
      <div v-if="canEdit && roles.length" class="apply-row">
        <label class="select-input">
          <span class="sr-only" v-text="t('users.roles.Choose')" />
          <select v-model="applyRole">
            <option value="" v-text="t('users.roles.Choose')" />
            <option v-for="r in assignable" :key="r.id" :value="String(r.id)" v-text="r.name" />
          </select>
        </label>
        <div class="segmented" role="radiogroup" :aria-label="t('users.roles.Mode')">
          <button v-for="m in ['merge', 'replace']" :key="m" type="button" role="radio" :aria-checked="applyMode === m" :class="['segment', applyMode === m ? 'active' : '']" @click="applyMode = m" v-text="t('users.roles.mode.' + m)" />
        </div>
        <btn :disabled="!applyRole" @click="apply()"><icon name="apply" />{{ t('users.roles.Apply') }}</btn>
      </div>
      <p v-if="canEdit && roles.length" class="field-hint" v-text="t('users.roles.modeHint.' + applyMode)" />
    </section>

    <section class="card permissions">
      <div class="card-header">
        <h2 class="card-title" v-text="t('users.Permissions')" />
        <span v-if="dirty" class="badge badge-dot badge-warning" v-text="t('users.permissions.Unsaved')" />
      </div>
      <p v-if="isSelf && canEdit" class="card-note" v-text="t('users.permissions.SelfNote')" />
      <div v-if="loading" class="permission-groups" aria-busy="true">
        <div v-for="i in 4" :key="i" class="permission-group">
          <span v-for="j in 4" :key="j" class="skeleton" style="display: block; width: 60%; margin: 10px 0" />
        </div>
      </div>
      <div v-else class="permission-groups">
        <div v-for="g in groups.filter(x => x.key === 'general')" :key="g.key" class="permission-group is-general">
          <h3 class="permission-group-title" v-text="t('users.permissions.group.general')" />
          <toggle
            v-for="scope in g.scopes"
            :key="scope"
            :model-value="permissions.includes(scope)"
            :disabled="permissionDisabled(scope)"
            :label="scopeLabel(scope)"
            :hint="scopeHint(scope)"
            @update:modelValue="togglePermission(scope)"
          />
        </div>
        <div class="permission-columns">
          <details v-for="g in groups.filter(x => x.key !== 'general')" :key="g.key" class="permission-group">
            <summary>
              {{ groupHeading(g.key) }}
              <span>{{ g.scopes.filter(scope => permissions.includes(scope)).length }} / {{ g.scopes.length }}</span>
            </summary>
            <toggle
              v-for="scope in g.scopes"
              :key="scope"
              :model-value="permissions.includes(scope)"
              :disabled="permissionDisabled(scope)"
              :label="scopeLabel(scope)"
              :hint="scopeHint(scope)"
              @update:modelValue="togglePermission(scope)"
            />
          </details>
        </div>
      </div>
      <div v-if="canEdit && (dirty || saving)" class="form-actions">
        <btn color="primary" :disabled="!dirty || saving" @click="save()"><icon name="save" />{{ t('users.UpdatePermissions') }}</btn>
        <btn v-if="dirty" variant="text" @click="permissions = [...saved]">{{ t('common.Discard') }}</btn>
      </div>
    </section>
  </div>
</template>
