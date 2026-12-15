<script setup>
import { computed, inject, onMounted } from 'vue'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { List, ListItem, ListItemContent, ListItemIcon } from '@/components/ui/list'
import BrandMark from '@/components/ui/BrandMark.vue'
import { filterNavRoutes, groupNavRoutes, isNavActive, navLabelKey } from '@/utils/shell'
import { isFeatureVisible } from '@/utils/beaconlabs'
import { featureFlags, refreshFeatureFlags } from '@/plugins/featureFlags'

const props = defineProps({
  right: { type: Boolean, default: () => false },
  closed: { type: Boolean, default: () => false },
  // collapsed to icons only (desktop), state is owned by App.vue
  mini: { type: Boolean, default: () => false }
})

const emit = defineEmits(['toggleMini'])

const api = inject('api')
const events = inject('events')
const config = inject('config')
const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const navRoutes = filterNavRoutes(router.getRoutes(), api.auth.isLoggedIn(), s => api.auth.hasScope(s))
// optional pages (meta.feature) appear once their flag is known to be on
const groups = computed(() => groupNavRoutes(navRoutes.filter(r => isFeatureVisible(r.meta, featureFlags))))
onMounted(() => refreshFeatureFlags(api))
const brandName = computed(() => config.branding.isDefault ? undefined : config.branding.name)

async function logout() {
  await api.auth.logout()
  router.push({ name: 'Login' })
  events.emit('logout')
}

function label(r) {
  return t(navLabelKey(r))
}
</script>

<template>
  <nav
    :class="['sidebar', props.right ? 'right' : 'left', mini ? 'mini' : '', closed ? 'closed' : 'open']"
    :aria-label="t('common.shell.Navigation')"
  >
    <div class="sidebar-header">
      <router-link to="/" class="sidebar-brand" :title="mini ? (brandName || 'Fugu') : undefined">
        <brand-mark :name="brandName" :wordmark="!mini" />
      </router-link>
    </div>
    <div tabindex="-1" class="sidebar-content-top">
      <div v-for="group in groups" :key="group.id" :class="['sidebar-group', 'sidebar-group-' + group.id]">
        <div class="sidebar-group-title" v-text="t('common.shell.groups.' + group.id)" />
        <list>
          <list-item
            v-for="r in group.routes"
            :key="r.name"
            v-hotkey="r.meta.hotkey"
            :to="r"
            :class="{ 'nav-active': isNavActive(r, route.path) }"
            :title="mini ? label(r) : undefined"
          >
            <list-item-icon v-if="r.meta.icon" :icon="r.meta.icon" />
            <list-item-content v-text="label(r)" />
          </list-item>
        </list>
      </div>
    </div>
    <div tabindex="-1" class="sidebar-content-bottom">
      <list>
        <list-item
          tabindex="0"
          class="collapse-toggle"
          :title="mini ? t('common.Expand') : undefined"
          @click="emit('toggleMini')"
          @keydown.enter.prevent="emit('toggleMini')"
          @keydown.space.prevent="emit('toggleMini')"
        >
          <list-item-icon :icon="mini ? 'chevron-right' : 'chevron-left'" />
          <list-item-content v-text="t('common.' + (mini ? 'Expand' : 'Collapse'))" />
        </list-item>
        <list-item
          tabindex="0"
          class="sidebar-logout"
          :title="mini ? t('users.Logout') : undefined"
          @click="logout()"
          @keydown.enter.prevent="logout()"
          @keydown.space.prevent="logout()"
        >
          <list-item-icon icon="logout" />
          <list-item-content v-text="t('users.Logout')" />
        </list-item>
      </list>
    </div>
  </nav>
</template>
