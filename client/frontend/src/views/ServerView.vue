<script setup>
import { shallowRef, inject, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import Loader from '@/components/ui/Loader.vue'

const api = inject('api')
const route = useRoute()

const server = shallowRef(null)
const serverComponent = shallowRef(Loader)
let unmounted = false

onMounted(async () => {
  const s = await api.server.get(route.params.id)
  if (unmounted) {
    // navigated away while loading, don't leak the websocket
    s.closeSocket()
    return
  }
  server.value = s
  try {
    serverComponent.value = (await import(`../components/serverTypes/${s.type}.vue`)).default
  } catch {
    serverComponent.value = (await import('../components/serverTypes/generic.vue')).default
  }
})

onUnmounted(() => {
  unmounted = true
  if (server.value) server.value.closeSocket()
})
</script>

<template>
  <div v-if="server != null" :class="['page', 'serverview', server.type]">
    <component :is="serverComponent" :server="server" />
  </div>
  <div v-else class="page serverview is-loading" aria-busy="true">
    <div class="card server-header">
      <div class="server-header-main">
        <span class="skeleton server-avatar server-avatar-lg" />
        <div class="server-header-text stack" style="--stack-gap: var(--space-2); flex: 1">
          <span class="skeleton" style="width: 14rem; max-width: 70%; height: 1.75rem" />
          <span class="skeleton" style="width: 20rem; max-width: 90%" />
        </div>
      </div>
    </div>
    <div class="stat-cards">
      <div v-for="i in 2" :key="i" class="card stat-card"><span class="skeleton" style="height: 3.5rem" /></div>
    </div>
    <div class="card"><span class="skeleton" style="height: 20rem" /></div>
  </div>
</template>
