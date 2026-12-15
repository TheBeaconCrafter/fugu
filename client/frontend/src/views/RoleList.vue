<script setup>
import { ref, computed, inject, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { formatCount } from '@/utils/format'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { groupGlobalScopes, scopeKey } from '@/utils/users'

// Permission roles: named sets of global scopes. A list on the left, the
// selected role's editor on the right (one at a time on phones). The
// selection lives in the query (?role=<id> or ?role=new).
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const pageTitle = inject('pageTitle', null)
const { t, te, locale } = useI18n()
const n = v => formatCount(v, locale.value)
const route = useRoute()
const router = useRouter()

const canEdit = api.auth.hasScope('users.roles.edit')
const roles = ref([])
const groups = ref([])
const loading = ref(true)
const loadError = ref(false)
const saving = ref(false)

const form = ref({ name: '', description: '', scopes: [] })
const nameError = ref('')

const selectedKey = computed(() => {
  const r = route.query.role
  return typeof r === 'string' ? r : ''
})
const isNew = computed(() => selectedKey.value === 'new')
const selected = computed(() => roles.value.find(r => String(r.id) === selectedKey.value) || null)
const editorOpen = computed(() => isNew.value || !!selected.value)

const dirty = computed(() => {
  const base = selected.value || { name: '', description: '', scopes: [] }
  if (form.value.name !== base.name || (form.value.description || '') !== (base.description || '')) return true
  const a = new Set(base.scopes || [])
  return form.value.scopes.length !== a.size || form.value.scopes.some(s => !a.has(s))
})

function select(key) {
  router.replace({ query: key ? { role: String(key) } : {} })
}

function resetForm() {
  const r = selected.value
  form.value = r
    ? { name: r.name, description: r.description || '', scopes: [...(r.scopes || [])] }
    : { name: '', description: '', scopes: [] }
  nameError.value = ''
}

watch([selectedKey, roles], resetForm)

async function load() {
  loading.value = true
  loadError.value = false
  try {
    const [list, scopes] = await Promise.all([api.role.list(), api.role.listScopes().catch(() => [])])
    roles.value = (list || []).slice().sort((a, b) => a.name.localeCompare(b.name))
    groups.value = groupGlobalScopes(scopes)
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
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
  const map = { servers: 'servers.Servers', nodes: 'nodes.Nodes', users: 'users.Users', templates: 'templates.Templates' }
  if (map[key]) return t(map[key])
  const k = 'users.permissions.group.' + key
  return te(k) ? t(k) : key
}

function scopeDisabled(scope) {
  if (!canEdit) return true
  if (api.auth.hasScope('admin')) return false
  return !api.auth.hasScope(scope)
}

function toggleScope(scope) {
  const s = form.value.scopes
  form.value.scopes = s.includes(scope) ? s.filter(x => x !== scope) : [...s, scope]
}

async function save() {
  const name = form.value.name.trim()
  if (!name || name.length > 100) {
    nameError.value = t('users.roles.NameRule')
    return
  }
  saving.value = true
  try {
    let role
    if (isNew.value) role = await api.role.create(name, form.value.description.trim(), form.value.scopes)
    else role = await api.role.update(selected.value.id, name, form.value.description.trim(), form.value.scopes)
    toast.success(t('users.roles.Saved', { name }))
    await load()
    select(role && role.id ? role.id : '')
  } finally {
    saving.value = false
  }
}

function remove() {
  const r = selected.value
  if (!r) return
  events.emit(
    'confirm',
    { title: t('users.roles.DeleteConfirm', { name: r.name }), body: t('users.roles.DeleteBody', { n: r.userCount || 0 }, r.userCount || 0) },
    {
      text: t('users.roles.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.role.delete(r.id)
        toast.success(t('users.roles.Deleted', { name: r.name }))
        select('')
        load()
      }
    },
    { color: 'neutral' }
  )
}

onMounted(() => {
  if (pageTitle) pageTitle.value = t('users.roles.Roles')
  load()
})
</script>

<template>
  <div :class="['page', 'roles-page', editorOpen ? 'has-editor' : '']">
    <router-link class="page-back" :to="{ name: 'UserList' }"><icon name="back" />{{ t('users.Users') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('users.roles.Roles')" />
        <p class="page-description" v-text="t('users.roles.Description')" />
      </div>
      <div v-if="canEdit" class="page-actions">
        <btn color="primary" @click="select('new')"><icon name="plus" />{{ t('users.roles.New') }}</btn>
      </div>
    </div>

    <div class="roles-columns">
      <section class="card table-card roles-list">
        <table class="data-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('common.Name')" />
              <th scope="col" class="num" v-text="t('users.roles.Scopes')" />
              <th scope="col" class="num" v-text="t('users.Users')" />
            </tr>
          </thead>
          <tbody v-if="loading && roles.length === 0" aria-busy="true">
            <tr v-for="i in 3" :key="i"><td colspan="3"><span class="skeleton" style="width: 50%" /></td></tr>
          </tbody>
          <tbody v-else-if="loadError">
            <tr class="empty-row">
              <td colspan="3">
                <span class="inline-error"><icon name="offline-alert" />{{ t('users.roles.LoadError') }}</span>
                <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
              </td>
            </tr>
          </tbody>
          <tbody v-else>
            <tr v-for="r in roles" :key="r.id" :class="['role-row', String(r.id) === selectedKey ? 'is-selected' : '']">
              <td class="name-cell">
                <a href="#" class="stretched-link truncate" :aria-current="String(r.id) === selectedKey ? 'true' : undefined" @click.prevent="select(r.id)" v-text="r.name" />
                <span class="cell-sub truncate" v-text="r.description || '–'" />
              </td>
              <td class="num"><span class="value" v-text="n((r.scopes || []).length)" /></td>
              <td class="num">
                <router-link v-if="r.userCount" class="value above-link" :to="{ name: 'UserList', query: { role: String(r.id) } }" v-text="n(r.userCount)" />
                <span v-else class="value" v-text="n(0)" />
              </td>
            </tr>
            <tr v-if="roles.length === 0" class="empty-row">
              <td colspan="3">
                <span v-text="t('users.roles.NoRoles')" />
                <btn v-if="canEdit" variant="text" @click="select('new')">{{ t('users.roles.New') }}</btn>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <section v-if="editorOpen" class="card role-editor">
        <div class="card-header">
          <btn variant="icon" class="show-sm-only" :aria-label="t('common.Back')" @click="select('')"><icon name="back" /></btn>
          <h2 class="card-title truncate" v-text="isNew ? t('users.roles.New') : selected.name" />
          <span v-if="selected && selected.userCount" class="card-subtitle" v-text="t('users.roles.UsedBy', { n: selected.userCount }, selected.userCount)" />
        </div>
        <form @submit.prevent="save()">
          <text-field v-model="form.name" :label="t('common.Name')" :error="nameError" :disabled="!canEdit" @blur="nameError = ''" />
          <text-field v-model="form.description" :label="t('common.Description')" :disabled="!canEdit" />
          <p v-if="!isNew" class="card-note" v-text="t('users.roles.EditNote')" />
          <div class="permission-groups role-scopes">
            <div v-for="g in groups.filter(x => x.key === 'general')" :key="g.key" class="permission-group is-general">
              <h3 class="permission-group-title" v-text="t('users.permissions.group.general')" />
              <toggle
                v-for="scope in g.scopes"
                :key="scope"
                :model-value="form.scopes.includes(scope)"
                :disabled="scopeDisabled(scope)"
                :label="scopeLabel(scope)"
                :hint="scopeHint(scope)"
                @update:modelValue="toggleScope(scope)"
              />
            </div>
            <div class="permission-columns">
              <div v-for="g in groups.filter(x => x.key !== 'general')" :key="g.key" class="permission-group">
                <h3 class="permission-group-title" v-text="groupHeading(g.key)" />
                <toggle
                  v-for="scope in g.scopes"
                  :key="scope"
                  :model-value="form.scopes.includes(scope)"
                  :disabled="scopeDisabled(scope)"
                  :label="scopeLabel(scope)"
                  :hint="scopeHint(scope)"
                  @update:modelValue="toggleScope(scope)"
                />
              </div>
            </div>
          </div>
          <div v-if="canEdit" class="form-actions">
            <btn color="primary" :disabled="saving || !dirty || !form.name.trim()" @click="save()"><icon name="save" />{{ isNew ? t('users.roles.Create') : t('users.roles.Save') }}</btn>
            <btn v-if="dirty && !isNew" variant="text" @click="resetForm()">{{ t('common.Discard') }}</btn>
            <span class="toolbar-spacer" />
            <btn v-if="!isNew" color="error" variant="text" @click="remove()"><icon name="remove" />{{ t('users.roles.Delete') }}</btn>
          </div>
        </form>
      </section>
      <section v-else class="card role-placeholder hide-sm">
        <p class="card-empty" v-text="roles.length ? t('users.roles.PickOne') : t('users.roles.Explain')" />
      </section>
    </div>
  </div>
</template>
