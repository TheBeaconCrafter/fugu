<script setup>
import { ref, computed, watch, inject, onMounted, onUnmounted } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Pager from '@/components/ui/Pager.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import UserStatusBadge from '@/components/user/UserStatusBadge.vue'
import BulkActionDialog from '@/components/user/BulkActionDialog.vue'
import InviteDialog from '@/components/user/InviteDialog.vue'
import { debounce } from '@/utils/timing'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import {
  LAST_LOGIN_FILTERS,
  USER_STATUSES,
  activeFilterCount,
  allowedBulkActions,
  nextSort,
  userFiltersFromQuery,
  userFiltersToParams,
  userFiltersToQuery
} from '@/utils/users'

const api = inject('api')
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()

const filters = computed(() => userFiltersFromQuery(route.query))
const users = ref([])
const paging = ref({})
const loading = ref(true)
const loadError = ref(false)
const roles = ref([])
const selfId = ref(null)
const selected = ref(new Map()) // id -> user, kept across pages
const bulkAction = ref(null)
const showInvite = ref(false)
const filtersOpen = ref(false)
const now = ref(Date.now())
const searchText = ref(filters.value.q)
let requestId = 0

const canRoles = api.auth.hasScope('users.roles.view')
const canSecurityView = api.auth.hasScope('users.perms.view')
const canInvite = api.auth.hasScope('users.info.edit') && api.auth.hasScope('users.security.edit')
const bulkActions = allowedBulkActions(s => api.auth.hasScope(s))
const canSelect = bulkActions.length > 0

const filterCount = computed(() => activeFilterCount(filters.value))
const hasQueryOrFilters = computed(() => filterCount.value > 0 || !!filters.value.q)

function setFilters(patch, resetPage = true) {
  const next = { ...filters.value, ...patch }
  if (resetPage && !('page' in patch)) next.page = 1
  router.replace({ query: userFiltersToQuery(next) })
}

function clearFilters() {
  searchText.value = ''
  router.replace({ query: {} })
}

async function load() {
  const id = ++requestId
  loading.value = true
  loadError.value = false
  try {
    const data = await api.user.searchDetails(userFiltersToParams(filters.value))
    if (id !== requestId) return
    users.value = data.users || []
    paging.value = data.paging || {}
    now.value = Date.now()
    // a page past the end (after deleting users): go to the last page
    const total = paging.value.total || 0
    if (users.value.length === 0 && total > 0 && filters.value.page > 1) {
      setFilters({ page: Math.max(1, Math.ceil(total / filters.value.limit)) }, false)
    }
  } catch (e) {
    if (id === requestId) loadError.value = true
  } finally {
    if (id === requestId) loading.value = false
  }
}

const pushSearch = debounce(q => setFilters({ q: q.trim() }), 300)
watch(searchText, q => pushSearch(q))

watch(() => route.query, () => {
  if (route.name !== 'UserList') return
  if (searchText.value.trim() !== filters.value.q) searchText.value = filters.value.q
  load()
})

function sortBy(column) {
  setFilters(nextSort(filters.value, column), false)
}

function ariaSort(column) {
  if (filters.value.sort !== column) return 'none'
  return filters.value.order === 'asc' ? 'ascending' : 'descending'
}

// --- selection -------------------------------------------------------------

const pageAllSelected = computed(() => users.value.length > 0 && users.value.every(u => selected.value.has(u.id)))
const pageSomeSelected = computed(() => users.value.some(u => selected.value.has(u.id)))

function toggle(user) {
  const m = new Map(selected.value)
  if (m.has(user.id)) m.delete(user.id)
  else m.set(user.id, user)
  selected.value = m
}

function togglePage() {
  const m = new Map(selected.value)
  if (pageAllSelected.value) users.value.forEach(u => m.delete(u.id))
  else users.value.forEach(u => m.set(u.id, u))
  selected.value = m
}

function clearSelection() {
  selected.value = new Map()
}

const selectedUsers = computed(() => [...selected.value.values()])

function onBulkDone(result) {
  // keep the ones that failed selected so they can be looked at
  const failed = new Set((result.results || []).filter(r => !r.ok).map(r => r.id))
  const m = new Map()
  for (const [id, u] of selected.value) if (failed.has(id)) m.set(id, u)
  selected.value = m
  load()
}

function onBulkSelect(e) {
  const action = e.target.value
  e.target.value = ''
  if (action) bulkAction.value = action
}

// --- cells -----------------------------------------------------------------

function roleText(user) {
  return (user.roles || []).map(r => r.name).join(', ')
}

function relative(date) {
  return formatRelativeTime(date, locale.value, now.value)
}

function onInvited(id) {
  showInvite.value = false
  load()
  if (id) router.push({ name: 'UserView', params: { id } })
}

function focusFirst() {
  const el = document.querySelector('.user-table .user-name')
  if (el) el.focus()
}

function handleKey(e) {
  if (e.key === 'Escape' && selected.value.size > 0 && !bulkAction.value && !showInvite.value) clearSelection()
}

onMounted(async () => {
  window.addEventListener('keydown', handleKey)
  load()
  api.self.get().then(u => { selfId.value = u.id }).catch(() => {})
  if (canRoles) {
    try {
      roles.value = await api.role.list()
    } catch {
      roles.value = []
    }
  }
})

onUnmounted(() => {
  pushSearch.cancel()
  window.removeEventListener('keydown', handleKey)
})
</script>

<template>
  <div class="page userlist-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('users.Users')" />
        <p class="page-description" v-text="t('users.ListDescription')" />
      </div>
      <div class="page-actions">
        <btn v-if="canRoles" :aria-label="t('users.roles.Roles')" @click="router.push({ name: 'RoleList' })"><icon name="roles" /><span class="hide-sm">{{ t('users.roles.Roles') }}</span></btn>
        <btn v-if="canInvite" :aria-label="t('users.invite.Invite')" @click="showInvite = true"><icon name="invite" /><span class="hide-sm">{{ t('users.invite.Invite') }}</span></btn>
        <btn v-if="$api.auth.hasScope('users.info.edit')" v-hotkey="'c'" color="primary" @click="router.push({ name: 'UserCreate' })"><icon name="user-add" /><span>{{ t('users.Add') }}</span></btn>
      </div>
    </div>

    <div class="list-toolbar user-toolbar" role="search">
      <label class="search-input">
        <icon :name="loading && searchText ? 'loading' : 'search'" :spin="loading && !!searchText" />
        <span class="sr-only" v-text="t('users.SearchPlaceholder')" />
        <input v-model="searchText" type="search" :placeholder="t('users.SearchPlaceholder')" @keydown.escape="searchText = ''" />
      </label>
      <button type="button" :class="['button', 'neutral', 'filters-toggle', filtersOpen ? 'is-open' : '']" :aria-expanded="filtersOpen" @click="filtersOpen = !filtersOpen">
        <icon name="filter" />{{ t('users.Filters') }}<span v-if="filterCount" class="segment-count" v-text="filterCount" />
      </button>
      <div :class="['user-filters', filtersOpen ? 'is-open' : '']">
        <label class="select-input">
          <span class="select-label" v-text="t('users.filter.Status')" />
          <select :value="filters.status" @change="setFilters({ status: $event.target.value })">
            <option value="" v-text="t('users.filter.Any')" />
            <option v-for="s in USER_STATUSES" :key="s" :value="s" v-text="t('users.status.' + s)" />
          </select>
        </label>
        <label v-if="canRoles" class="select-input">
          <span class="select-label" v-text="t('users.filter.Role')" />
          <select :value="filters.role" @change="setFilters({ role: $event.target.value })">
            <option value="" v-text="t('users.filter.Any')" />
            <option v-for="r in roles" :key="r.id" :value="String(r.id)" v-text="r.name" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.filter.Admin')" />
          <select :value="filters.admin" @change="setFilters({ admin: $event.target.value })">
            <option value="" v-text="t('users.filter.Any')" />
            <option value="true" v-text="t('users.filter.AdminsOnly')" />
            <option value="false" v-text="t('users.filter.NonAdmins')" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.filter.LastLogin')" />
          <select :value="filters.lastLogin" @change="setFilters({ lastLogin: $event.target.value })">
            <option v-for="l in LAST_LOGIN_FILTERS" :key="l" :value="l" v-text="t('users.filter.lastLogin.' + l)" />
          </select>
        </label>
        <btn v-if="hasQueryOrFilters" variant="text" @click="clearFilters()"><icon name="close" />{{ t('users.ClearFilters') }}</btn>
      </div>
    </div>

    <div class="card table-card">
      <table v-hotkey="'l'" class="data-table user-table" @hotkey="focusFirst()">
        <thead>
          <tr>
            <th v-if="canSelect" scope="col" class="select-col">
              <input
                type="checkbox"
                class="row-check"
                :checked="pageAllSelected"
                :indeterminate.prop="pageSomeSelected && !pageAllSelected"
                :disabled="users.length === 0"
                :aria-label="t('users.bulk.SelectPage')"
                @change="togglePage()"
              />
            </th>
            <th scope="col" :aria-sort="ariaSort('username')"><button type="button" :class="['sort-button', filters.sort === 'username' ? 'is-sorted' : '']" @click="sortBy('username')">{{ t('users.Username') }}<icon v-if="filters.sort === 'username'" :name="filters.order === 'asc' ? 'sort-asc' : 'sort-desc'" /></button></th>
            <th scope="col" class="status-col" :aria-sort="ariaSort('status')"><button type="button" :class="['sort-button', filters.sort === 'status' ? 'is-sorted' : '']" @click="sortBy('status')">{{ t('users.filter.Status') }}<icon v-if="filters.sort === 'status'" :name="filters.order === 'asc' ? 'sort-asc' : 'sort-desc'" /></button></th>
            <th scope="col" class="roles-col hide-sm" v-text="t('users.roles.Roles')" />
            <th v-if="canSecurityView" scope="col" class="otp-cell hide-md" v-text="t('users.OtpAbreviated')" />
            <th scope="col" class="date-col hide-sm" :aria-sort="ariaSort('lastLogin')"><button type="button" :class="['sort-button', filters.sort === 'lastLogin' ? 'is-sorted' : '']" @click="sortBy('lastLogin')">{{ t('users.LastLogin') }}<icon v-if="filters.sort === 'lastLogin'" :name="filters.order === 'asc' ? 'sort-asc' : 'sort-desc'" /></button></th>
            <th scope="col" class="date-col hide-md" :aria-sort="ariaSort('createdAt')"><button type="button" :class="['sort-button', filters.sort === 'createdAt' ? 'is-sorted' : '']" @click="sortBy('createdAt')">{{ t('users.Created') }}<icon v-if="filters.sort === 'createdAt'" :name="filters.order === 'asc' ? 'sort-asc' : 'sort-desc'" /></button></th>
            <th scope="col" class="chevron-col"><span class="sr-only" v-text="t('users.Edit')" /></th>
          </tr>
        </thead>
        <tbody v-if="loading && users.length === 0 && !loadError" aria-busy="true">
          <tr v-for="i in 6" :key="i">
            <td v-if="canSelect" class="select-col" />
            <td class="user-name-cell">
              <div class="user-ident">
                <span class="skeleton" style="width: 2rem; height: 2rem; border-radius: 50%; flex: none" />
                <div class="user-ident-text"><span class="skeleton" style="width: 8rem" /><span class="skeleton" style="width: 12rem; height: 0.625rem; margin-top: 6px" /></div>
              </div>
            </td>
            <td class="status-col"><span class="skeleton" style="width: 4rem" /></td>
            <td class="roles-col hide-sm"><span class="skeleton" style="width: 5rem" /></td>
            <td v-if="canSecurityView" class="otp-cell hide-md"><span class="skeleton" style="width: 2rem" /></td>
            <td class="date-col hide-sm"><span class="skeleton" style="width: 5rem" /></td>
            <td class="date-col hide-md"><span class="skeleton" style="width: 5rem" /></td>
            <td class="chevron-col" />
          </tr>
        </tbody>
        <tbody v-else-if="loadError">
          <tr class="empty-row">
            <td colspan="8">
              <span class="inline-error"><icon name="offline-alert" />{{ t('users.LoadError') }}</span>
              <btn variant="text" @click="load()">{{ t('users.Retry') }}</btn>
            </td>
          </tr>
        </tbody>
        <tbody v-else :class="{ 'is-refreshing': loading }">
          <tr v-for="user in users" :key="user.id" :class="['user-row', selected.has(user.id) ? 'is-selected' : '']">
            <td v-if="canSelect" class="select-col">
              <input type="checkbox" class="row-check above-link" :checked="selected.has(user.id)" :aria-label="t('users.bulk.SelectUser', { name: user.username })" @change="toggle(user)" />
            </td>
            <td class="user-name-cell">
              <div class="user-ident">
                <user-avatar :name="user.username" :email="user.email" :size="32" />
                <div class="user-ident-text">
                  <span class="user-name-line">
                    <router-link class="user-name stretched-link" :to="{ name: 'UserView', params: { id: user.id } }" :title="user.username">{{ user.username }}</router-link>
                    <span v-if="user.id === selfId" class="you-mark" v-text="t('users.You')" />
                  </span>
                  <span class="user-email" :title="user.email">{{ user.email }}</span>
                </div>
              </div>
            </td>
            <td class="status-col"><user-status-badge :user="user" /></td>
            <td class="roles-col hide-sm">
              <span class="roles-line">
                <span v-if="user.admin" class="badge badge-accent" v-text="t('users.AdminBadge')" />
                <span v-if="roleText(user)" class="truncate" :title="roleText(user)" v-text="roleText(user)" />
                <span v-else-if="!user.admin" class="text-subtle">–</span>
              </span>
            </td>
            <td v-if="canSecurityView" class="otp-cell hide-md">
              <span v-if="user.otpActive || user.passkeyCount > 0" class="value" v-text="user.otpActive ? t('users.OtpOn') : t('users.PasskeyOnly')" />
              <span v-else class="text-subtle" v-text="t('users.OtpOff')" />
            </td>
            <td class="date-col hide-sm">
              <template v-if="user.lastLoginAt">
                <span class="value" :title="formatDateTime(user.lastLoginAt, locale)" v-text="relative(user.lastLoginAt)" />
                <span v-if="user.lastLoginIp" class="cell-sub" v-text="user.lastLoginIp" />
              </template>
              <span v-else class="text-subtle" v-text="t('users.NeverLoggedIn')" />
            </td>
            <td class="date-col hide-md">
              <span class="value" :title="formatDateTime(user.createdAt, locale)" v-text="user.createdAt ? relative(user.createdAt) : '–'" />
            </td>
            <td class="chevron-col"><icon name="chevron-right" /></td>
          </tr>
          <tr v-if="users.length === 0" class="empty-row">
            <td colspan="8">
              <span v-text="hasQueryOrFilters ? t('users.NoMatches') : t('common.NoResults')" />
              <btn v-if="hasQueryOrFilters" variant="text" @click="clearFilters()">{{ t('users.ClearFilters') }}</btn>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <pager
      v-if="!loadError && (paging.total || 0) > 0"
      :paging="paging"
      :shown="users.length"
      :limit="filters.limit"
      @update:page="setFilters({ page: $event }, false)"
      @update:limit="setFilters({ limit: $event })"
    />

    <div v-if="selected.size > 0" class="bulk-bar" role="region" :aria-label="t('users.bulk.Label')">
      <span class="bulk-count" v-text="t('users.bulk.Selected', { n: selected.size }, selected.size)" />
      <div class="bulk-actions">
        <btn
          v-for="a in bulkActions"
          :key="a.action"
          :color="a.action === 'delete' ? 'error' : 'neutral'"
          class="bulk-action"
          @click="bulkAction = a.action"
        >{{ t('users.bulk.action.' + a.action) }}</btn>
      </div>
      <label class="select-input bulk-select">
        <span class="sr-only" v-text="t('users.bulk.Choose')" />
        <select @change="onBulkSelect">
          <option value="" v-text="t('users.bulk.Choose')" />
          <option v-for="a in bulkActions" :key="a.action" :value="a.action" v-text="t('users.bulk.action.' + a.action)" />
        </select>
      </label>
      <btn variant="icon" :tooltip="t('users.bulk.Clear')" :aria-label="t('users.bulk.Clear')" @click="clearSelection()"><icon name="close" /></btn>
    </div>

    <bulk-action-dialog
      v-if="bulkAction"
      :action="bulkAction"
      :users="selectedUsers"
      :roles="roles"
      :self-id="selfId"
      @close="bulkAction = null"
      @done="onBulkDone"
    />
    <invite-dialog v-if="showInvite" :roles="roles" @close="showInvite = false" @invited="onInvited" />
  </div>
</template>
