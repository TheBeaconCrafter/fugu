<script setup>
import { ref, computed, watch, inject, onMounted, onUnmounted, nextTick } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import { normalizeQuery } from '@/utils/serverList'
import { debounce } from '@/utils/timing'

const api = inject('api')
const { t } = useI18n()
const router = useRouter()

const users = ref([])
const searchResults = ref(null)
const searching = ref(false)
const query = ref('')
const loading = ref(true)
const allUsersLoaded = ref(false)
const sentinel = ref(null)
const firstEntry = ref(null)
let lastPage = 0
let loadingPage = false
let observer = null
let searchId = 0

const showOtp = api.auth.hasScope('users.perms.view')

const visible = computed(() => {
  const q = normalizeQuery(query.value)
  if (!q) return users.value
  // instant local filter, merged with server side results once they arrive
  const local = users.value.filter(u => (u.username + ' ' + u.email).toLowerCase().indexOf(q) !== -1)
  if (!searchResults.value) return local
  const seen = new Set(local.map(u => u.id))
  return [...local, ...searchResults.value.filter(u => !seen.has(u.id))]
})

async function loadPage(page = 1) {
  if (loadingPage) return
  loadingPage = true
  try {
    const data = await api.user.list(page)
    users.value.push(...data.users)
    lastPage = data.paging.page
    allUsersLoaded.value = data.paging.page * data.paging.pageSize >= (data.paging.total || 0)
  } finally {
    loading.value = false
    loadingPage = false
    nextTick(maybeLoadMore)
  }
}

function maybeLoadMore() {
  if (allUsersLoaded.value || loadingPage || !sentinel.value) return
  if (sentinel.value.getBoundingClientRect().top < window.innerHeight + 200) loadPage(lastPage + 1)
}

const search = debounce(async (q) => {
  const id = ++searchId
  q = q.trim()
  if (!q || allUsersLoaded.value) {
    searchResults.value = null
    searching.value = false
    return
  }
  searching.value = true
  try {
    const [byName, byEmail] = await Promise.all([api.user.search(q, 50), api.user.searchEmail(q, 50)])
    if (id !== searchId) return
    const map = new Map()
    for (const u of [...(byName || []), ...(byEmail || [])]) map.set(u.id, u)
    searchResults.value = [...map.values()]
  } finally {
    if (id === searchId) searching.value = false
  }
}, 300)

watch(query, q => search(q))

function setFirstEntry(el) {
  if (!firstEntry.value) firstEntry.value = el
}

function focusList() {
  const el = firstEntry.value && (firstEntry.value.$el || firstEntry.value)
  if (el) el.focus()
}

onMounted(() => {
  loadPage()
  if ('IntersectionObserver' in window) {
    observer = new IntersectionObserver(entries => {
      if (entries.some(e => e.isIntersecting)) maybeLoadMore()
    }, { rootMargin: '200px' })
    watch(sentinel, (el, old) => {
      if (old) observer.unobserve(old)
      if (el) observer.observe(el)
    }, { immediate: true })
  } else {
    window.addEventListener('scroll', maybeLoadMore, { passive: true })
  }
})

onUnmounted(() => {
  search.cancel()
  if (observer) observer.disconnect()
  window.removeEventListener('scroll', maybeLoadMore)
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
        <btn v-if="$api.auth.hasScope('users.info.edit')" v-hotkey="'c'" color="primary" @click="router.push({ name: 'UserCreate' })"><icon name="user-add" />{{ t('users.Add') }}</btn>
      </div>
    </div>

    <div class="list-toolbar" role="search">
      <label class="search-input">
        <icon :name="searching ? 'loading' : 'search'" :spin="searching" />
        <span class="sr-only" v-text="t('users.SearchPlaceholder')" />
        <input v-model="query" type="search" :placeholder="t('users.SearchPlaceholder')" @keydown.escape="query = ''" />
      </label>
    </div>

    <div class="card table-card">
      <table v-hotkey="'l'" class="data-table user-table" @hotkey="focusList()">
        <thead>
          <tr>
            <th scope="col" v-text="t('users.Username')" />
            <th v-if="showOtp" scope="col" class="otp-cell" v-text="t('users.OtpAbreviated')" />
            <th scope="col" class="chevron-col"><span class="sr-only" v-text="t('users.Edit')" /></th>
          </tr>
        </thead>
        <tbody v-if="loading" aria-busy="true">
          <tr v-for="i in 5" :key="i">
            <td class="user-name-cell">
              <div class="user-ident">
                <span class="skeleton" style="width: 2rem; height: 2rem; border-radius: 50%; flex: none" />
                <div class="user-ident-text"><span class="skeleton" style="width: 8rem" /><span class="skeleton" style="width: 12rem; height: 0.625rem; margin-top: 6px" /></div>
              </div>
            </td>
            <td v-if="showOtp" class="otp-cell"><span class="skeleton" style="width: 3rem" /></td>
            <td class="chevron-col" />
          </tr>
        </tbody>
        <tbody v-else>
          <tr v-for="user in visible" :key="user.id" class="user-row">
            <td class="user-name-cell">
              <div class="user-ident">
                <user-avatar :name="user.username" :email="user.email" :size="32" />
                <div class="user-ident-text">
                  <router-link :ref="setFirstEntry" class="user-name stretched-link" :to="{ name: 'UserView', params: { id: user.id } }" :title="user.username">{{ user.username }}</router-link>
                  <span class="user-email" :title="user.email">{{ user.email }}</span>
                </div>
              </div>
            </td>
            <td v-if="showOtp" class="otp-cell">
              <span v-if="user.otpActive" class="badge badge-dot badge-success" v-text="t('users.OtpOn')" />
              <span v-else class="text-subtle" v-text="t('users.OtpOff')" />
            </td>
            <td class="chevron-col"><icon name="chevron-right" /></td>
          </tr>
          <tr v-if="visible.length === 0" class="empty-row">
            <td :colspan="showOtp ? 3 : 2" v-text="t('common.NoResults')" />
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="!allUsersLoaded && !loading && !query" ref="sentinel" class="list-sentinel" aria-hidden="true">
      <span class="skeleton" />
    </div>
  </div>
</template>
