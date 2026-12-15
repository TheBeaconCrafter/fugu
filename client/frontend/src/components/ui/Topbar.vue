<script setup>
import { ref, computed, inject, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Avatar from './Avatar.vue'
import Icon from './Icon.vue'
import BrandMark from './BrandMark.vue'
import PanelSearch from './PanelSearch.vue'
import { buildBreadcrumbs, filterNavRoutes } from '@/utils/shell'

const props = defineProps({
  user: { type: Object, default: () => undefined },
  // whether the sidebar is rendered (false on login/registration pages)
  hasSidebar: { type: Boolean, default: () => false },
  sidebarMini: { type: Boolean, default: false },
  sidebarClosed: { type: Boolean, default: () => false }
})

const emit = defineEmits(['toggleSidebar', 'toggleMini', 'showHotkeys'])

const api = inject('api')
const events = inject('events')
const config = inject('config')
// views can set this to name the current page in the breadcrumb, see App.vue
const pageTitle = inject('pageTitle', ref(''))
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const name = config.branding.name
const brandName = config.branding.isDefault ? undefined : name
const menuOpen = ref(false)
const preferences = inject('preferences', null)
const shownName = computed(() => (preferences && preferences.state.displayName) || (props.user && props.user.username) || '')

const crumbs = computed(() => {
  if (!props.user) return []
  const nav = filterNavRoutes(router.getRoutes(), api.auth.isLoggedIn(), s => api.auth.hasScope(s))
  return buildBreadcrumbs(route, nav, pageTitle.value).map(c => ({ ...c, text: c.label || t(c.key) }))
})

watch(crumbs, c => {
  const current = c.length > 0 ? c[c.length - 1].text : ''
  document.title = current ? `${current} · ${name}` : name
}, { immediate: true })

watch(() => route.fullPath, () => { menuOpen.value = false })

function closeMenu() {
  menuOpen.value = false
}

function goToAccount() {
  closeMenu()
  router.push({ name: 'Self' })
}

function showHotkeys() {
  closeMenu()
  emit('showHotkeys')
}

async function logout() {
  closeMenu()
  await api.auth.logout()
  router.push({ name: 'Login' })
  events.emit('logout')
}
</script>

<template>
  <header class="topbar">
    <button
      v-if="hasSidebar"
      type="button"
      class="topbar-icon-button sidebar-toggle"
      :aria-label="t('common.shell.ToggleNavigation')"
      :aria-expanded="!sidebarClosed"
      @click="$emit('toggleSidebar')"
    >
      <icon name="nav-menu" />
    </button>
    <button
      v-if="hasSidebar"
      type="button"
      class="topbar-icon-button sidebar-resize"
      :aria-label="t(sidebarMini ? 'common.Expand' : 'common.Collapse')"
      :title="t(sidebarMini ? 'common.Expand' : 'common.Collapse')"
      :aria-expanded="!sidebarMini"
      @click="$emit('toggleMini')"
    >
      <icon name="sidebar-layout" />
    </button>
    <router-link :to="'/'" :class="['topbar-brand', hasSidebar ? 'with-sidebar' : '']" :data-name="name">
      <brand-mark :name="brandName" />
    </router-link>
    <nav v-if="crumbs.length > 1" class="breadcrumbs" :aria-label="t('common.shell.Breadcrumb')">
      <ol>
        <li v-for="(crumb, i) in crumbs" :key="i" class="breadcrumb">
          <router-link v-if="crumb.to" :to="crumb.to" v-text="crumb.text" />
          <span v-else aria-current="page" v-text="crumb.text" />
        </li>
      </ol>
    </nav>
    <div class="topbar-spacer" />
    <panel-search v-if="props.user" />
    <div v-if="props.user" v-click-outside="closeMenu" class="user-menu" @keydown.esc="closeMenu()">
      <button
        v-hotkey="'g a'"
        type="button"
        class="user-menu-trigger"
        aria-haspopup="menu"
        :aria-expanded="menuOpen"
        :aria-label="t('common.shell.UserMenu')"
        @click="menuOpen = !menuOpen"
        @hotkey="goToAccount()"
      >
        <avatar :user="props.user" :size="32" />
        <span class="user-menu-name" v-text="shownName" />
        <icon name="down" class="user-menu-chevron" />
      </button>
      <div v-show="menuOpen" class="user-menu-popover" role="menu">
        <div class="user-menu-header">
          <div class="user-menu-username" v-text="shownName" />
          <div class="user-menu-email" v-text="props.user.email" />
        </div>
        <router-link :to="{ name: 'Self' }" class="user-menu-item" role="menuitem" @click="closeMenu()">
          <icon name="account" />
          <span v-text="t('common.shell.Account')" />
        </router-link>
        <button type="button" class="user-menu-item" role="menuitem" @click="showHotkeys()">
          <icon name="keyboard" />
          <span v-text="t('hotkeys.Title')" />
          <span class="kbd">?</span>
        </button>
        <div class="user-menu-separator" role="separator" />
        <button type="button" class="user-menu-item danger" role="menuitem" @click="logout()">
          <icon name="logout" />
          <span v-text="t('users.Logout')" />
        </button>
      </div>
    </div>
  </header>
</template>
