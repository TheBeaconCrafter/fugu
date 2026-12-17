<script setup>
import { ref, reactive, defineAsyncComponent, inject, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'

import ServerHeader from '../server/Header.vue'
import StatCards from '../server/StatCards.vue'

import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import Tab from '@/components/ui/Tab.vue'
import Tabs from '@/components/ui/Tabs.vue'
import { notificationFor } from '@/utils/preferences'
import { canEditIdentity } from '@/utils/identity'
import { showSoftwareTab, softwareStatusRetry } from '@/utils/serverSoftware'

// every tab is its own chunk and is only mounted once it was opened, so e.g.
// chart.js (statistics) is not downloaded until the tab is visited
const lazy = (loader) => defineAsyncComponent({ loader, loadingComponent: Loader, delay: 150 })
const Console = lazy(() => import('../server/Console.vue'))
const Stats = lazy(() => import('../server/Stats.vue'))
const Files = lazy(() => import('../server/Files.vue'))
const Settings = lazy(() => import('../server/Settings.vue'))
const Identity = lazy(() => import('../server/Identity.vue'))
const Users = lazy(() => import('../server/Users.vue'))
const Tasks = lazy(() => import('../server/Tasks.vue'))
const Sftp = lazy(() => import('../server/Sftp.vue'))
const Backup = lazy(() => import('../server/Backup.vue'))
const Software = lazy(() => import('../server/Software.vue'))
const Admin = lazy(() => import('../server/Admin.vue'))

const { t } = useI18n()
const events = inject('events')
const shellServer = inject('shellServer', null)
const preferences = inject('preferences', null)
const route = useRoute()
const router = useRouter()
const http = ref(false)
const httpWarnDismissed = ref(false)
const status = ref(null)
// tabs that were opened at least once; they stay mounted afterwards so the
// console keeps its scrollback and the file manager its folder
const visited = reactive(new Set())
let httpCount = 2
// Fugu: the Software tab is shown once the status call says this is a supported Minecraft server
const hasSoftware = ref(false)

const props = defineProps({
  server: { type: Object, required: true }
})

function onTabChanged(key) {
  visited.add(key)
}

// browser notification while this tab is in the background, see
// views/self/Notifications.vue
function notify(prev, next) {
  if (!preferences || typeof window === 'undefined' || !('Notification' in window)) return
  if (Notification.permission !== 'granted' || !document.hidden) return
  const kind = notificationFor(prev, next, preferences.state.notifications)
  if (!kind) return
  try {
    new Notification(props.server.name, {
      body: t(kind === 'stopped' ? 'users.profile.NotifyStoppedBody' : 'users.profile.NotifyInstalledBody'),
      tag: 'fugu-server-' + props.server.id
    })
  } catch {
    // some mobile browsers only allow notifications from a service worker
  }
}

function onStatus(s) {
  notify(status.value, s)
  status.value = s
  if (shellServer && shellServer.server === props.server) shellServer.status = s
}

let softwareRetry = null
async function loadSoftwareStatus(attempt = 0) {
  if (!props.server.hasScope('server.software.view') || !props.server.getSoftwareStatus) return
  let st = null
  try {
    st = await props.server.getSoftwareStatus()
    hasSoftware.value = showSoftwareTab(st, s => props.server.hasScope(s))
  } catch {
    hasSoftware.value = false
  }
  if (shellServer && shellServer.server === props.server) shellServer.software = hasSoftware.value
  // the daemon was starting or slow: look again shortly instead of hiding the tab for good
  const wait = hasSoftware.value ? 0 : softwareStatusRetry(st, attempt)
  if (wait && !unmountedSoftware) softwareRetry = setTimeout(() => loadSoftwareStatus(attempt + 1), wait)
}
let unmountedSoftware = false
onUnmounted(() => {
  unmountedSoftware = true
  clearTimeout(softwareRetry)
})

let task = null
onMounted(() => {
  loadSoftwareStatus()
  if (route.query.created && props.server.hasScope('server.install')) {
    events.emit(
      'confirm',
      {
        title: t('servers.InstallPrompt'),
        body: t('servers.InstallPromptBody'),
      },
      {
        text: t('servers.Install'),
        icon: 'install',
        action: () => {
          props.server.install()
        }
      },
      {
        color: 'neutral'
      }
    )
    router.push({ query: {}, hash: route.hash })
  }

  task = props.server.startTask(() => {
    // prevent the info alert from flickering on and off too much when dealing with a wonky connection
    if (props.server.needsPolling() && httpCount < 3) httpCount += 1
    if (!props.server.needsPolling() && httpCount > 0) httpCount -= 1
    if (httpCount === 3) http.value = true
    if (httpCount === 0) http.value = false
  }, 5000)
})

onUnmounted(() => {
  if (task) props.server.stopTask(task)
})
</script>

<template>
  <div :class="['server-page', http ? 'http-fallback' : '']">
    <server-header :server="server" @status="onStatus">
      <stat-cards v-if="server.hasScope('server.stats')" :server="server" :status="status" />
    </server-header>

    <div v-if="http && !httpWarnDismissed" class="alert info">
      <span v-text="t('servers.SocketWarnConsole')" />
      <btn variant="icon" :aria-label="t('common.Close')" @click="httpWarnDismissed = true"><icon name="close" /></btn>
    </div>

    <!-- the visible tabs and their scopes must match SERVER_SECTIONS in
         utils/contextNav.js, which the contextual sidebar renders -->
    <tabs anchors class="server-tabs" @tabChanged="onTabChanged">
      <tab
        v-if="server.hasScope('server.console') || server.hasScope('server.console.send')"
        id="console"
        :title="t('servers.Console')"
        icon="console"
        hotkey="t c"
      >
        <console v-if="visited.has('console')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.files.view')"
        id="files"
        :title="t('servers.Files')"
        icon="files"
        hotkey="t f"
      >
        <files v-if="visited.has('files')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.stats')"
        id="stats"
        :title="t('servers.Statistics')"
        icon="stats"
        hotkey="t i"
      >
        <stats v-if="visited.has('stats')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.backup.view')"
        id="backups"
        :title="t('backup.Backup')"
        icon="backup"
        hotkey="t 7"
      >
        <backup v-if="visited.has('backups')" :server="server" />
      </tab>
      <tab
        v-if="hasSoftware"
        id="software"
        :title="t('software.Software')"
        icon="software"
        hotkey="t p"
      >
        <software v-if="visited.has('software')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.data.view') || server.hasScope('server.flags.view') || canEditIdentity(server)"
        id="settings"
        :title="t('servers.Settings')"
        icon="settings"
        hotkey="t s"
      >
        <div v-if="visited.has('settings')" class="server-settings-stack">
          <settings v-if="server.hasScope('server.data.view') || server.hasScope('server.flags.view')" :server="server" />
          <identity v-if="canEditIdentity(server)" :server="server" />
        </div>
      </tab>
      <tab
        v-if="server.hasScope('server.users.view')"
        id="users"
        :title="t('users.Users')"
        icon="users"
        hotkey="t u"
      >
        <users v-if="visited.has('users')" :server="server" />
      </tab>
      <!-- currently disabled due to tasks being broken -->
      <tab
        v-if="false && server.hasScope('server.tasks.view')"
        id="tasks"
        :title="t('servers.Tasks')"
        icon="tasks"
        hotkey="t t"
      >
        <tasks v-if="visited.has('tasks')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.sftp')"
        id="sftp"
        :title="t('servers.SFTPInfo')"
        icon="sftp"
        hotkey="t 6"
      >
        <sftp v-if="visited.has('sftp')" :server="server" />
      </tab>
      <tab
        v-if="server.hasScope('server.definition.view') || server.hasScope('server.delete')"
        id="admin"
        :title="t('servers.Admin')"
        icon="admin"
        hotkey="t a"
      >
        <admin v-if="visited.has('admin')" :server="server" />
      </tab>
    </tabs>
  </div>
</template>
