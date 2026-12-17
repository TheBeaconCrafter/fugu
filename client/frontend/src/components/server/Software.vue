<script setup>
// Fugu: the server Software tab (docs/features/server-software.md). Updates the server software and its plugins
// or mods of supported Minecraft servers through /api/servers/:id/software, one confirmed change at a time.
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from '@/components/network/SoftwareIcon.vue'
import SoftwareConfirm from './software/SoftwareConfirm.vue'
import PluginSearch from './software/PluginSearch.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import {
  bigVersion, canReview, defaultRestart, installRequest, isJobRunning, isMods, jobError, jobProgress, jobState, jobTitle,
  nextVersion, pluginState, pluginsRequest, removeRequest, reviewJob, softwareErrorKey, softwareName, softwareRequest,
  shortVersion, sortPlugins, switchOptions, updateLabel, updateReason, versionLabel
} from '@/utils/serverSoftware'

const { t, locale } = useI18n()
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true }
})

const view = ref(null)
const loadError = ref('')
const loading = ref(false)
const job = ref(null)
const jobRestart = ref('now')
const dismissed = ref(0)
const working = ref(false)
const confirmOpen = ref(false)
const action = ref(null)
const searchOpen = ref(false)
const versionOpen = ref(false)
const chosenVersion = ref('')
const chosenSoftware = ref('')
let pollTimer = null
let unmounted = false

const canEdit = computed(() => props.server.hasScope('server.software.edit'))
const canBackup = computed(() => props.server.hasScope('server.backup.create'))
const mods = computed(() => isMods(view.value))
const name = computed(() => view.value ? softwareName(view.value.software) : '')
const update = computed(() => (view.value && view.value.update) || {})
const updateTo = computed(() => updateLabel(view.value))
const reason = computed(() => updateReason(view.value && view.value.update))
const newer = computed(() => update.value.newer || [])
const switches = computed(() => switchOptions(view.value))
const chosenSwitch = computed(() => switches.value.find(o => o.software === chosenSoftware.value) || null)
const plugins = computed(() => sortPlugins(view.value && view.value.plugins))
const jobs = computed(() => (view.value && view.value.jobs) || [])
const running = computed(() => isJobRunning(job.value))
const busy = computed(() => running.value || working.value || (!!view.value && view.value.busy))
// the change shown on top: the one followed here, else the newest still waiting for "Looks good" or "Undo"
const current = computed(() => {
  const j = job.value || reviewJob(jobs.value)
  if (!j || j.id === dismissed.value) return null
  if (jobState(j) === 'done' && !canReview(j)) return null
  return j
})
const currentState = computed(() => jobState(current.value))

function errorText(e) {
  const key = softwareErrorKey(e)
  return key ? t('software.errors.' + key) : t('software.errors.generic', { message: (e && e.msg) || t('errors.ErrUnknownError') })
}

async function load() {
  loading.value = true
  try {
    view.value = await props.server.getSoftware()
    loadError.value = ''
    if (!job.value) {
      const live = (view.value.jobs || []).find(isJobRunning)
      if (live) follow(live)
    }
  } catch (e) {
    loadError.value = softwareErrorKey(e) === 'unsupported' ? t('software.errors.unsupported') : t('software.LoadFailed')
  } finally {
    loading.value = false
  }
}

function follow(j) {
  job.value = j
  clearTimeout(pollTimer)
  if (isJobRunning(j)) pollTimer = setTimeout(poll, 1500)
}

async function poll() {
  if (unmounted || !job.value) return
  try {
    const j = await props.server.getSoftwareJob(job.value.id)
    if (unmounted) return
    job.value = j
    if (isJobRunning(j)) {
      pollTimer = setTimeout(poll, 1500)
      return
    }
    load()
  } catch {
    if (!unmounted) pollTimer = setTimeout(poll, 4000)
  }
}

function ask(a) {
  action.value = a
  confirmOpen.value = true
}

function onStarted(j, choice) {
  jobRestart.value = choice && choice.restart
  searchOpen.value = false
  versionOpen.value = false
  follow(j)
}

function askSoftware() {
  const latest = update.value.latest || {}
  ask({
    kind: 'software',
    request: softwareRequest({ version: latest.version, build: latest.build }),
    title: t('software.confirm.TitleUpdate', { name: name.value }),
    confirm: t('software.confirm.Confirm')
  })
}

function askVersion() {
  if (!chosenVersion.value) return
  ask({
    kind: 'version',
    request: softwareRequest({ version: chosenVersion.value, newMinecraft: true }),
    title: t('software.confirm.TitleVersion', { version: chosenVersion.value }),
    confirm: t('software.confirm.ConfirmVersion'),
    warning: t('software.server.ChangeVersionWarn')
  })
}

function askSwitch() {
  const o = chosenSwitch.value
  if (!o) return
  const to = softwareName(o.software)
  ask({
    kind: 'software',
    request: softwareRequest({ software: o.software, version: o.version, build: o.build }),
    title: t('software.confirm.TitleSwitch', { name: to }),
    confirm: t('software.confirm.ConfirmSwitch'),
    warning: t('software.confirm.SwitchWarn', { name: to })
  })
}

function askPlugin(p, allowMajor = false) {
  ask({
    kind: 'plugins',
    request: pluginsRequest(p.id, allowMajor),
    title: t('software.confirm.TitleUpdate', { name: p.name }),
    confirm: t('software.confirm.Confirm')
  })
}

function askAll() {
  const n = view.value.updates
  ask({
    kind: 'plugins',
    request: pluginsRequest('all'),
    title: t(mods.value ? 'software.confirm.TitleUpdateAllMods' : 'software.confirm.TitleUpdateAll', { n }, n),
    confirm: t('software.confirm.Confirm')
  })
}

function askInstall(r) {
  ask({
    kind: 'install',
    request: installRequest(r),
    title: t('software.confirm.TitleInstall', { name: r.name }),
    confirm: t('software.confirm.ConfirmInstall')
  })
}

function askRemove(p) {
  ask({
    kind: 'remove',
    request: removeRequest(p),
    title: t('software.confirm.TitleRemove', { name: p.name }),
    confirm: t('software.confirm.ConfirmRemove')
  })
}

async function looksGood() {
  const j = current.value
  working.value = true
  try {
    await props.server.finalizeSoftwareJob(j.id)
    dismissed.value = j.id
    job.value = null
    toast.success(t('software.job.LooksGoodHint'))
    load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    working.value = false
  }
}

async function undo() {
  const j = current.value
  working.value = true
  try {
    job.value = await props.server.rollbackSoftwareJob(j.id)
    load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    working.value = false
  }
}

function dismiss() {
  dismissed.value = current.value ? current.value.id : 0
  job.value = null
}

function toggleVersions() {
  versionOpen.value = !versionOpen.value
  if (versionOpen.value && !chosenVersion.value && newer.value.length > 0) {
    chosenVersion.value = (newer.value.find(v => v.stable) || newer.value[0]).version
  }
  if (versionOpen.value && !chosenSwitch.value && switches.value.length > 0) {
    chosenSoftware.value = switches.value[0].software
  }
}

function pluginSub(p) {
  switch (pluginState(p)) {
    case 'update':
      return t('software.confirm.From', { from: shortVersion(p.version) || '?', to: nextVersion(p) })
    case 'unknown':
      return [shortVersion(p.version), t('software.plugins.Unknown')].filter(Boolean).join(' · ')
    case 'error':
      return t('software.plugins.Broken')
    default:
      return shortVersion(p.version)
  }
}

const historyBadge = {
  running: 'badge-info',
  done: 'badge-success',
  failed: 'badge-error',
  partial: 'badge-warning',
  undone: '',
  cancelled: ''
}

onMounted(load)
onUnmounted(() => {
  unmounted = true
  clearTimeout(pollTimer)
})
</script>

<template>
  <div class="server-software">
    <!-- the change in progress, or the newest one waiting for "Looks good" / "Undo" -->
    <section v-if="current" :class="['card', 'software-job', 'is-' + currentState]" aria-live="polite">
      <div class="software-job-head">
        <icon :name="currentState === 'running' ? 'loading' : currentState === 'failed' || currentState === 'partial' ? 'offline-alert' : currentState === 'undone' ? 'undo' : 'check'" :spin="currentState === 'running'" />
        <div class="software-job-text">
          <h2 class="software-job-title">
            <template v-if="currentState === 'running'">{{ t('software.job.Running') }}</template>
            <template v-else-if="currentState === 'failed' || currentState === 'partial'">{{ t('software.job.Failed') }}</template>
            <template v-else-if="currentState === 'undone'">{{ t('software.job.Undone') }}</template>
            <template v-else>{{ t('software.job.Done') }}</template>
          </h2>
          <p class="software-job-what" v-text="jobTitle(current)" />
          <p v-if="currentState === 'running'" class="software-job-hint text-muted" v-text="t('software.job.RunningHint')" />
          <p v-else-if="currentState === 'failed' || currentState === 'partial'" class="software-job-hint text-muted">
            {{ jobError(current) || t('software.job.FailedHint') }}<template v-if="canReview(current)"> {{ t('software.job.FailedUndo') }}</template>
          </p>
          <p v-else-if="currentState === 'done'" class="software-job-hint text-muted" v-text="jobRestart === 'next' && view && view.running ? t('software.job.DoneNextRestart') : t('software.job.DoneHint')" />
        </div>
        <btn v-if="currentState !== 'running' && !canReview(current)" variant="icon" :aria-label="t('common.Close')" @click="dismiss()"><icon name="close" /></btn>
      </div>
      <div v-if="currentState === 'running' && current.total > 1" class="software-job-progress">
        <div class="meter" role="progressbar" :aria-valuenow="Math.round(jobProgress(current) * 100)" aria-valuemin="0" aria-valuemax="100" :style="{ '--value': Math.max(6, jobProgress(current) * 100) + '%' }">
          <div class="meter-fill" />
        </div>
      </div>
      <div v-else-if="canReview(current) && canEdit" class="software-job-actions">
        <btn variant="text" :disabled="working" @click="undo()"><icon name="undo" />{{ t('software.job.Undo') }}</btn>
        <btn v-if="currentState === 'done'" color="primary" :disabled="working" :tooltip="t('software.job.LooksGoodHint')" @click="looksGood()">
          <icon :name="working ? 'loading' : 'check'" :spin="working" />{{ t('software.job.LooksGood') }}
        </btn>
      </div>
    </section>

    <p v-if="view && view.busy && !running" class="software-busy text-muted" role="status" v-text="t('software.Busy')" />

    <div class="software-columns">
      <div class="software-main">
        <!-- server software -->
        <section class="card software-server" :aria-busy="!view && !loadError">
          <template v-if="view">
            <div class="software-server-head">
              <software-icon :software="view.software" :size="40" class="software-server-mark" />
              <div class="software-server-text">
                <h2 class="software-server-name">
                  {{ name }} {{ view.version || t('software.server.NoVersion') }}<span v-if="view.build" class="software-server-build"> · {{ t('software.server.Build', { build: view.build }) }}</span>
                </h2>
                <div class="software-server-status">
                  <span v-if="updateTo" class="badge badge-accent" v-text="t('software.server.UpdateAvailable', { to: updateTo })" />
                  <span v-else-if="!reason" class="badge badge-success"><icon name="check" />{{ t('software.server.UpToDate') }}</span>
                  <span class="text-subtle">
                    {{ view.running ? t('software.server.Running') : t('software.server.Stopped') }}<template v-if="view.running && view.players != null"> · {{ t('software.server.Players', { n: view.players }, view.players) }}</template>
                  </span>
                </div>
              </div>
              <btn v-if="updateTo && canEdit" color="primary" class="software-server-update" :disabled="busy" @click="askSoftware()" v-text="t('software.server.Update')" />
            </div>

            <p v-if="reason" class="software-server-reason text-muted" v-text="t('software.server.reason.' + reason, { name, message: update.error })" />

            <div v-if="canEdit && update.supported" class="software-version">
              <button type="button" class="software-version-toggle" :aria-expanded="versionOpen" @click="toggleVersions()">
                <span v-text="switches.length ? t('software.server.ChangeSoftwareOrVersion') : t('software.server.ChangeVersion')" />
                <icon :name="versionOpen ? 'collapse' : 'expand'" />
              </button>
              <div v-if="versionOpen && switches.length" class="software-version-body software-switch">
                <h3 class="software-version-heading" v-text="t('software.server.SwitchTitle')" />
                <p class="text-muted" v-text="t('software.server.SwitchHint')" />
                <div class="software-version-options" role="radiogroup" :aria-label="t('software.server.SwitchTitle')">
                  <label v-for="o in switches" :key="o.software" :class="['software-version-option', chosenSoftware === o.software ? 'is-chosen' : '']">
                    <input v-model="chosenSoftware" type="radio" name="software-switch" :value="o.software" />
                    <software-icon :software="o.software" :size="16" />
                    <span v-text="softwareName(o.software)" />
                    <span class="software-switch-build text-subtle" v-text="versionLabel(o.version, o.build)" />
                  </label>
                </div>
                <btn color="neutral" :disabled="busy || !chosenSwitch" @click="askSwitch()" v-text="t('software.server.SwitchTo', { name: chosenSwitch ? softwareName(chosenSwitch.software) : '' })" />
              </div>
              <div v-if="versionOpen" class="software-version-body">
                <h3 v-if="switches.length" class="software-version-heading" v-text="t('software.server.MinecraftVersion')" />
                <p v-if="newer.length === 0" class="text-muted" v-text="t('software.server.NoNewer')" />
                <template v-else>
                  <p class="software-version-warn"><icon name="alert-outline" /><span v-text="t('software.server.ChangeVersionWarn')" /></p>
                  <div class="software-version-options" role="radiogroup" :aria-label="t('software.server.ChangeVersion')">
                    <label v-for="v in newer" :key="v.version" :class="['software-version-option', chosenVersion === v.version ? 'is-chosen' : '']">
                      <input v-model="chosenVersion" type="radio" name="software-version" :value="v.version" />
                      <span class="software-version-number" v-text="v.version" />
                      <span v-if="!v.stable" class="badge badge-warning" v-text="t('software.server.Preview')" />
                    </label>
                  </div>
                  <btn color="neutral" :disabled="busy || !chosenVersion" @click="askVersion()" v-text="t('software.server.ChangeTo', { version: chosenVersion })" />
                </template>
              </div>
            </div>

            <div class="software-server-foot text-subtle">
              <span :title="formatDateTime(view.checkedAt, locale)" v-text="t('software.Checked', { time: formatRelativeTime(view.checkedAt, locale) })" />
              <btn variant="text" :disabled="loading" @click="load()"><icon :name="loading ? 'loading' : 'reload'" :spin="loading" />{{ t('software.CheckAgain') }}</btn>
            </div>
          </template>
          <div v-else-if="loadError" class="empty-state">
            <icon name="offline-alert" />
            <p v-text="loadError" />
            <btn color="neutral" :disabled="loading" @click="load()" v-text="t('software.TryAgain')" />
          </div>
          <div v-else class="software-server-head">
            <span class="skeleton software-skeleton-mark" />
            <div class="software-server-text">
              <span class="skeleton" style="width: 14rem; height: 1.25rem" />
              <span class="skeleton" style="width: 8rem; margin-top: var(--space-2)" />
            </div>
            <span class="sr-only" v-text="t('software.Loading')" />
          </div>
        </section>

        <!-- plugins or mods -->
        <section v-if="view || !loadError" class="card software-plugins">
          <div class="card-header software-plugins-head">
            <div class="software-plugins-heading">
              <h2 class="card-title">
                {{ mods ? t('software.plugins.Mods') : t('software.plugins.Plugins') }}
                <span v-if="view && view.plugins.length" class="software-count text-subtle" v-text="view.plugins.length" />
              </h2>
              <p v-if="view" :class="['card-subtitle', view.updates ? 'has-updates' : '']">
                {{ view.updates ? t('software.plugins.Updates', { n: view.updates }, view.updates) : t('software.plugins.AllCurrent') }}
              </p>
            </div>
            <template v-if="view && canEdit">
              <btn v-if="!searchOpen" color="neutral" :disabled="busy" @click="searchOpen = true"><icon name="plus" />{{ mods ? t('software.plugins.AddMod') : t('software.plugins.Add') }}</btn>
              <btn v-if="view.updates > 0" color="primary" :disabled="busy" @click="askAll()" v-text="t('software.plugins.UpdateAll')" />
            </template>
          </div>

          <plugin-search v-if="searchOpen && view" :server="server" :mods="mods" :disabled="busy" @install="askInstall" @close="searchOpen = false" />

          <ul v-if="!view" class="item-list" aria-busy="true">
            <li v-for="i in 4" :key="i" class="item-row"><span class="skeleton" :style="{ width: (40 + i * 9) + '%' }" /></li>
          </ul>
          <div v-else-if="plugins.length === 0" class="empty-state software-plugins-empty">
            <p v-text="mods ? t('software.plugins.EmptyMods') : t('software.plugins.Empty')" />
          </div>
          <ul v-else class="item-list software-plugin-list">
            <li v-for="p in plugins" :key="p.id + p.file" :class="['item-row', 'software-plugin', 'is-' + pluginState(p)]">
              <div class="item-text">
                <span class="item-title truncate" v-text="p.name" />
                <span class="item-sub text-subtle software-plugin-version">
                  <template v-if="pluginState(p) === 'update'">{{ shortVersion(p.version) || '?' }} <span class="software-arrow" aria-hidden="true">→</span><span class="sr-only">to</span> <span class="software-plugin-new">{{ nextVersion(p) }}</span></template>
                  <template v-else>{{ pluginSub(p) }}</template>
                </span>
                <span v-if="pluginState(p) === 'held'" class="software-plugin-held" v-text="t('software.plugins.Held', { version: bigVersion(p) })" />
              </div>
              <div v-if="canEdit" class="item-actions">
                <btn v-if="pluginState(p) === 'update'" color="neutral" :disabled="busy" @click="askPlugin(p)" v-text="t('software.plugins.Update')" />
                <btn v-else-if="pluginState(p) === 'held'" variant="text" :disabled="busy" @click="askPlugin(p, true)" v-text="t('software.plugins.UpdateAnyway')" />
                <btn variant="icon" class="danger" :disabled="busy" :tooltip="t('software.plugins.Remove', { name: p.name })" :aria-label="t('software.plugins.Remove', { name: p.name })" @click="askRemove(p)"><icon name="remove" /></btn>
              </div>
            </li>
          </ul>
        </section>
      </div>

      <!-- recent changes -->
      <section v-if="view" class="card software-history">
        <div class="card-header">
          <h2 class="card-title" v-text="t('software.history.Title')" />
        </div>
        <p v-if="jobs.length === 0" class="software-history-empty text-muted" v-text="t('software.history.Empty')" />
        <ul v-else class="software-history-list">
          <li v-for="j in jobs" :key="j.id">
            <div class="software-history-text">
              <span class="software-history-title" v-text="jobTitle(j)" />
              <span class="text-subtle" :title="formatDateTime(j.createdAt, locale)" v-text="formatRelativeTime(j.createdAt, locale)" />
            </div>
            <span :class="['badge', historyBadge[jobState(j)]]">
              {{ j.finalizedAt && jobState(j) === 'done' ? t('software.job.Confirmed') : t('software.history.state.' + jobState(j)) }}
            </span>
          </li>
        </ul>
      </section>
    </div>

    <software-confirm
      v-model="confirmOpen"
      :server="server"
      :action="action"
      :can-backup="canBackup"
      :running="!!(view && view.running)"
      :restart="defaultRestart(view)"
      @started="onStarted"
    />
  </div>
</template>
