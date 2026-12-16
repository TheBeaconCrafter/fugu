<script setup>
import { ref, reactive, computed, inject, provide, watch, onMounted, onUnmounted, onUpdated } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Hotkeys from '@/components/ui/Hotkeys.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import Topbar from '@/components/ui/Topbar.vue'
import Sidebar from '@/components/ui/Sidebar.vue'
import { sidebarContextFor } from '@/utils/contextNav'

const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const { t } = useI18n()
const themeClasses = inject('themeClasses')
const sidebarClosedBelow = inject('sidebarClosedBelow')
const route = useRoute()
const router = useRouter()
const allowSidebar = ref(false)
const user = ref(undefined)
const sidebarClosed = ref(window.innerWidth < sidebarClosedBelow.value)
const ltr = inject('ltr')
const error = ref('')
const showError = ref(false)
const showHotkeys = ref(false)
const confirmOpen = ref(false)
const confirm = ref({})
const sidebarMini = ref(localStorage.getItem('sidebar.mini') === 'true')
// views may set this to name the current page in the topbar breadcrumb
// (e.g. inject('pageTitle').value = server.name), it resets on navigation
const pageTitle = ref('')
provide('pageTitle', pageTitle)
// the server that is open (ServerView sets it) and its run state, read by
// the contextual sidebar
// software: the server Software tab is shown (supported Minecraft server, set by serverTypes/generic.vue)
const shellServer = reactive({ server: null, status: null, software: false })
provide('shellServer', shellServer)
const preferences = inject('preferences')
// contextual sidebar: account and server pages swap the main navigation for
// their own sections; "classic" keeps the main navigation everywhere
const sidebarContext = computed(() => sidebarContextFor(route, preferences.state.sidebarMode))
// "Back" on the account navigation returns to the last page outside of it
const lastMainRoute = ref('/')
let lastWidth = window.innerWidth

const rootClasses = computed(() => [
  ...themeClasses.value,
  allowSidebar.value ? 'shell-has-sidebar' : 'shell-no-sidebar',
  allowSidebar.value && sidebarMini.value ? 'shell-sidebar-mini' : '',
  allowSidebar.value && !sidebarClosed.value ? 'shell-sidebar-open' : '',
  allowSidebar.value ? 'shell-ctx-' + sidebarContext.value : ''
])

function toggleMini() {
  sidebarMini.value = !sidebarMini.value
  localStorage.setItem('sidebar.mini', sidebarMini.value ? 'true' : 'false')
}

function onKeydown(e) {
  // close the mobile navigation drawer with escape
  if (e.key === 'Escape' && !sidebarClosed.value && window.innerWidth < sidebarClosedBelow.value) {
    sidebarClosed.value = true
  }
}

function showErrorDetails(e) {
  const getCircularReplacer = () => {
    const seen = new WeakSet()
    return (key, value) => {
      if (key === 'password') return '[password]'
      if (typeof value === 'string') {
        try {
          const json = JSON.parse(value)
          if (typeof json === 'object' && json !== null) {
            if (Object.keys(json).indexOf('password') !== -1) {
              json.password = '[password]'
            }
            return JSON.stringify(json)
          } else { return value }
        } catch { return value }
      }
      if (typeof value === 'object' && value !== null) {
        if (seen.has(value)) {
          return
        }
        seen.add(value)
      }
      return value
    }
  }

  let statusMessage = `${e.status} ${e.statusText}`
  switch (e.status) {
    case 401:
      statusMessage = 'Not logged in (401)'
      break
    case 403:
      statusMessage = 'Permission denied (403)'
      break
    case 404:
      statusMessage = 'Endpoint not found, is something blocking access to the API? (404)'
      break
    case 500:
      statusMessage = 'Server error (500)'
      break
    case 502:
      statusMessage = 'Bad Gateway, is PufferPanel running? (502)'
      break
  }

  let body = e.request.data
  if (body) {
    body = JSON.stringify(JSON.parse(body), getCircularReplacer(), 2)
  }

  error.value = `${statusMessage}

Endpoint: ${e.request.method} ${e.request.url}

${body ? 'Request Body: ' + body : ''}`
    .replace(/>/g, '&gt;')
    .replace(/</g, '&lt;')
    .replace(/ /g, '&nbsp;')
    .replace(/\n/g, '<br />')

  showError.value = true
}

api._errorHandler = e => {
  if ([409, 501].includes(e.status) && /\/api\/(network|restic)(?:\/|$)/.test(e.request?.url)) return
  // Fugu: the server Software tab shows its own conflicts (busy, plan changed); its status call only decides
  // whether the tab is shown and stays quiet
  if (e.status === 409 && /\/api\/servers\/[^/]+\/software(?:\/|$)/.test(e.request?.url)) return
  if (e.status !== 401 && /\/api\/servers\/[^/]+\/software\/status$/.test(e.request?.url)) return
  if (e.status === 401) {
    // session expired, save route and return to login
    sessionStorage.setItem('returnTo', JSON.stringify({
      name: route.name,
      params: route.params,
      hash: route.hash,
      query: route.query
    }))
    // make sure expired session is cleaned up properly
    api.auth.logout()
    toast.error(t('errors.ErrSessionTimedOut'))
    router.push({ name: 'Login' })
  } else if (e.code === 'ErrPasswordChangeRequired') {
    // an administrator requires a new password before anything else works
    if (route.name !== 'ForcePasswordChange') {
      sessionStorage.setItem('returnTo', JSON.stringify({ name: route.name, params: route.params, hash: route.hash, query: route.query }))
      router.push({ name: 'ForcePasswordChange' })
    }
  } else if (e.code === 'ErrGeneric' && e.msg) {
    toast.error(t(e.msg))
  } else if (e.code === 'ErrUnknownError') {
    toast.error(t('errors.ErrUnknownError'), () => showErrorDetails(e), t('common.Details'))
  } else {
    toast.error(t('errors.' + e.code, e.response.error.metadata))
  }
}

// Fugu: one /api/self request at a time; a render while the first one is
// pending used to send a second one from onUpdated
let userLoading = null
function loadUser() {
  if (!userLoading) {
    userLoading = api.self.get()
      .then(u => { user.value = u })
      .finally(() => { userLoading = null })
  }
  return userLoading
}

onMounted(async () => {
  window.addEventListener('resize', onResize)
  window.addEventListener('keydown', onKeydown)
  events.on('confirm', handleConfirm)

  document.documentElement.style.setProperty('--inner-height', `${window.innerHeight}px`)
  allowSidebar.value = !route.meta.noAuth
  setInterval(() => {
    if (api.auth.isLoggedIn()) api.auth.reauth()
  }, 1000 * 60 * 15)
  if (api.auth.isLoggedIn()) {
    await loadUser()
    api.auth.reauth()
  }
})

onUpdated(async () => {
  if (api.auth.isLoggedIn() && user.value == undefined) {
    await loadUser()
  }
  if (!api.auth.isLoggedIn() && user.value) {
    user.value = undefined
  }
})

onUnmounted(() => {
  window.removeEventListener('resize', onResize)
  window.removeEventListener('keydown', onKeydown)
})

watch(
  () => route.path,
  (path, oldPath) => {
    // a hash change (switching a tab) keeps the page title
    if (path !== oldPath) pageTitle.value = ''
  }
)

router.afterEach((to, from) => {
  if (from.name && from.name !== 'Self' && !from.meta.noAuth && to.name === 'Self') {
    lastMainRoute.value = from.fullPath
  }
})

watch(
  () => route.meta,
  async newMeta => {
    maybeCloseSidebar()
    allowSidebar.value = !newMeta.noAuth
  }
)

function onResize() {
  if (lastWidth < sidebarClosedBelow.value && window.innerWidth >= sidebarClosedBelow.value) {
    sidebarClosed.value = false
  } else if (lastWidth >= sidebarClosedBelow.value && window.innerWidth < sidebarClosedBelow.value) {
    sidebarClosed.value = true
  }

  lastWidth = window.innerWidth

  document.documentElement.style.setProperty('--inner-height', `${window.innerHeight}px`)
}

function maybeCloseSidebar() {
  if (window.innerWidth < sidebarClosedBelow.value) {
    sidebarClosed.value = true
  }
}

function handleConfirm(title, ok, cancel) {
  if (!title || !ok.action) {
    console.warn('ignoring confirm request, no title or confirm action given')
    return
  }

  let body = null
  if (typeof title === 'object') {
    if (!title.title) {
      console.warn('ignoring confirm request, prompt was an object noto containing a title')
      return
    }
    if (title.body) body = title.body
    title = title.title
  }

  if (!ok.text) ok.text = t('common.Confirm')
  if (!ok.icon) ok.icon = 'apply'
  if (!ok.color) ok.color = 'primary'

  if (!cancel) cancel = {}
  if (!cancel.action) cancel.action = () => {}
  if (!cancel.text) cancel.text = t('common.Cancel')
  if (!cancel.icon) cancel.icon = 'close'
  if (!cancel.color) cancel.color = 'error'

  ok.handle = () => {
    ok.action()
    confirmOpen.value = false
  }

  cancel.handle = () => {
    cancel.action()
    confirmOpen.value = false
  }

  confirm.value = {
    title,
    confirm: ok,
    cancel
  }

  if (body) {
    confirm.value.body = body
  }

  confirmOpen.value = true
}
</script>

<template>
  <div id="root" v-hotkey="['?', 'Shift+?']" :class="rootClasses" @hotkey="showHotkeys = !showHotkeys">
    <topbar
      :class="allowSidebar ? 'sidebar-exists' : ''"
      :user="user"
      :has-sidebar="allowSidebar"
      :sidebar-closed="sidebarClosed"
      @toggleSidebar="sidebarClosed = !sidebarClosed"
      @showHotkeys="showHotkeys = true"
    />
    <sidebar
      v-if="allowSidebar"
      :closed="sidebarClosed"
      :right="!ltr"
      :mini="sidebarMini"
      :context="sidebarContext"
      :user="user"
      :back-to="lastMainRoute"
      @toggleMini="toggleMini()"
    />
    <div class="sidebar-scrim" aria-hidden="true" @click="sidebarClosed = true" />
    <main class="main" @click="maybeCloseSidebar()">
      <router-view />
    </main>
    <overlay v-model="showError" :title="t('common.ErrorDetails')" closable>
      <!-- eslint-disable-next-line vue/no-v-html -->
      <div dir="ltr" v-html="error" />
    </overlay>
    <overlay v-model="showHotkeys" class="hotkeys" :title="t('hotkeys.Title')" closable>
      <hotkeys />
    </overlay>
    <overlay v-model="confirmOpen" class="confirm-overlay" :title="confirm.title">
      <div v-if="confirm.body" class="body" v-text="confirm.body" />
      <div class="actions">
        <btn :color="confirm.cancel.color" @click="confirm.cancel.handle">
          <icon :name="confirm.cancel.icon" />
          {{ confirm.cancel.text }}
        </btn>
        <btn :color="confirm.confirm.color" @click="confirm.confirm.handle">
          <icon :name="confirm.confirm.icon" />
          {{ confirm.confirm.text }}
        </btn>
      </div>
    </overlay>
    <div id="toasts" />
  </div>
</template>
