<script setup>
import { ref, shallowRef, inject, markRaw, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'

const api = inject('api')
// shared with the contextual sidebar (App.vue)
const shellServer = inject('shellServer', null)
const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const notFound = ref(false)

const server = shallowRef(null)
const serverComponent = shallowRef(Loader)
let unmounted = false

// Fugu: the code for the page and its first tab is fetched while the server
// is resolved instead of one chunk after the other once it is known. Every
// server type renders the generic view, the console is the default tab.
const tabPrefetch = {
  '': () => import('../components/server/Console.vue'),
  '#console': () => import('../components/server/Console.vue'),
  '#files': () => import('../components/server/Files.vue')
}

function prefetchCode() {
  import('../components/serverTypes/generic.vue').catch(() => {})
  const tab = tabPrefetch[route.hash || '']
  if (tab) tab().catch(() => {})
}

onMounted(async () => {
  prefetchCode()
  // the route segment is a server id or (Fugu) a slug
  const s = await api.server.resolve(route.params.id)
  if (!s) {
    notFound.value = true
    return
  }
  if (unmounted) {
    // navigated away while loading, don't leak the websocket
    s.closeSocket()
    return
  }
  server.value = s
  if (shellServer) {
    shellServer.status = null
    shellServer.software = false
    shellServer.server = markRaw(s)
  }
  // show the friendly address once the server is known
  if (s.slug && route.params.id !== s.slug) {
    router.replace({ name: 'ServerView', params: { id: s.slug }, query: route.query, hash: route.hash })
  }
  try {
    serverComponent.value = (await import(`../components/serverTypes/${s.type}.vue`)).default
  } catch {
    serverComponent.value = (await import('../components/serverTypes/generic.vue')).default
  }
})

onUnmounted(() => {
  unmounted = true
  if (shellServer && shellServer.server === server.value) {
    shellServer.server = null
    shellServer.status = null
    shellServer.software = false
  }
  if (server.value) server.value.closeSocket()
})
</script>

<template>
  <div v-if="server != null" :class="['page', 'serverview', server.type]">
    <component :is="serverComponent" :server="server" />
  </div>
  <div v-else-if="notFound" class="page serverview">
    <router-link class="page-back" :to="{ name: 'ServerList' }"><icon name="back" />{{ t('servers.Servers') }}</router-link>
    <div class="card empty-state">
      <icon name="no-results" />
      <h1 class="empty-title" v-text="t('servers.NotFound')" />
      <p v-text="t('servers.NotFoundHint')" />
    </div>
  </div>
  <div v-else class="page serverview is-loading" aria-busy="true">
    <div class="card server-header">
      <span class="skeleton server-header-banner-skeleton" />
      <div class="server-header-bar">
        <span class="skeleton" style="width: 20rem; max-width: 60%" />
        <span class="skeleton" style="width: 16rem; max-width: 40%; height: var(--control-height)" />
      </div>
      <div class="stat-strip">
        <div v-for="i in 2" :key="i" class="stat"><span class="skeleton" style="width: 8rem; height: 2rem" /></div>
      </div>
    </div>
    <div class="console-card"><span class="skeleton" style="height: 24rem; border-radius: 0" /></div>
  </div>
</template>
