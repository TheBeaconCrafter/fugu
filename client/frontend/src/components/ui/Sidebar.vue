<script setup>
import { computed, inject, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { List, ListItem, ListItemContent, ListItemIcon } from '@/components/ui/list'
import Avatar from '@/components/ui/Avatar.vue'
import BrandMark from '@/components/ui/BrandMark.vue'
import Icon from '@/components/ui/Icon.vue'
import { filterNavRoutes, groupNavRoutes, inDefinitionOrder, isNavActive, navLabelKey } from '@/utils/shell'
import { accountSections, activeSectionId, groupAccountSections, serverSections } from '@/utils/contextNav'
import { pages, visiblePages } from '@/utils/network'
import { isFeatureVisible } from '@/utils/beaconlabs'
import { featureFlags, refreshFeatureFlags } from '@/plugins/featureFlags'

const props = defineProps({
  right: { type: Boolean, default: () => false },
  closed: { type: Boolean, default: () => false },
  // collapsed to icons only (desktop), state is owned by App.vue
  mini: { type: Boolean, default: () => false },
  // 'main' | 'server' | 'account', see utils/contextNav.js (App.vue decides)
  context: { type: String, default: () => 'main' },
  user: { type: Object, default: () => undefined },
  // where "Back" on the account navigation leads
  backTo: { type: [Object, String], default: () => '/' }
})

defineEmits(['toggleMini'])

const api = inject('api')
const config = inject('config')
const preferences = inject('preferences', null)
// the open server and its status, set by ServerView / the server page
const shellServer = inject('shellServer', null)
const pageTitle = inject('pageTitle', ref(''))
const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const navRoutes = filterNavRoutes(inDefinitionOrder(router.getRoutes(), router.options.routes), api.auth.isLoggedIn(), s => api.auth.hasScope(s))
// optional pages (meta.feature) appear once their flag is known to be on
const groups = computed(() => groupNavRoutes(navRoutes.filter(r => !(featureFlags.network && r.name === 'BeaconLabs') && isFeatureVisible(r.meta, featureFlags))))
onMounted(() => refreshFeatureFlags(api))
const brandName = computed(() => config.branding.isDefault ? undefined : config.branding.name)
const content = ref(null)
const toggleLabel = computed(() => t(props.mini ? 'common.shell.OpenSidebar' : 'common.shell.CloseSidebar'))
const tipDismissed = ref(false)

const server = computed(() => shellServer && shellServer.server)
const serverName = computed(() => pageTitle.value || (server.value && server.value.name) || '')
const serverNav = computed(() => server.value ? serverSections(s => server.value.hasScope(s), { software: !!shellServer.software }) : [])
const accountNav = computed(() => groupAccountSections(accountSections(s => api.auth.hasScope(s))))
const accountFlat = computed(() => accountNav.value.flatMap(g => g.sections))
const activeId = computed(() => {
  if (props.context === 'server') return activeSectionId(route.hash, serverNav.value)
  if (props.context === 'account') return activeSectionId(route.hash, accountFlat.value)
  return ''
})
const displayName = computed(() => {
  const dn = preferences && preferences.state.displayName
  return dn || (props.user && props.user.username) || ''
})

// When the navigation is swapped while focus is inside it (e.g. "Back" was
// activated with the keyboard), move focus to the first link of the new
// navigation instead of losing it to <body>.
let restoreFocus = false
watch(() => props.context, () => {
  const el = content.value
  restoreFocus = !!el && el.contains(document.activeElement)
}, { flush: 'sync' })

function onSwapped(el) {
  if (!restoreFocus) return
  restoreFocus = false
  const first = el.querySelector('a, button')
  if (first) first.focus()
}

function sectionLink(id) {
  return { path: route.path, query: route.query, hash: '#' + id }
}

function label(r) {
  return t(navLabelKey(r))
}
</script>

<template>
  <nav
    :class="['sidebar', props.right ? 'right' : 'left', mini ? 'mini' : '', closed ? 'closed' : 'open', 'sidebar-ctx-' + context]"
    :aria-label="t('common.shell.Navigation')"
  >
    <div class="sidebar-header">
      <router-link to="/" class="sidebar-brand">
        <brand-mark :name="brandName" />
      </router-link>
      <button
        type="button"
        class="sidebar-resize"
        :aria-label="toggleLabel"
        :aria-expanded="!mini"
        @mouseenter="tipDismissed = false"
        @focus="tipDismissed = false"
        @keydown.esc="tipDismissed = true"
        @click="tipDismissed = true; $emit('toggleMini')"
      >
        <brand-mark v-if="mini" :wordmark="false" aria-hidden="true" />
        <svg class="sidebar-glyph" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
          <rect x="2.5" y="3" width="15" height="14" rx="3" />
          <path d="M7.5 3v14" />
          <path v-if="mini" d="m11.5 8 2 2-2 2" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <span v-if="!tipDismissed" class="sidebar-resize-tip" aria-hidden="true" v-text="toggleLabel" />
      </button>
    </div>
    <div ref="content" class="sidebar-content-wrapper">
      <transition name="sidebar-swap" mode="out-in" @after-enter="onSwapped">
        <div v-if="context === 'network'" key="network" class="sidebar-content-top sidebar-context">
          <router-link :to="{ name: 'ServerList' }" class="sidebar-back" :title="mini ? t('servers.Servers') : undefined">
            <icon name="arrow-back" /><span class="sidebar-back-label" v-text="t('servers.Servers')" />
          </router-link>
          <div class="sidebar-server-name truncate">{{ t('network.title') }}</div>
          <list>
            <list-item
v-for="id in visiblePages(featureFlags, s => api.auth.hasScope(s))" :key="id"
              :to="'/network/' + id" :title="t('network.' + id)" :class="{ 'nav-active': (route.params.section || 'overview') === id }">
              <list-item-icon :icon="pages[id]" />
              <list-item-content v-text="t('network.' + id)" />
            </list-item>
          </list>
        </div>
        <div v-else-if="context === 'server'" key="server" tabindex="-1" class="sidebar-content-top sidebar-context">
          <router-link :to="{ name: 'ServerList' }" class="sidebar-back" :title="mini ? t('servers.Servers') : undefined">
            <icon name="arrow-back" />
            <span class="sidebar-back-label" v-text="t('servers.Servers')" />
          </router-link>
          <div v-if="server" class="sidebar-server-name truncate" :title="serverName" v-text="serverName" />
          <list v-if="server" :aria-label="t('common.shell.ServerSections')">
            <list-item
              v-for="s in serverNav"
              :key="s.id"
              v-hotkey="s.hotkey"
              :to="sectionLink(s.id)"
              :class="{ 'nav-active': activeId === s.id }"
              :aria-current="activeId === s.id ? 'page' : undefined"
              :title="mini ? t(s.tkey) : undefined"
              active-class="sidebar-section-link"
              exact-active-class="sidebar-section-link"
              replace
            >
              <list-item-icon :icon="s.icon" />
              <list-item-content v-text="t(s.tkey)" />
            </list-item>
          </list>
          <div v-else class="sidebar-skeleton" aria-hidden="true">
            <span v-for="i in 6" :key="i" class="skeleton" />
          </div>
        </div>
        <div v-else-if="context === 'account'" key="account" tabindex="-1" class="sidebar-content-top sidebar-context">
          <router-link :to="backTo" class="sidebar-back" :title="mini ? t('common.Back') : undefined">
            <icon name="arrow-back" />
            <span class="sidebar-back-label" v-text="t('common.Back')" />
          </router-link>
          <div class="sidebar-context-header" :title="mini ? displayName : undefined">
            <avatar :user="user" :size="32" class="sidebar-context-avatar" />
            <div class="sidebar-context-text">
              <div class="sidebar-context-title" :title="displayName" v-text="displayName" />
              <div v-if="user" class="sidebar-context-sub" :title="user.email" v-text="user.email" />
            </div>
          </div>
          <div v-for="group in accountNav" :key="group.id" class="sidebar-group">
            <div class="sidebar-group-title" v-text="t('users.profile.groups.' + group.id)" />
            <list :aria-label="t('users.profile.groups.' + group.id)">
              <list-item
                v-for="s in group.sections"
                :key="s.id"
                v-hotkey="s.hotkey"
                :to="sectionLink(s.id)"
                :class="{ 'nav-active': activeId === s.id }"
                :aria-current="activeId === s.id ? 'page' : undefined"
                :title="mini ? t(s.tkey) : undefined"
                active-class="sidebar-section-link"
                exact-active-class="sidebar-section-link"
                replace
              >
                <list-item-icon :icon="s.icon" />
                <list-item-content v-text="t(s.tkey)" />
              </list-item>
            </list>
          </div>
        </div>
        <div v-else key="main" tabindex="-1" class="sidebar-content-top">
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
      </transition>
    </div>
  </nav>
</template>
